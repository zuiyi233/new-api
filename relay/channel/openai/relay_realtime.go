package openai

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// LOCAL-ONLY: this handler restores the local realtime session semantics on top
// of the upstream relaykit types: a billing-reservation heartbeat for long-lived
// WebSocket sessions, saturating usage aggregation protected by a mutex, and a
// single settlement pass that flushes pending usage on every close path.

func OpenaiRealtimeHandler(c *gin.Context, info *relaycommon.RelayInfo) (*types.NewAPIError, *dto.RealtimeUsage) {
	if info == nil || info.ClientWs == nil || info.TargetWs == nil {
		return types.NewError(fmt.Errorf("invalid websocket connection"), types.ErrorCodeBadResponse), nil
	}

	info.IsStream = true
	clientConn := info.ClientWs
	targetConn := info.TargetWs
	var heartbeatStop chan struct{}
	var heartbeatWG sync.WaitGroup

	clientClosed := make(chan struct{})
	targetClosed := make(chan struct{})
	sendChan := make(chan []byte, 100)
	receiveChan := make(chan []byte, 100)
	errChan := make(chan error, 1)
	var errOnce sync.Once
	reportErr := func(err error) {
		if err == nil {
			return
		}
		errOnce.Do(func() {
			errChan <- err
		})
	}
	if info.RelayBillingSettlementPrepared {
		heartbeatStop = make(chan struct{})
		heartbeatWG.Add(1)
		go func() {
			defer heartbeatWG.Done()
			ticker := time.NewTicker(service.RelayBillingReservationHeartbeatInterval())
			defer ticker.Stop()
			for {
				select {
				case <-heartbeatStop:
					return
				case <-ticker.C:
					if err := service.TouchRelayBillingReservation(info); err != nil {
						reportErr(fmt.Errorf("realtime reservation heartbeat failed: %w", err))
						return
					}
				}
			}
		}()
		defer func() {
			close(heartbeatStop)
			heartbeatWG.Wait()
		}()
	}

	usage := &dto.RealtimeUsage{}
	localUsage := &dto.RealtimeUsage{}
	sumUsage := &dto.RealtimeUsage{}
	var usageMu sync.Mutex
	var readers sync.WaitGroup
	readers.Add(2)

	// The request plugins answer the client and cancel upstream responses
	// from either reader, so each socket takes one writer at a time.
	var clientWriteMu, targetWriteMu sync.Mutex
	writeClient := func(message []byte) error {
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		return helper.WssString(c, clientConn, string(message))
	}
	writeTarget := func(message []byte) error {
		targetWriteMu.Lock()
		defer targetWriteMu.Unlock()
		return helper.WssString(c, targetConn, string(message))
	}
	plugins := requestplugin.NewRealtime(c, info, func(message []byte) {
		if err := writeClient(message); err != nil {
			reportErr(fmt.Errorf("error writing to client: %v", err))
		}
	}, func(message []byte) {
		if err := writeTarget(message); err != nil {
			reportErr(fmt.Errorf("error writing to target: %v", err))
		}
	})
	if plugins != nil {
		// The consume log reads what the plugins did once the session ends.
		defer plugins.Close(info)
	}

	gopool.Go(func() {
		defer readers.Done()
		defer func() {
			if r := recover(); r != nil {
				reportErr(fmt.Errorf("panic in client reader: %v", r))
			}
		}()
		for {
			select {
			case <-c.Done():
				return
			default:
				_, message, err := clientConn.ReadMessage()
				if err != nil {
					if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						reportErr(fmt.Errorf("error reading from client: %v", err))
					}
					close(clientClosed)
					return
				}

				realtimeEvent := &dto.RealtimeEvent{}
				err = common.Unmarshal(message, realtimeEvent)
				if err != nil {
					reportErr(fmt.Errorf("error unmarshalling message: %v", err))
					return
				}
				if plugins != nil {
					patched, dropped := plugins.ClientEvent(realtimeEvent.Type, message)
					if dropped {
						continue
					}
					if patched != nil {
						message, realtimeEvent = patched, &dto.RealtimeEvent{}
						if err = common.Unmarshal(message, realtimeEvent); err != nil {
							reportErr(fmt.Errorf("error unmarshalling message: %v", err))
							return
						}
					}
				}

				usageMu.Lock()
				usageErr := func() error {
					defer usageMu.Unlock()
					if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdate && realtimeEvent.Session != nil && realtimeEvent.Session.Tools != nil {
						info.RealtimeTools = realtimeEvent.Session.Tools
					}

					textToken, audioToken, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
					if err != nil {
						return fmt.Errorf("error counting text token: %v", err)
					}
					addRealtimeUsage(localUsage, &dto.RealtimeUsage{
						TotalTokens: common.SaturatingTokenSum(textToken, audioToken),
						InputTokens: common.SaturatingTokenSum(textToken, audioToken),
						InputTokenDetails: dto.InputTokenDetails{
							TextTokens:  textToken,
							AudioTokens: audioToken,
						},
					})
					logger.LogInfo(c, fmt.Sprintf("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
					return nil
				}()
				if usageErr != nil {
					reportErr(usageErr)
					return
				}
				err = writeTarget(message)
				if err != nil {
					reportErr(fmt.Errorf("error writing to target: %v", err))
					return
				}

				select {
				case sendChan <- message:
				default:
				}
			}
		}
	})

	gopool.Go(func() {
		defer readers.Done()
		defer func() {
			if r := recover(); r != nil {
				reportErr(fmt.Errorf("panic in target reader: %v", r))
			}
		}()
		for {
			select {
			case <-c.Done():
				return
			default:
				_, message, err := targetConn.ReadMessage()
				if err != nil {
					if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						reportErr(fmt.Errorf("error reading from target: %v", err))
					}
					close(targetClosed)
					return
				}
				info.SetFirstResponseTime()
				realtimeEvent := &dto.RealtimeEvent{}
				err = common.Unmarshal(message, realtimeEvent)
				if err != nil {
					reportErr(fmt.Errorf("error unmarshalling message: %v", err))
					return
				}

				// quota is what a response.done was charged.
				quota := 0
				usageMu.Lock()
				usageErr := func() error {
					defer usageMu.Unlock()
					if realtimeEvent.Type == dto.RealtimeEventTypeResponseDone {
						var realtimeUsage *dto.RealtimeUsage
						if realtimeEvent.Response != nil {
							realtimeUsage = realtimeEvent.Response.Usage
						}
						if realtimeUsage != nil {
							quota = service.RealtimeUsageQuota(info, realtimeUsage)
							addRealtimeUsage(usage, realtimeUsage)
							if err := preConsumeUsage(c, info, usage, sumUsage); err != nil {
								return err
							}
							usage = &dto.RealtimeUsage{}
							localUsage = &dto.RealtimeUsage{}
						} else {
							textToken, audioToken, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
							if err != nil {
								return fmt.Errorf("error counting text token: %v", err)
							}
							logger.LogInfo(c, fmt.Sprintf("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
							info.IsFirstRequest = false
							responseTokens := &dto.RealtimeUsage{
								TotalTokens: common.SaturatingTokenSum(textToken, audioToken),
								InputTokens: common.SaturatingTokenSum(textToken, audioToken),
								InputTokenDetails: dto.InputTokenDetails{
									TextTokens:  textToken,
									AudioTokens: audioToken,
								},
							}
							addRealtimeUsage(localUsage, responseTokens)
							quota = service.RealtimeUsageQuota(info, localUsage)
							if err := preConsumeUsage(c, info, localUsage, sumUsage); err != nil {
								return err
							}
							localUsage = &dto.RealtimeUsage{}
						}
						info.IsFirstRequest = false

					} else if realtimeEvent.Type == dto.RealtimeEventTypeSessionUpdated || realtimeEvent.Type == dto.RealtimeEventTypeSessionCreated {
						realtimeSession := realtimeEvent.Session
						if realtimeSession != nil {
							// update audio format
							info.InputAudioFormat = common.GetStringIfEmpty(realtimeSession.InputAudioFormat, info.InputAudioFormat)
							info.OutputAudioFormat = common.GetStringIfEmpty(realtimeSession.OutputAudioFormat, info.OutputAudioFormat)
						}
					} else {
						textToken, audioToken, err := service.CountTokenRealtime(info, *realtimeEvent, info.UpstreamModelName)
						if err != nil {
							return fmt.Errorf("error counting text token: %v", err)
						}
						logger.LogInfo(c, fmt.Sprintf("type: %s, textToken: %d, audioToken: %d", realtimeEvent.Type, textToken, audioToken))
						addRealtimeUsage(localUsage, &dto.RealtimeUsage{
							TotalTokens:  common.SaturatingTokenSum(textToken, audioToken),
							OutputTokens: common.SaturatingTokenSum(textToken, audioToken),
							OutputTokenDetails: dto.OutputTokenDetails{
								TextTokens:  textToken,
								AudioTokens: audioToken,
							},
						})
					}
					return nil
				}()
				if usageErr != nil {
					reportErr(usageErr)
					return
				}

				if plugins != nil {
					var responseUsage *dto.RealtimeUsage
					if realtimeEvent.Response != nil {
						responseUsage = realtimeEvent.Response.Usage
					}
					plugins.ServerEvent(realtimeEvent.Type, message, responseUsage, quota)
				} else if err = writeClient(message); err != nil {
					reportErr(fmt.Errorf("error writing to client: %v", err))
					return
				}

				select {
				case receiveChan <- message:
				default:
				}
			}
		}
	})

	select {
	case <-clientClosed:
	case <-targetClosed:
	case err := <-errChan:
		logger.LogError(c, "realtime error: "+err.Error())
		clientConn.Close()
		targetConn.Close()
		readers.Wait()
		usageMu.Lock()
		result, usageErr := flushRealtimePendingUsage(c, info, usage, localUsage, sumUsage)
		usageMu.Unlock()
		if usageErr != nil {
			err = errors.Join(err, fmt.Errorf("flush pending realtime usage: %w", usageErr))
		}
		return types.NewError(err, types.ErrorCodeBadResponse, types.ErrOptionWithSkipRetry()), nonEmptyRealtimeUsage(result)
	case <-c.Done():
	}

	clientConn.Close()
	targetConn.Close()
	readers.Wait()

	usageMu.Lock()
	result, usageErr := flushRealtimePendingUsage(c, info, usage, localUsage, sumUsage)
	usageMu.Unlock()
	if usageErr != nil {
		return types.NewError(usageErr, types.ErrorCodeBadResponse, types.ErrOptionWithSkipRetry()), nonEmptyRealtimeUsage(result)
	}

	return nil, result
}

// flushRealtimePendingUsage is called with usageMu held. It is shared by the
// normal close path and every reader-error path so usage observed immediately
// before a websocket failure cannot disappear between the two branches.
func flushRealtimePendingUsage(ctx *gin.Context, info *relaycommon.RelayInfo, usage, localUsage, totalUsage *dto.RealtimeUsage) (*dto.RealtimeUsage, error) {
	pendingUsage := &dto.RealtimeUsage{}
	addRealtimeUsage(pendingUsage, usage)
	addRealtimeUsage(pendingUsage, localUsage)
	if !hasRealtimeUsage(pendingUsage) {
		return cloneRealtimeUsage(totalUsage), nil
	}
	if err := preConsumeUsage(ctx, info, pendingUsage, totalUsage); err != nil {
		// The pending usage was not added to totalUsage because the reserve did
		// not commit. Return it as part of the final settlement candidate so the
		// caller cannot silently discard provider usage while surfacing the
		// reserve failure.
		result := cloneRealtimeUsage(totalUsage)
		addRealtimeUsage(result, pendingUsage)
		return result, err
	}
	return cloneRealtimeUsage(totalUsage), nil
}

func preConsumeUsage(ctx *gin.Context, info *relaycommon.RelayInfo, usage *dto.RealtimeUsage, totalUsage *dto.RealtimeUsage) error {
	if usage == nil || totalUsage == nil {
		return fmt.Errorf("invalid usage pointer")
	}

	candidate := cloneRealtimeUsage(totalUsage)
	addRealtimeUsage(candidate, usage)
	if err := service.PreWssConsumeQuota(ctx, info, candidate); err != nil {
		return err
	}
	*totalUsage = *candidate
	return nil
}

func nonEmptyRealtimeUsage(usage *dto.RealtimeUsage) *dto.RealtimeUsage {
	if !hasRealtimeUsage(usage) {
		return nil
	}
	return usage
}

func hasRealtimeUsage(usage *dto.RealtimeUsage) bool {
	if usage == nil {
		return false
	}
	return usage.TotalTokens != 0 || usage.InputTokens != 0 || usage.OutputTokens != 0 ||
		usage.InputTokenDetails.CachedTokens != 0 || usage.InputTokenDetails.CachedCreationTokens != 0 ||
		usage.InputTokenDetails.CacheWriteTokens != 0 || usage.InputTokenDetails.TextTokens != 0 ||
		usage.InputTokenDetails.AudioTokens != 0 || usage.InputTokenDetails.ImageTokens != 0 ||
		usage.OutputTokenDetails.TextTokens != 0 || usage.OutputTokenDetails.AudioTokens != 0 ||
		usage.OutputTokenDetails.ImageTokens != 0 || usage.OutputTokenDetails.ReasoningTokens != 0
}

func cloneRealtimeUsage(usage *dto.RealtimeUsage) *dto.RealtimeUsage {
	clone := &dto.RealtimeUsage{}
	addRealtimeUsage(clone, usage)
	return clone
}

func addRealtimeUsage(dst, src *dto.RealtimeUsage) {
	if dst == nil || src == nil {
		return
	}
	dst.TotalTokens = common.SaturatingTokenSum(dst.TotalTokens, src.TotalTokens)
	dst.InputTokens = common.SaturatingTokenSum(dst.InputTokens, src.InputTokens)
	dst.OutputTokens = common.SaturatingTokenSum(dst.OutputTokens, src.OutputTokens)
	dst.InputTokenDetails.CachedTokens = common.SaturatingTokenSum(dst.InputTokenDetails.CachedTokens, src.InputTokenDetails.CachedTokens)
	dst.InputTokenDetails.CachedCreationTokens = common.SaturatingTokenSum(dst.InputTokenDetails.CachedCreationTokens, src.InputTokenDetails.CachedCreationTokens)
	dst.InputTokenDetails.CacheWriteTokens = common.SaturatingTokenSum(dst.InputTokenDetails.CacheWriteTokens, src.InputTokenDetails.CacheWriteTokens)
	dst.InputTokenDetails.TextTokens = common.SaturatingTokenSum(dst.InputTokenDetails.TextTokens, src.InputTokenDetails.TextTokens)
	dst.InputTokenDetails.AudioTokens = common.SaturatingTokenSum(dst.InputTokenDetails.AudioTokens, src.InputTokenDetails.AudioTokens)
	dst.InputTokenDetails.ImageTokens = common.SaturatingTokenSum(dst.InputTokenDetails.ImageTokens, src.InputTokenDetails.ImageTokens)
	dst.OutputTokenDetails.TextTokens = common.SaturatingTokenSum(dst.OutputTokenDetails.TextTokens, src.OutputTokenDetails.TextTokens)
	dst.OutputTokenDetails.AudioTokens = common.SaturatingTokenSum(dst.OutputTokenDetails.AudioTokens, src.OutputTokenDetails.AudioTokens)
	dst.OutputTokenDetails.ImageTokens = common.SaturatingTokenSum(dst.OutputTokenDetails.ImageTokens, src.OutputTokenDetails.ImageTokens)
	dst.OutputTokenDetails.ReasoningTokens = common.SaturatingTokenSum(dst.OutputTokenDetails.ReasoningTokens, src.OutputTokenDetails.ReasoningTokens)
}
