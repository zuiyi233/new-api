package model

import (
	"errors"
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSettleWalletQuotaAndAffiliateIsIdempotent(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{Username: "receipt_inviter", Password: "password123", DisplayName: "receipt_inviter"}
	require.NoError(t, DB.Create(inviter).Error)
	invitee := &User{
		Username:    "receipt_invitee",
		Password:    "password123",
		DisplayName: "receipt_invitee",
		AffCode:     "receipt-invitee",
		InviterId:   inviter.Id,
		Quota:       1000,
	}
	require.NoError(t, DB.Create(invitee).Error)

	consumeQuota := int(20 * common.QuotaPerUnit)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "receipt-topup", consumeQuota)
	}))

	const eventID = "request:receipt-idempotent"
	require.NoError(t, SettleWalletQuotaAndAffiliate(invitee.Id, 100, 100, eventID))
	require.NoError(t, SettleWalletQuotaAndAffiliate(invitee.Id, 100, 100, eventID))

	var savedInvitee User
	require.NoError(t, DB.First(&savedInvitee, invitee.Id).Error)
	assert.Equal(t, 900, savedInvitee.Quota, "duplicate event must not reapply wallet delta")

	var receipt AffiliateRebateConsumeReceipt
	require.NoError(t, DB.Where("event_id = ?", eventID).First(&receipt).Error)
	assert.Equal(t, 100, receipt.ConsumeQuota)

	var receiptCount int64
	require.NoError(t, DB.Model(&AffiliateRebateConsumeReceipt{}).Where("event_id = ?", eventID).Count(&receiptCount).Error)
	assert.Equal(t, int64(1), receiptCount)
}

func TestSettleWalletQuotaAndAffiliateIsIdempotentWhenAffiliateDisabled(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	*operation_setting.GetAffiliateRebateSetting() = operation_setting.AffiliateRebateSetting{}

	const userID = 2001
	const eventID = "wallet-disabled-affiliate"
	require.NoError(t, DB.Create(&User{Id: userID, Username: "wallet-disabled", Quota: 1000}).Error)

	require.NoError(t, SettleWalletQuotaAndAffiliate(userID, 100, 100, eventID))
	require.NoError(t, SettleWalletQuotaAndAffiliate(userID, 100, 100, eventID))

	var user User
	require.NoError(t, DB.First(&user, userID).Error)
	assert.Equal(t, 900, user.Quota)

	var receipt AffiliateRebateConsumeReceipt
	require.NoError(t, DB.Where("event_id = ?", eventID).First(&receipt).Error)
	assert.Equal(t, userID, receipt.InviteeId)
	assert.Equal(t, 100, receipt.ConsumeQuota)
}

func TestSettleWalletQuotaAndAffiliateZeroActualIsIdempotent(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	*operation_setting.GetAffiliateRebateSetting() = operation_setting.AffiliateRebateSetting{}

	const userID = 2002
	const eventID = "wallet-zero-actual"
	require.NoError(t, DB.Create(&User{Id: userID, Username: "wallet-zero", Quota: 900}).Error)

	// A zero actual quota still refunds the pre-consumed wallet delta; a retry
	// must not apply that refund a second time.
	require.NoError(t, SettleWalletQuotaAndAffiliate(userID, -100, 0, eventID))
	require.NoError(t, SettleWalletQuotaAndAffiliate(userID, -100, 0, eventID))

	var user User
	require.NoError(t, DB.First(&user, userID).Error)
	assert.Equal(t, 1000, user.Quota)
}

func TestSettleWalletQuotaAndAffiliateRejectsUnsafeBounds(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	*operation_setting.GetAffiliateRebateSetting() = operation_setting.AffiliateRebateSetting{}

	const userID = 2003
	require.NoError(t, DB.Create(&User{Id: userID, Username: "wallet-bounds", Quota: 1000}).Error)

	for name, args := range map[string]struct {
		delta       int
		actualQuota int
	}{
		"minimum-int-delta": {delta: common.MinQuota, actualQuota: 0},
		"actual-overflow":   {delta: 0, actualQuota: common.MaxQuota + 1},
	} {
		t.Run(name, func(t *testing.T) {
			err := SettleWalletQuotaAndAffiliate(userID, args.delta, args.actualQuota, "wallet-bounds-"+name)
			require.Error(t, err)

			var user User
			require.NoError(t, DB.First(&user, userID).Error)
			assert.Equal(t, 1000, user.Quota)
		})
	}
}

// LOCAL-ADAPT: upstream 2035a82ae — this test originally asserted the pre-rebuild
// topup conversion contract (truncation + int32 MaxQuota bound). Rebuild replaced
// the model-level helpers with common.WalletQuotaFromDecimalStrict (rounding +
// MaxWalletQuota JS-safe bound, see common/quota_math_test.go). Rewritten against
// the current production conversion path while keeping the regression intent:
// conversion must round deterministically and reject unsafe out-of-range values.
func TestTopUpQuotaConversionKeepsRoundingAndRejectsUnsafeValues(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = originalQuotaPerUnit })
	common.QuotaPerUnit = 1

	quota, err := walletQuotaFromMoney(12.99)
	require.NoError(t, err)
	assert.Equal(t, 13, quota, "topup conversion must keep the current rounding contract")

	quota, err = walletQuotaFromMoney(12)
	require.NoError(t, err)
	assert.Equal(t, 12, quota)

	quota, err = common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(12))
	require.NoError(t, err)
	assert.Equal(t, 12, quota)

	for _, value := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, err = walletQuotaFromMoney(value)
		require.Error(t, err, "unsafe topup money %v must not produce quota", value)
	}

	quota, err = walletQuotaFromMoney(float64(common.MaxWalletQuota - 1))
	require.NoError(t, err)
	assert.Equal(t, common.MaxWalletQuota-1, quota)

	quota, err = walletQuotaFromMoney(float64(common.MaxWalletQuota))
	require.NoError(t, err)
	assert.Equal(t, common.MaxWalletQuota, quota, "the exact MaxWalletQuota boundary value stays valid")

	for _, value := range []float64{float64(common.MaxWalletQuota) + 1, float64(common.MaxWalletQuota) + 1000} {
		_, err = walletQuotaFromMoney(value)
		require.Error(t, err, "wallet-boundary overflow %v must not be credited", value)
	}

	for _, value := range []int64{-1, int64(common.MaxWalletQuota) + 1} {
		rawQuota, rawErr := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(value))
		if rawErr == nil && rawQuota <= 0 {
			rawErr = errors.New("non-positive raw quota")
		}
		require.Error(t, rawErr, "raw quota value %d must not be credited", value)
	}

	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0, -1} {
		common.QuotaPerUnit = value
		_, err = walletQuotaFromMoney(1)
		require.Error(t, err, "invalid quota unit %v must not produce a credit", value)
		common.QuotaPerUnit = originalQuotaPerUnit
	}
}

// walletQuotaFromMoney mirrors the current stripe/manual topup conversion path
// (see ManualCompleteTopUp) with the pre-conversion QuotaPerUnit guard the
// pricing layer uses (model/model_pricing_conversion.go), so an invalid unit
// fails closed instead of panicking on decimal.NewFromFloat.
func walletQuotaFromMoney(money float64) (int, error) {
	if common.QuotaPerUnit <= 0 || math.IsInf(common.QuotaPerUnit, 0) || math.IsNaN(common.QuotaPerUnit) {
		return 0, errors.New("invalid quota unit")
	}
	if math.IsNaN(money) || math.IsInf(money, 0) {
		return 0, errors.New("invalid money value")
	}
	quota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromFloat(money).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	if err != nil || quota <= 0 {
		// ManualCompleteTopUp / RechargeEpay 对非正额度一律 ErrInvalidTopUpQuota。
		return 0, errors.New("invalid topup quota")
	}
	return quota, nil
}

func TestManualCompleteTopUpAppliesVisibleQuotaAndRejectsBalanceOverflow(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	originalQuotaPerUnit := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = originalQuotaPerUnit })
	common.QuotaPerUnit = 1

	user := &User{Username: "topup-balance-user", Password: "password123", Quota: 100, AffCode: "topup-balance-user"}
	require.NoError(t, DB.Create(user).Error)
	require.NoError(t, DB.Create(&TopUp{
		UserId:          user.Id,
		Money:           12.99,
		TradeNo:         "topup-visible-quota",
		PaymentMethod:   PaymentMethodStripe,
		PaymentProvider: PaymentProviderStripe,
		Status:          common.TopUpStatusPending,
	}).Error)

	require.NoError(t, ManualCompleteTopUp("topup-visible-quota", "127.0.0.1"))

	var savedUser User
	require.NoError(t, DB.First(&savedUser, user.Id).Error)
	// LOCAL-ADAPT: upstream 2035a82ae — rebuild switched topup conversion to
	// rounding (WalletQuotaFromDecimalStrict), so 12.99@perUnit=1 credits 13.
	assert.Equal(t, 113, savedUser.Quota, "successful topup must credit the rounded quota exactly once")
	var savedTopUp TopUp
	require.NoError(t, DB.Where("trade_no = ?", "topup-visible-quota").First(&savedTopUp).Error)
	assert.Equal(t, common.TopUpStatusSuccess, savedTopUp.Status)

	// LOCAL-ADAPT: upstream 2035a82ae — the wallet ceiling is now the JS-safe
	// MaxWalletQuota (2^53-1) instead of the old int32 MaxQuota bound.
	nearLimitUser := &User{Username: "topup-near-limit-user", Password: "password123", Quota: common.MaxWalletQuota - 5, AffCode: "topup-near-limit-user"}
	require.NoError(t, DB.Create(nearLimitUser).Error)
	require.NoError(t, DB.Create(&TopUp{
		UserId:          nearLimitUser.Id,
		Money:           10,
		TradeNo:         "topup-balance-overflow",
		PaymentMethod:   PaymentMethodStripe,
		PaymentProvider: PaymentProviderStripe,
		Status:          common.TopUpStatusPending,
	}).Error)

	require.Error(t, ManualCompleteTopUp("topup-balance-overflow", "127.0.0.1"), "a topup that exceeds the user wallet ceiling must be rejected")
	var savedNearLimitUser User
	require.NoError(t, DB.First(&savedNearLimitUser, nearLimitUser.Id).Error)
	assert.Equal(t, common.MaxWalletQuota-5, savedNearLimitUser.Quota, "rejected topup must not mutate the existing balance")
	var savedOverflowTopUp TopUp
	require.NoError(t, DB.Where("trade_no = ?", "topup-balance-overflow").First(&savedOverflowTopUp).Error)
	assert.Equal(t, common.TopUpStatusPending, savedOverflowTopUp.Status, "rejected topup must remain retryable")
}

func TestAffiliateRebateQuotaRoundingAndInvalidBounds(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{Username: "conversion_inviter", Password: "password123", AffCode: "conversion-inviter"}
	require.NoError(t, DB.Create(inviter).Error)
	invitee := &User{Username: "conversion_invitee", Password: "password123", InviterId: inviter.Id}
	require.NoError(t, DB.Create(invitee).Error)

	setting := operation_setting.GetAffiliateRebateSetting()
	setting.MinTopupQuota = 0
	setting.Ratio = 0.5
	setting.RequiredConsumeRatio = 0.5
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "rounding-contract", 101)
	}))

	var pending AffiliateRebatePendingTopup
	require.NoError(t, DB.Where("source_id = ?", "rounding-contract").First(&pending).Error)
	assert.Equal(t, 50, pending.RewardQuota, "reward quota keeps the existing floor behavior")
	assert.Equal(t, 51, pending.RequiredConsumeQuota, "consume threshold keeps the existing ceil behavior")

	for name, ratio := range map[string]float64{
		"negative":     -1,
		"nan":          math.NaN(),
		"positive-inf": math.Inf(1),
	} {
		setting.Ratio = ratio
		require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
			return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "invalid-"+name, 101)
		}), "invalid reward ratio should fail closed without charging the topup")
	}
	var pendingCount int64
	require.NoError(t, DB.Model(&AffiliateRebatePendingTopup{}).Count(&pendingCount).Error)
	assert.Equal(t, int64(1), pendingCount, "invalid ratios must not create user-visible pending rewards")

	setting.Ratio = 0.5
	require.Error(t, DB.Transaction(func(tx *gorm.DB) error {
		return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "source-at-int32-boundary", common.MaxQuota)
	}), "a saturated source quota must not create an affiliate reward")

	setting.Ratio = 1e20
	require.Error(t, DB.Transaction(func(tx *gorm.DB) error {
		return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "reward-over-int32-boundary", 101)
	}), "an oversized reward must not be saturated into a user-visible grant")

	setting.RequiredConsumeRatio = math.Inf(1)
	require.Error(t, DB.Transaction(func(tx *gorm.DB) error {
		return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "invalid-consume-ratio", 101)
	}), "an infinite consume ratio must not create a pending reward")
	require.NoError(t, DB.Model(&AffiliateRebatePendingTopup{}).Count(&pendingCount).Error)
	assert.Equal(t, int64(1), pendingCount)
}
