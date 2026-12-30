package concurrency

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	SettingName = "concurrency"

	OptionEnabled                  = "concurrency.enabled"
	OptionGlobalDefaultConcurrency = "concurrency.global_default_concurrency"
	OptionCodeOverridePolicy       = "concurrency.code_override_policy"
	OptionCounterTtlSeconds        = "concurrency.counter_ttl_seconds"
	OptionQueueWaitMs              = "concurrency.queue_wait_ms"

	OverridePolicyMax    = "max"
	OverridePolicyLatest = "latest"

	DefaultGlobalDefaultConcurrency = 2
	DefaultCodeOverridePolicy       = OverridePolicyMax
	DefaultCounterTtlSeconds        = 600
	DefaultQueueWaitMs              = 5000

	maxGlobalDefaultConcurrency = math.MaxInt32
	minCounterTtlSeconds        = 1
	maxCounterTtlSeconds        = 24 * 60 * 60
	minQueueWaitMs              = 1
	maxQueueWaitMs              = 60000
)

// Setting is the layered concurrency configuration registered under
// "concurrency". Production options do not carry concurrency.* yet, so every
// default matches the legacy setting/concurrency.go values.
type Setting struct {
	Enabled                  bool   `json:"enabled"`
	GlobalDefaultConcurrency int    `json:"global_default_concurrency"`
	CodeOverridePolicy       string `json:"code_override_policy"`
	CounterTtlSeconds        int    `json:"counter_ttl_seconds"`
	QueueWaitMs              int    `json:"queue_wait_ms"`
}

var setting = Setting{
	Enabled:                  false,
	GlobalDefaultConcurrency: DefaultGlobalDefaultConcurrency,
	CodeOverridePolicy:       DefaultCodeOverridePolicy,
	CounterTtlSeconds:        DefaultCounterTtlSeconds,
	QueueWaitMs:              DefaultQueueWaitMs,
}

func init() {
	RegisterConfig()
}

func RegisterConfig() {
	config.GlobalConfig.Register(SettingName, &setting)
}

func GetSetting() Setting {
	common.OptionMapRWMutex.RLock()
	current := setting
	common.OptionMapRWMutex.RUnlock()
	return NormalizeSetting(current)
}

func NormalizeOverridePolicy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case OverridePolicyLatest:
		return OverridePolicyLatest
	default:
		return OverridePolicyMax
	}
}

func NormalizeSetting(raw Setting) Setting {
	normalized := raw
	normalized.CodeOverridePolicy = NormalizeOverridePolicy(raw.CodeOverridePolicy)
	if normalized.GlobalDefaultConcurrency <= 0 || normalized.GlobalDefaultConcurrency > maxGlobalDefaultConcurrency {
		normalized.GlobalDefaultConcurrency = DefaultGlobalDefaultConcurrency
	}
	if normalized.CounterTtlSeconds < minCounterTtlSeconds || normalized.CounterTtlSeconds > maxCounterTtlSeconds {
		normalized.CounterTtlSeconds = DefaultCounterTtlSeconds
	}
	if normalized.QueueWaitMs < minQueueWaitMs || normalized.QueueWaitMs > maxQueueWaitMs {
		normalized.QueueWaitMs = DefaultQueueWaitMs
	}
	return normalized
}

func ValidateSetting(candidate Setting) error {
	if candidate.GlobalDefaultConcurrency <= 0 || candidate.GlobalDefaultConcurrency > maxGlobalDefaultConcurrency {
		return errors.New("global default concurrency must be a positive integer up to 2147483647")
	}
	if candidate.CounterTtlSeconds < minCounterTtlSeconds || candidate.CounterTtlSeconds > maxCounterTtlSeconds {
		return errors.New("concurrency counter TTL must be between 1 and 86400 seconds")
	}
	if candidate.QueueWaitMs < minQueueWaitMs || candidate.QueueWaitMs > maxQueueWaitMs {
		return errors.New("concurrency queue wait must be between 1 and 60000 milliseconds")
	}
	return ValidateConcurrencyCodeOverridePolicy(candidate.CodeOverridePolicy)
}

func ValidateGlobalDefaultConcurrency(raw string) error {
	value, err := parsePositiveOptionInt(raw)
	if err != nil {
		return errors.New("global default concurrency must be a positive integer")
	}
	if value > maxGlobalDefaultConcurrency {
		return errors.New("global default concurrency must not exceed 2147483647")
	}
	return nil
}

func ValidateConcurrencyCounterTtlSeconds(raw string) error {
	value, err := parsePositiveOptionInt(raw)
	if err != nil || value > maxCounterTtlSeconds {
		return errors.New("concurrency counter TTL must be between 1 and 86400 seconds")
	}
	return nil
}

func ValidateConcurrencyQueueWaitMs(raw string) error {
	value, err := parsePositiveOptionInt(raw)
	if err != nil || value > maxQueueWaitMs {
		return errors.New("concurrency queue wait must be between 1 and 60000 milliseconds")
	}
	return nil
}

func ValidateConcurrencyCodeOverridePolicy(raw string) error {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized != OverridePolicyMax && normalized != OverridePolicyLatest {
		return errors.New("concurrency override policy must be max or latest")
	}
	return nil
}

func parsePositiveOptionInt(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("empty")
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	if value <= 0 {
		return 0, errors.New("must be positive")
	}
	return value, nil
}

type UserConcurrencySnapshot struct {
	UserId            int    `json:"user_id"`
	GlobalDefault     int    `json:"global_default"`
	UserOverride      *int   `json:"user_override,omitempty"`
	CodeStackTotal    int    `json:"code_stack_total"`
	CodeOverrideValue int    `json:"code_override_value"`
	OverridePolicy    string `json:"override_policy"`
	EffectiveLimit    int    `json:"effective_limit"`
}

func BuildUserConcurrencySnapshot(user *model.User, now int64) (*UserConcurrencySnapshot, error) {
	if user == nil {
		return nil, errors.New("user is nil")
	}
	if user.Id <= 0 {
		return nil, errors.New("invalid user id")
	}
	override, err := GetUserConcurrencyOverride(user.Id)
	if err != nil {
		return nil, err
	}
	return BuildUserConcurrencySnapshotFromValues(user.Id, override, now)
}

func BuildUserConcurrencySnapshotFromValues(userId int, override *int, now int64) (*UserConcurrencySnapshot, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	if now <= 0 {
		now = common.GetTimestamp()
	}
	current := GetSetting()
	stackTotal, codeOverride, err := ComputeUserConcurrencyBenefit(userId, current.CodeOverridePolicy, now)
	if err != nil {
		return nil, err
	}
	globalDefault := current.GlobalDefaultConcurrency
	if globalDefault <= 0 {
		globalDefault = 1
	}
	base := globalDefault
	if override != nil && *override > 0 {
		base = *override
	}
	if codeOverride > base {
		base = codeOverride
	}
	effective := base + stackTotal
	if effective <= 0 {
		effective = 1
	}
	return &UserConcurrencySnapshot{
		UserId:            userId,
		GlobalDefault:     globalDefault,
		UserOverride:      override,
		CodeStackTotal:    stackTotal,
		CodeOverrideValue: codeOverride,
		OverridePolicy:    current.CodeOverridePolicy,
		EffectiveLimit:    effective,
	}, nil
}

func GetUserConcurrencySnapshot(userId int) (*UserConcurrencySnapshot, error) {
	override, err := GetUserConcurrencyOverride(userId)
	if err != nil {
		return nil, err
	}
	return BuildUserConcurrencySnapshotFromValues(userId, override, common.GetTimestamp())
}
