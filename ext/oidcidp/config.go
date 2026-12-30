package oidcidp

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	SettingName = "oidc_provider"

	OptionEnabled                     = "oidc_provider.enabled"
	OptionIssuer                      = "oidc_provider.issuer"
	OptionCleanupIntervalSeconds      = "oidc_provider.cleanup_interval_seconds"
	OptionAuthorizationCodeTTLSeconds = "oidc_provider.authorization_code_ttl_seconds"
	OptionAccessTokenTTLSeconds       = "oidc_provider.access_token_ttl_seconds"
	OptionRefreshTokenTTLSeconds      = "oidc_provider.refresh_token_ttl_seconds"

	DefaultEnabled                     = true
	DefaultCleanupIntervalSeconds      = 600
	DefaultAuthorizationCodeTTLSeconds = 300
	DefaultAccessTokenTTLSeconds       = 3600
	DefaultRefreshTokenTTLSeconds      = 2592000

	maxCleanupIntervalSeconds      = 24 * 60 * 60
	maxAuthorizationCodeTTLSeconds = 60 * 60
	maxAccessTokenTTLSeconds       = 7 * 24 * 60 * 60
	maxRefreshTokenTTLSeconds      = 365 * 24 * 60 * 60

	envEnabled                = "OIDC_PROVIDER_ENABLED"
	envIssuer                 = "OIDC_PROVIDER_ISSUER"
	envCleanupIntervalSeconds = "OIDC_PROVIDER_CLEANUP_INTERVAL_SECONDS"
)

// Setting is the layered oidc_provider configuration registered under
// "oidc_provider". Production options do not carry oidc_provider.* yet, so the
// defaults match the legacy OIDC provider behavior.
type Setting struct {
	Enabled                     bool   `json:"enabled"`
	Issuer                      string `json:"issuer"`
	CleanupIntervalSeconds      int    `json:"cleanup_interval_seconds"`
	AuthorizationCodeTTLSeconds int    `json:"authorization_code_ttl_seconds"`
	AccessTokenTTLSeconds       int    `json:"access_token_ttl_seconds"`
	RefreshTokenTTLSeconds      int    `json:"refresh_token_ttl_seconds"`
}

var setting = DefaultSetting()

func DefaultSetting() Setting {
	return Setting{
		Enabled:                     DefaultEnabled,
		Issuer:                      "",
		CleanupIntervalSeconds:      DefaultCleanupIntervalSeconds,
		AuthorizationCodeTTLSeconds: DefaultAuthorizationCodeTTLSeconds,
		AccessTokenTTLSeconds:       DefaultAccessTokenTTLSeconds,
		RefreshTokenTTLSeconds:      DefaultRefreshTokenTTLSeconds,
	}
}

func RegisterConfig() {
	config.GlobalConfig.Register(SettingName, &setting)
}

// GetSetting returns the normalized configuration with environment overrides
// applied. OIDC_PROVIDER_ENABLED, OIDC_PROVIDER_ISSUER and
// OIDC_PROVIDER_CLEANUP_INTERVAL_SECONDS keep precedence over stored options.
func GetSetting() Setting {
	common.OptionMapRWMutex.RLock()
	current := setting
	common.OptionMapRWMutex.RUnlock()
	return applyOIDCEnvOverrides(NormalizeSetting(current))
}

func NormalizeSetting(raw Setting) Setting {
	normalized := raw
	normalized.Issuer = normalizeIssuer(raw.Issuer)
	normalized.CleanupIntervalSeconds = normalizeSeconds(raw.CleanupIntervalSeconds, DefaultCleanupIntervalSeconds, maxCleanupIntervalSeconds)
	normalized.AuthorizationCodeTTLSeconds = normalizeSeconds(raw.AuthorizationCodeTTLSeconds, DefaultAuthorizationCodeTTLSeconds, maxAuthorizationCodeTTLSeconds)
	normalized.AccessTokenTTLSeconds = normalizeSeconds(raw.AccessTokenTTLSeconds, DefaultAccessTokenTTLSeconds, maxAccessTokenTTLSeconds)
	normalized.RefreshTokenTTLSeconds = normalizeSeconds(raw.RefreshTokenTTLSeconds, DefaultRefreshTokenTTLSeconds, maxRefreshTokenTTLSeconds)
	return normalized
}

func normalizeIssuer(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func normalizeSeconds(value, fallback, maxValue int) int {
	if value <= 0 || value > maxValue {
		return fallback
	}
	return value
}

func applyOIDCEnvOverrides(current Setting) Setting {
	result := current
	if raw := strings.TrimSpace(os.Getenv(envEnabled)); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			common.SysError(common.LogText("failed to parse %s: %s, keeping configured value", envEnabled, err.Error()))
		} else {
			result.Enabled = parsed
		}
	}
	if issuer := strings.TrimSpace(os.Getenv(envIssuer)); issuer != "" {
		result.Issuer = normalizeIssuer(issuer)
	}
	if raw := strings.TrimSpace(os.Getenv(envCleanupIntervalSeconds)); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			common.SysError(common.LogText("failed to parse %s: %s, keeping configured value", envCleanupIntervalSeconds, err.Error()))
		} else {
			result.CleanupIntervalSeconds = normalizeSeconds(parsed, DefaultCleanupIntervalSeconds, maxCleanupIntervalSeconds)
		}
	}
	return result
}

func (s Setting) cleanupInterval() time.Duration {
	return time.Duration(s.CleanupIntervalSeconds) * time.Second
}

func (s Setting) authorizationCodeTTL() time.Duration {
	return time.Duration(s.AuthorizationCodeTTLSeconds) * time.Second
}

func (s Setting) accessTokenTTL() time.Duration {
	return time.Duration(s.AccessTokenTTLSeconds) * time.Second
}

func (s Setting) refreshTokenTTL() time.Duration {
	return time.Duration(s.RefreshTokenTTLSeconds) * time.Second
}
