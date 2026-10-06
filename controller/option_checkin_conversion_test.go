package controller

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertCheckinOptionValueNumericRoundTrip(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
	})

	storageValue, err := convertCheckinOptionValueToStorage("checkin_setting.min_quota", "0.05")
	if err != nil {
		t.Fatalf("convert to storage failed: %v", err)
	}
	if storageValue != "25000" {
		t.Fatalf("expected storage value 25000, got %s", storageValue)
	}

	displayValue, err := convertCheckinOptionValueForDisplay("checkin_setting.min_quota", storageValue)
	if err != nil {
		t.Fatalf("convert to display failed: %v", err)
	}
	if displayValue != "0.05" {
		t.Fatalf("expected display value 0.05, got %s", displayValue)
	}

	entryStorage, err := convertCheckinOptionValueToStorage("checkin_setting.entry_min_quota", "0.01")
	if err != nil {
		t.Fatalf("convert entry min quota to storage failed: %v", err)
	}
	if entryStorage != "5000" {
		t.Fatalf("expected entry storage value 5000, got %s", entryStorage)
	}
}

func TestConvertCheckinOptionValueBandsRoundTrip(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
	})

	input := `[{"min_quota":0.05,"max_quota":0.2,"weight":70},{"min_quota":0.2,"max_quota":0.6,"weight":25}]`
	storageValue, err := convertCheckinOptionValueToStorage("checkin_setting.basic_reward_bands", input)
	if err != nil {
		t.Fatalf("convert bands to storage failed: %v", err)
	}

	var storageBands []operation_setting.CheckinRewardBand
	if err = common.UnmarshalJsonStr(storageValue, &storageBands); err != nil {
		t.Fatalf("unmarshal storage bands failed: %v", err)
	}
	if len(storageBands) != 2 {
		t.Fatalf("expected 2 storage bands, got %d", len(storageBands))
	}
	if storageBands[0].MinQuota != 25000 || storageBands[0].MaxQuota != 100000 {
		t.Fatalf("unexpected storage band[0]: %+v", storageBands[0])
	}

	displayValue, err := convertCheckinOptionValueForDisplay("checkin_setting.basic_reward_bands", storageValue)
	if err != nil {
		t.Fatalf("convert bands to display failed: %v", err)
	}

	var displayBands []checkinRewardBandAmount
	if err = common.UnmarshalJsonStr(displayValue, &displayBands); err != nil {
		t.Fatalf("unmarshal display bands failed: %v", err)
	}
	if len(displayBands) != 2 {
		t.Fatalf("expected 2 display bands, got %d", len(displayBands))
	}
	if math.Abs(displayBands[0].MinQuota-0.05) > 0.000001 || math.Abs(displayBands[0].MaxQuota-0.2) > 0.000001 {
		t.Fatalf("unexpected display band[0]: %+v", displayBands[0])
	}

	entryInput := `[{"min_quota":0.01,"max_quota":0.05,"weight":72}]`
	entryStorage, err := convertCheckinOptionValueToStorage("checkin_setting.entry_reward_bands", entryInput)
	if err != nil {
		t.Fatalf("convert entry bands to storage failed: %v", err)
	}
	entryDisplay, err := convertCheckinOptionValueForDisplay("checkin_setting.entry_reward_bands", entryStorage)
	if err != nil {
		t.Fatalf("convert entry bands to display failed: %v", err)
	}

	var entryBands []checkinRewardBandAmount
	if err = common.UnmarshalJsonStr(entryDisplay, &entryBands); err != nil {
		t.Fatalf("unmarshal entry display bands failed: %v", err)
	}
	if len(entryBands) != 1 {
		t.Fatalf("expected 1 entry display band, got %d", len(entryBands))
	}
	if math.Abs(entryBands[0].MinQuota-0.01) > 0.000001 || math.Abs(entryBands[0].MaxQuota-0.05) > 0.000001 {
		t.Fatalf("unexpected entry display band: %+v", entryBands[0])
	}
}

func TestConvertCheckinOptionValueLegacyQuotaCompatibility(t *testing.T) {
	legacyValue := "25000000"
	storageValue, err := convertCheckinOptionValueToStorage("checkin_setting.basic_min_balance_quota", legacyValue)
	if err != nil {
		t.Fatalf("convert legacy value failed: %v", err)
	}
	if storageValue != legacyValue {
		t.Fatalf("expected legacy value unchanged, got %s", storageValue)
	}
}

func TestConvertCheckinOptionValueMilestoneRewardsRoundTrip(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
	})

	input := `[{"days":7,"reward_ratio":0.01,"reward_cap_quota":5},{"days":30,"reward_ratio":0.03,"reward_cap_quota":30}]`
	storageValue, err := convertCheckinOptionValueToStorage("checkin_setting.milestone_rewards", input)
	if err != nil {
		t.Fatalf("convert milestone rewards to storage failed: %v", err)
	}

	var storageRewards []operation_setting.CheckinMilestoneReward
	if err = common.UnmarshalJsonStr(storageValue, &storageRewards); err != nil {
		t.Fatalf("unmarshal storage milestone rewards failed: %v", err)
	}
	if len(storageRewards) != 2 {
		t.Fatalf("expected 2 milestone rewards, got %d", len(storageRewards))
	}
	if storageRewards[0].RewardCapQuota != int(5*common.QuotaPerUnit) {
		t.Fatalf("unexpected milestone reward cap storage value: %+v", storageRewards[0])
	}

	displayValue, err := convertCheckinOptionValueForDisplay("checkin_setting.milestone_rewards", storageValue)
	if err != nil {
		t.Fatalf("convert milestone rewards to display failed: %v", err)
	}

	var displayRewards []checkinMilestoneRewardAmount
	if err = common.UnmarshalJsonStr(displayValue, &displayRewards); err != nil {
		t.Fatalf("unmarshal display milestone rewards failed: %v", err)
	}
	if len(displayRewards) != 2 {
		t.Fatalf("expected 2 milestone rewards, got %d", len(displayRewards))
	}
	if math.Abs(displayRewards[1].RewardCapQuota-30) > 0.000001 {
		t.Fatalf("unexpected display milestone reward: %+v", displayRewards[1])
	}
}

// TestConvertCheckinOptionValueRejectsNonFiniteOrNegativeAmount 固定金额换算
// 的失败语义：
//   - NaN 与 ±Inf（含 Inf 别名）显式拒绝——+Inf 此前触发 legacy 分支
//     int(math.Round(+Inf)) 会产出垃圾串，NaN/-Inf 被 amountToQuotaValue
//     静默转 0；
//   - 负值显式拒绝——非 legacy 分支此前被静默转 0，必须改报错；
//   - 0 保持合法：转 storage 后为 "0"。
func TestConvertCheckinOptionValueRejectsNonFiniteOrNegativeAmount(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
	})

	for _, value := range []string{"NaN", "+Inf", "-Inf", "Inf"} {
		t.Run(value, func(t *testing.T) {
			_, err := convertCheckinOptionValueToStorage("checkin_setting.min_quota", value)
			require.Error(t, err, "非有限值 %q 必须显式拒绝而非产出垃圾/零值", value)
		})
	}
	for _, value := range []string{"-1", "-0.5"} {
		t.Run(value, func(t *testing.T) {
			_, err := convertCheckinOptionValueToStorage("checkin_setting.min_quota", value)
			require.Error(t, err, "负值 %q 必须显式拒绝而非静默转 0", value)
		})
	}

	zeroValue, err := convertCheckinOptionValueToStorage("checkin_setting.min_quota", "0")
	require.NoError(t, err)
	assert.Equal(t, "0", zeroValue, "0 值保持合法并转为无单位配额 0")
}

// TestQuotaToAmountValueSixDecimalPrecision 固定 quotaToAmountValue 的 6 位
// 小数精度：QuotaPerUnit=500000 时 4 位小数会把每单位量化 50 quota，6 位可
// 保留每单位 0.5 quota，减少 display↔storage 往返量化漂移。
func TestQuotaToAmountValueSixDecimalPrecision(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = originalQuotaPerUnit
	})

	assert.Equal(t, 0.250001, quotaToAmountValue(125000.5), "6 位小数必须保留小于 0.0001 的精度")
	assert.Equal(t, 0.05, quotaToAmountValue(25000), "整单位小数不受精度提升影响")
}
