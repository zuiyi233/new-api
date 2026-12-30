package egress

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/ext/channelpolicy"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"

	"github.com/gin-gonic/gin"
)

const (
	egressSettingName = "egress"

	DefaultProbeIntervalSeconds         = 60
	DefaultHeartbeatIntervalSeconds     = 30
	DefaultProbeTimeoutSeconds          = 10
	DefaultFailureCooldownSeconds       = 30
	DefaultConcurrencyCounterTtlSeconds = 600

	egressOriginalProxyContextKey = "ext_egress_original_proxy"
	egressResolutionContextKey    = "ext_egress_resolution"
	failClosedEgressProxyURL      = "egress-required-unavailable"
)

type Setting struct {
	ProbeIntervalSeconds          int `json:"probe_interval_seconds"`
	HeartbeatIntervalSeconds      int `json:"heartbeat_interval_seconds"`
	ProbeTimeoutSeconds           int `json:"probe_timeout_seconds"`
	DefaultFailureCooldownSeconds int `json:"default_failure_cooldown_seconds"`
	ConcurrencyCounterTtlSeconds  int `json:"concurrency_counter_ttl_seconds"`
}

var egressSetting = Setting{
	ProbeIntervalSeconds:          DefaultProbeIntervalSeconds,
	HeartbeatIntervalSeconds:      DefaultHeartbeatIntervalSeconds,
	ProbeTimeoutSeconds:           DefaultProbeTimeoutSeconds,
	DefaultFailureCooldownSeconds: DefaultFailureCooldownSeconds,
	ConcurrencyCounterTtlSeconds:  DefaultConcurrencyCounterTtlSeconds,
}

func RegisterConfig() {
	config.GlobalConfig.Register(egressSettingName, &egressSetting)
}

func GetSetting() Setting {
	common.OptionMapRWMutex.RLock()
	current := egressSetting
	common.OptionMapRWMutex.RUnlock()
	return normalizeEgressSetting(current)
}

func normalizeEgressSetting(raw Setting) Setting {
	normalized := raw
	if normalized.ProbeIntervalSeconds <= 0 {
		normalized.ProbeIntervalSeconds = DefaultProbeIntervalSeconds
	}
	if normalized.HeartbeatIntervalSeconds <= 0 {
		normalized.HeartbeatIntervalSeconds = DefaultHeartbeatIntervalSeconds
	}
	if normalized.ProbeTimeoutSeconds <= 0 {
		normalized.ProbeTimeoutSeconds = DefaultProbeTimeoutSeconds
	}
	if normalized.DefaultFailureCooldownSeconds <= 0 {
		normalized.DefaultFailureCooldownSeconds = DefaultFailureCooldownSeconds
	}
	if normalized.ConcurrencyCounterTtlSeconds <= 0 {
		normalized.ConcurrencyCounterTtlSeconds = DefaultConcurrencyCounterTtlSeconds
	}
	return normalized
}

func defaultEgressFailureCooldownSeconds() int {
	return GetSetting().DefaultFailureCooldownSeconds
}

func egressHeartbeatInterval() time.Duration {
	return time.Duration(GetSetting().HeartbeatIntervalSeconds) * time.Second
}

func egressProbeInterval() time.Duration {
	return time.Duration(GetSetting().ProbeIntervalSeconds) * time.Second
}

var _ ext.Module = (*Module)(nil)

type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "egress"
}

func (*Module) Models() []any {
	return []any{&EgressNode{}}
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) RegisterEarlyHooks() {
	service.LocalProxyResolver = resolveLocalProxy
	service.LocalEgressAfterDo = handleLocalEgressAfterDo
	service.LocalTaskProxyResolver = resolveLocalTaskProxy
}

func (*Module) StartJobs(ctx context.Context) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	service.RegisterSystemTaskHandler(newProbeHandler())
	if model.DB == nil {
		common.SysLog(common.LogText("egress: database is not initialized, skipping heartbeat job"))
		return nil, nil
	}
	return startEgressHeartbeatJob(ctx), nil
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	group := api.Group("/egress-nodes")
	group.Use(middleware.RootAuth())
	group.GET("/", GetEgressNodes)
	group.POST("/", CreateEgressNode)
	group.POST("/heartbeat/current", RefreshCurrentEgressNode)
	group.POST("/cleanup/historical", CleanupHistoricalEgressNodes)
	group.POST("/:id/probe", HandleProbeEgressNode)
	group.GET("/:id", GetEgressNode)
	group.PUT("/:id", UpdateEgressNode)
	group.DELETE("/:id", HandleDeleteEgressNode)
}

func resolveLocalProxy(c *gin.Context, fallbackProxy string) string {
	if c == nil {
		return fallbackProxy
	}
	channelID := common.GetContextKeyInt(c, constant.ContextKeyChannelId)
	if channelID <= 0 {
		return fallbackProxy
	}
	originalFallback := fallbackProxy
	if saved, exists := c.Get(egressOriginalProxyContextKey); exists {
		if text, ok := saved.(string); ok {
			originalFallback = text
		}
	} else {
		c.Set(egressOriginalProxyContextKey, fallbackProxy)
	}
	releaseStoredEgressResolution(c)

	policy, ok := channelpolicy.LookupChannelPolicy(channelID)
	if !ok || isDefaultEgressMode(policy.EgressMode) {
		return originalFallback
	}
	resolution, err := ResolveChannelEgress(c, channelID, policy, originalFallback)
	if err != nil {
		if policy.EgressRequired {
			common.SysError(common.LogText("egress: required egress unavailable for channel #%d: %s", channelID, err.Error()))
			return failClosedEgressProxyURL
		}
		common.SysLog(common.LogText("egress: resolve failed for channel #%d, using legacy proxy: %s", channelID, err.Error()))
		return originalFallback
	}
	c.Set(egressResolutionContextKey, resolution)
	return resolution.ProxyURL
}

func isDefaultEgressMode(mode string) bool {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	return normalized == "" || normalized == EgressModeDefault
}

func resolveLocalTaskProxy(channelID int, fallbackProxy string) (string, func()) {
	noop := func() {}
	if channelID <= 0 {
		return fallbackProxy, noop
	}
	policy, ok := channelpolicy.LookupChannelPolicy(channelID)
	if !ok || isDefaultEgressMode(policy.EgressMode) {
		return fallbackProxy, noop
	}
	resolution, err := ResolveChannelEgress(nil, channelID, policy, fallbackProxy)
	if err != nil {
		if policy.EgressRequired {
			common.SysError(common.LogText("egress: required egress unavailable for task channel #%d: %s", channelID, err.Error()))
			return failClosedEgressProxyURL, noop
		}
		common.SysLog(common.LogText("egress: task resolve failed for channel #%d, using legacy proxy: %s", channelID, err.Error()))
		return fallbackProxy, noop
	}
	if resolution == nil {
		return fallbackProxy, noop
	}
	return resolution.ProxyURL, func() {
		ReleaseResolvedEgress(resolution)
	}
}

func handleLocalEgressAfterDo(c *gin.Context, resp *http.Response, err error) {
	if c == nil {
		return
	}
	resolution := storedEgressResolution(c)
	if resolution == nil {
		return
	}
	if err != nil || resp == nil {
		RecordEgressFailure(resolution)
		ReleaseResolvedEgress(resolution)
		clearStoredEgressResolution(c, resolution)
		return
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		RecordEgressFailure(resolution)
	} else {
		RecordEgressSuccess(resolution)
	}
	if resolution.EgressID == "" && resolution.Limit == nil {
		clearStoredEgressResolution(c, resolution)
		return
	}
	if resp.Body == nil {
		ReleaseResolvedEgress(resolution)
		clearStoredEgressResolution(c, resolution)
		return
	}
	resp.Body = &egressReleaseBody{
		ReadCloser: resp.Body,
		release: func() {
			ReleaseResolvedEgress(resolution)
			clearStoredEgressResolution(c, resolution)
		},
	}
}

func storedEgressResolution(c *gin.Context) *EgressResolution {
	value, exists := c.Get(egressResolutionContextKey)
	if !exists || value == nil {
		return nil
	}
	resolution, _ := value.(*EgressResolution)
	return resolution
}

func releaseStoredEgressResolution(c *gin.Context) {
	value, exists := c.Get(egressResolutionContextKey)
	if !exists {
		return
	}
	c.Set(egressResolutionContextKey, nil)
	if resolution, ok := value.(*EgressResolution); ok && resolution != nil {
		ReleaseResolvedEgress(resolution)
	}
}

func clearStoredEgressResolution(c *gin.Context, resolution *EgressResolution) {
	value, exists := c.Get(egressResolutionContextKey)
	if !exists {
		return
	}
	if stored, ok := value.(*EgressResolution); ok && stored == resolution {
		c.Set(egressResolutionContextKey, nil)
	}
}

type egressReleaseBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *egressReleaseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		b.releaseOnce()
	}
	return n, err
}

func (b *egressReleaseBody) Close() error {
	err := b.ReadCloser.Close()
	b.releaseOnce()
	return err
}

func (b *egressReleaseBody) releaseOnce() {
	b.once.Do(func() {
		if b.release != nil {
			b.release()
		}
	})
}
