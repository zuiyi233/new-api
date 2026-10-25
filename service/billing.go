package service

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	BillingSourceWallet       = "wallet"
	BillingSourceSubscription = "subscription"

	billingSettlementAttempts = 3
)

// BillingSettlementAPIError converts an accounting failure into a terminal
// relay error. Retrying the upstream request after the provider already
// succeeded could charge the user twice, so settlement failures must skip
// channel retry while remaining visible to the caller.
func BillingSettlementAPIError(err error) *types.NewAPIError {
	if err == nil {
		return nil
	}
	return types.NewErrorWithStatusCode(
		err,
		types.ErrorCodeUpdateDataError,
		http.StatusInternalServerError,
		types.ErrOptionWithSkipRetry(),
		types.ErrOptionWithClientMessage("billing settlement failed", "server_error", types.ErrorCodeUpdateDataError),
	)
}

// PreConsumeBilling 根据用户计费偏好创建 BillingSession 并执行预扣费。
// 会话存储在 relayInfo.Billing 上，供后续 Settle / Refund 使用。
// 会话已存在时（任务重试换到另一个渠道）把预扣补到 preConsumedQuota，
// 和首次预扣一样必须由余额覆盖。
func PreConsumeBilling(c *gin.Context, preConsumedQuota int, relayInfo *relaycommon.RelayInfo) *types.NewAPIError {
	if relayInfo != nil && relayInfo.QuotaClamp != nil {
		return types.NewErrorWithStatusCode(
			relayInfo.QuotaClamp,
			types.ErrorCodeModelPriceError,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if preConsumedQuota < 0 || preConsumedQuota > common.MaxQuota {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("pre-consume quota is outside billing bounds: %d", preConsumedQuota),
			types.ErrorCodeModelPriceError,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if relayInfo != nil && relayInfo.Billing != nil {
		// LOCAL-ADAPT: 从未 prepare 的本地会话（funding 为空，如 P1-A 占位会话）
		// 按首次预扣处理，走下方完整 preConsume / durable settlement 流程；其余
		// 情形（含第三方 BillingSettler 实现）一律走上游 55e2ae54d 补扣语义。
		if session, ok := relayInfo.Billing.(*BillingSession); !ok || session.funding != nil {
			if err := relayInfo.Billing.ReserveBeforeSubmit(preConsumedQuota); err != nil {
				var apiErr *types.NewAPIError
				if errors.As(err, &apiErr) {
					return apiErr
				}
				return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry())
			}
			return nil
		}
	}
	prepare := billingSessionPrepare(func(session *BillingSession, plannedQuota int) *types.NewAPIError {
		// Publish the session before the first quota side effect so the durable
		// reservation builder can freeze the selected funding source.
		relayInfo.Billing = session
		if !CanUseRelayBillingSettlement(relayInfo) {
			return nil
		}
		if _, err := ensureRelayBillingReservationForSession(relayInfo, session, plannedQuota); err != nil {
			relayInfo.Billing = nil
			return types.NewErrorWithStatusCode(
				err,
				types.ErrorCodeUpdateDataError,
				http.StatusInternalServerError,
				types.ErrOptionWithSkipRetry(),
			)
		}
		relayInfo.RelayBillingSettlementPrepared = true
		return nil
	})
	session, apiErr := newBillingSession(c, relayInfo, preConsumedQuota, prepare)
	if apiErr != nil {
		return apiErr
	}
	if CanUseRelayBillingSettlement(relayInfo) {
		if _, err := model.MarkRelayBillingPreConsumeCompleted(relayInfo.RequestId, relayInfo.SubscriptionId); err != nil {
			rollbackErr := session.RollbackPreConsume(c)
			relayInfo.Billing = nil
			if rollbackErr != nil {
				err = fmt.Errorf("mark relay pre-consume completed: %w; rollback failed: %v", err, rollbackErr)
			}
			return types.NewErrorWithStatusCode(
				err,
				types.ErrorCodeUpdateDataError,
				http.StatusInternalServerError,
				types.ErrOptionWithSkipRetry(),
			)
		}
	}
	relayInfo.Billing = session
	return nil
}

// ---------------------------------------------------------------------------
// SettleBilling — 后结算辅助函数
// ---------------------------------------------------------------------------

// SettleBilling 执行计费结算。如果 RelayInfo 上有 BillingSession 则通过 session 结算，
// 否则回退到旧的 PostConsumeQuota 路径（兼容按次计费等场景）。
func SettleBilling(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, actualQuota int) error {
	if actualQuota < 0 || actualQuota > common.MaxQuota {
		return fmt.Errorf("settlement actual quota is outside billing bounds: %d", actualQuota)
	}
	if relayInfo.Billing != nil {
		preConsumed := relayInfo.Billing.GetPreConsumedQuota()
		delta := actualQuota - preConsumed

		if delta > 0 {
			logger.LogInfo(ctx, fmt.Sprintf("预扣费后补扣费：%s（实际消耗：%s，预扣费：%s）",
				logger.FormatQuota(delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else if delta < 0 {
			logger.LogInfo(ctx, fmt.Sprintf("预扣费后返还扣费：%s（实际消耗：%s，预扣费：%s）",
				logger.FormatQuota(-delta),
				logger.FormatQuota(actualQuota),
				logger.FormatQuota(preConsumed),
			))
		} else {
			logger.LogInfo(ctx, fmt.Sprintf("预扣费与实际消耗一致，无需调整：%s（按次计费）",
				logger.FormatQuota(actualQuota),
			))
		}

		if err := settleBillingWithRetry(ctx, relayInfo.Billing, actualQuota); err != nil {
			return err
		}

		// 发送额度通知（订阅计费使用订阅剩余额度）
		if actualQuota != 0 {
			if relayInfo.BillingSource == BillingSourceSubscription {
				checkAndSendSubscriptionQuotaNotify(relayInfo)
			} else {
				checkAndSendQuotaNotify(relayInfo, actualQuota-preConsumed, preConsumed)
			}
		}
		return nil
	}

	// 回退：无 BillingSession 时使用旧路径
	quotaDelta := actualQuota - relayInfo.FinalPreConsumedQuota
	if quotaDelta != 0 {
		return PostConsumeQuota(relayInfo, quotaDelta, relayInfo.FinalPreConsumedQuota, true)
	}
	return nil
}

func settleBillingWithRetry(ctx *gin.Context, billing relaycommon.BillingSettler, actualQuota int) error {
	if billing == nil {
		return fmt.Errorf("billing session is nil")
	}

	var lastErr error
	for attempt := 0; attempt < billingSettlementAttempts; attempt++ {
		if err := billing.Settle(actualQuota); err == nil {
			return nil
		} else {
			lastErr = err
		}

		if attempt == billingSettlementAttempts-1 {
			break
		}
		if ctx == nil || ctx.Request == nil {
			time.Sleep(time.Duration(50*(1<<attempt)) * time.Millisecond)
			continue
		}
		select {
		case <-ctx.Request.Context().Done():
			return lastErr
		case <-time.After(time.Duration(50*(1<<attempt)) * time.Millisecond):
		}
	}

	return fmt.Errorf("billing settlement failed after %d attempts: %w", billingSettlementAttempts, lastErr)
}
