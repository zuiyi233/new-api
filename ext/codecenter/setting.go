package codecenter

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	SettingName = "code_center"

	DefaultGiftQuotaScanIntervalSeconds = 60
	DefaultGiftQuotaScanBatchSize       = 100

	maxGiftQuotaScanIntervalSeconds = 24 * 60 * 60
	maxGiftQuotaScanBatchSize       = 1000
)

type Setting struct {
	GiftQuotaScanIntervalSeconds int `json:"gift_quota_scan_interval_seconds"`
	GiftQuotaScanBatchSize       int `json:"gift_quota_scan_batch_size"`
}

var setting = Setting{
	GiftQuotaScanIntervalSeconds: DefaultGiftQuotaScanIntervalSeconds,
	GiftQuotaScanBatchSize:       DefaultGiftQuotaScanBatchSize,
}

func RegisterConfig() {
	config.GlobalConfig.Register(SettingName, &setting)
}

func NormalizeSetting(raw Setting) Setting {
	normalized := raw
	if normalized.GiftQuotaScanIntervalSeconds <= 0 || normalized.GiftQuotaScanIntervalSeconds > maxGiftQuotaScanIntervalSeconds {
		normalized.GiftQuotaScanIntervalSeconds = DefaultGiftQuotaScanIntervalSeconds
	}
	if normalized.GiftQuotaScanBatchSize <= 0 || normalized.GiftQuotaScanBatchSize > maxGiftQuotaScanBatchSize {
		normalized.GiftQuotaScanBatchSize = DefaultGiftQuotaScanBatchSize
	}
	return normalized
}

func GetSetting() Setting {
	common.OptionMapRWMutex.RLock()
	current := setting
	common.OptionMapRWMutex.RUnlock()
	return NormalizeSetting(current)
}
