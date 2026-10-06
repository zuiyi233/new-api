package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAffiliateUserTestDB(t *testing.T) func() {
	t.Helper()

	originalDB := DB
	originalLogDB := LOG_DB
	originalQuotaForNewUser := common.QuotaForNewUser
	originalQuotaForInviter := common.QuotaForInviter
	originalQuotaForInvitee := common.QuotaForInvitee
	originalQuotaForInviterMaxCount := common.QuotaForInviterMaxCount
	rebateSetting := operation_setting.GetAffiliateRebateSetting()
	originalRebateSetting := *rebateSetting
	paymentSetting := operation_setting.GetPaymentSetting()
	originalComplianceConfirmed := paymentSetting.ComplianceConfirmed
	originalComplianceTermsVersion := paymentSetting.ComplianceTermsVersion

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	DB = db
	LOG_DB = db
	if err := db.AutoMigrate(&User{}, &Log{}, &Redemption{}, &TopUp{}, &AffiliateRebatePendingTopup{}, &AffiliateRebateLedger{}, &AffiliateRebateConsumeReceipt{}); err != nil {
		t.Fatalf("failed to migrate test tables: %v", err)
	}

	common.QuotaForNewUser = 100
	common.QuotaForInviter = 30
	common.QuotaForInvitee = 20
	common.QuotaForInviterMaxCount = 0
	*rebateSetting = operation_setting.AffiliateRebateSetting{
		Enabled:                       true,
		Ratio:                         0.05,
		MinTopupQuota:                 int(10 * common.QuotaPerUnit),
		RequiredConsumeRatio:          0.5,
		MaxRewardCountPerInvitee:      5,
		MaxRewardedInviteesPerInviter: 0,
	}
	paymentSetting.ComplianceConfirmed = true
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion

	return func() {
		DB = originalDB
		LOG_DB = originalLogDB
		common.QuotaForNewUser = originalQuotaForNewUser
		common.QuotaForInviter = originalQuotaForInviter
		common.QuotaForInvitee = originalQuotaForInvitee
		common.QuotaForInviterMaxCount = originalQuotaForInviterMaxCount
		*rebateSetting = originalRebateSetting
		paymentSetting.ComplianceConfirmed = originalComplianceConfirmed
		paymentSetting.ComplianceTermsVersion = originalComplianceTermsVersion
	}
}

func TestUserInsertRewardsInviterAtRegistration(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{
		Username:    "registration_inviter",
		Password:    "password123",
		DisplayName: "registration_inviter",
		AffCode:     "REG1",
	}
	require.NoError(t, DB.Create(inviter).Error, "failed to create inviter")

	inviterId, err := GetUserIdByAffCode("REG1")
	require.NoError(t, err, "failed to resolve affiliate code")

	invitee := &User{
		Username:    "registration_invitee",
		Password:    "password123",
		DisplayName: "registration_invitee",
		InviterId:   inviterId,
	}
	require.NoError(t, invitee.Insert(inviterId), "failed to insert invitee")

	var savedInvitee User
	require.NoError(t, DB.First(&savedInvitee, invitee.Id).Error, "failed to load invitee")
	assert.Equal(t, common.QuotaForNewUser+common.QuotaForInvitee, savedInvitee.Quota, "invitee quota after invited registration")
	assert.Equal(t, inviterId, savedInvitee.InviterId, "invitee inviter_id")

	var savedInviter User
	require.NoError(t, DB.First(&savedInviter, inviter.Id).Error, "failed to load inviter")
	assert.Equal(t, 1, savedInviter.AffCount, "inviter aff_count after invited registration")
	assert.Equal(t, common.QuotaForInviter, savedInviter.AffQuota, "inviter aff_quota after immediate registration reward")
	assert.Equal(t, common.QuotaForInviter, savedInviter.AffHistoryQuota, "inviter aff_history_quota after immediate registration reward")
}

func TestUserInsertAppliesNewUserAndAffiliateRewards(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{
		Username:    "inviter",
		Password:    "password123",
		DisplayName: "inviter",
		AffCode:     "ABCD",
	}
	if err := DB.Create(inviter).Error; err != nil {
		t.Fatalf("failed to create inviter: %v", err)
	}

	inviterId, err := GetUserIdByAffCode("ABCD")
	if err != nil {
		t.Fatalf("failed to resolve affiliate code: %v", err)
	}

	invitee := &User{
		Username:    "invitee",
		Password:    "password123",
		DisplayName: "invitee",
		InviterId:   inviterId,
	}
	if err := invitee.Insert(inviterId); err != nil {
		t.Fatalf("failed to insert invitee: %v", err)
	}

	var savedInvitee User
	if err := DB.First(&savedInvitee, invitee.Id).Error; err != nil {
		t.Fatalf("failed to load invitee: %v", err)
	}
	if savedInvitee.Quota != common.QuotaForNewUser+common.QuotaForInvitee {
		t.Fatalf("expected invitee quota %d, got %d", common.QuotaForNewUser+common.QuotaForInvitee, savedInvitee.Quota)
	}
	if savedInvitee.InviterId != inviterId {
		t.Fatalf("expected invitee inviter_id %d, got %d", inviterId, savedInvitee.InviterId)
	}

	var savedInviter User
	if err := DB.First(&savedInviter, inviter.Id).Error; err != nil {
		t.Fatalf("failed to load inviter: %v", err)
	}
	if savedInviter.AffCount != 1 {
		t.Fatalf("expected inviter aff_count 1 after invited registration, got %d", savedInviter.AffCount)
	}
	if savedInviter.AffQuota != common.QuotaForInviter {
		t.Fatalf("expected inviter aff_quota %d after immediate registration reward, got %d", common.QuotaForInviter, savedInviter.AffQuota)
	}
	if savedInviter.AffHistoryQuota != common.QuotaForInviter {
		t.Fatalf("expected inviter aff_history_quota %d after immediate registration reward, got %d", common.QuotaForInviter, savedInviter.AffHistoryQuota)
	}
}

func TestSettleAffiliateRebateOnConsumeDisabledSkipsDB(t *testing.T) {
	originalDB := DB
	rebateSetting := operation_setting.GetAffiliateRebateSetting()
	originalRebateSetting := *rebateSetting
	t.Cleanup(func() {
		DB = originalDB
		*rebateSetting = originalRebateSetting
	})

	*rebateSetting = operation_setting.AffiliateRebateSetting{Enabled: false}
	DB = nil

	if err := SettleAffiliateRebateOnConsume(1001, int(common.QuotaPerUnit)); err != nil {
		t.Fatalf("disabled affiliate rebate should skip DB, got %v", err)
	}
}

func TestAffiliateRebateRegistersQualifiedRedemptionAndSettlesAfterConsumption(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{Username: "rebate_inviter", Password: "password123", DisplayName: "rebate_inviter", AffCode: "REB1"}
	if err := DB.Create(inviter).Error; err != nil {
		t.Fatalf("failed to create inviter: %v", err)
	}
	invitee := &User{Username: "rebate_invitee", Password: "password123", DisplayName: "rebate_invitee", InviterId: inviter.Id}
	if err := invitee.Insert(inviter.Id); err != nil {
		t.Fatalf("failed to insert invitee: %v", err)
	}

	quota := int(20 * common.QuotaPerUnit)
	redemption := &Redemption{Key: "REBATE-CODE", Status: common.RedemptionCodeStatusEnabled, Quota: quota}
	if err := redemption.Insert(); err != nil {
		t.Fatalf("failed to create redemption: %v", err)
	}
	if _, _, err := RedeemWithDetail("REBATE-CODE", invitee.Id); err != nil {
		t.Fatalf("failed to redeem: %v", err)
	}

	var savedInviter User
	if err := DB.First(&savedInviter, inviter.Id).Error; err != nil {
		t.Fatalf("failed to load inviter: %v", err)
	}
	if savedInviter.AffQuota != common.QuotaForInviter {
		t.Fatalf("expected aff quota %d kept from immediate registration reward, got %d", common.QuotaForInviter, savedInviter.AffQuota)
	}
	var pending AffiliateRebatePendingTopup
	if err := DB.First(&pending, "invitee_id = ?", invitee.Id).Error; err != nil {
		t.Fatalf("failed to load pending rebate: %v", err)
	}
	if pending.RequiredConsumeQuota != quota/2 {
		t.Fatalf("expected required consume quota %d, got %d", quota/2, pending.RequiredConsumeQuota)
	}

	if err := SettleAffiliateRebateOnConsume(invitee.Id, quota/2-1); err != nil {
		t.Fatalf("failed to settle partial consume: %v", err)
	}
	if err := DB.First(&savedInviter, inviter.Id).Error; err != nil {
		t.Fatalf("failed to reload inviter: %v", err)
	}
	if savedInviter.AffQuota != common.QuotaForInviter {
		t.Fatalf("expected aff quota %d kept before threshold, got %d", common.QuotaForInviter, savedInviter.AffQuota)
	}

	if err := SettleAffiliateRebateOnConsume(invitee.Id, 1); err != nil {
		t.Fatalf("failed to settle threshold consume: %v", err)
	}
	if err := DB.First(&savedInviter, inviter.Id).Error; err != nil {
		t.Fatalf("failed to reload inviter after threshold: %v", err)
	}
	expectedReward := int(float64(quota) * 0.05)
	if savedInviter.AffQuota != common.QuotaForInviter+expectedReward {
		t.Fatalf("expected aff quota %d after threshold (registration %d + rebate %d), got %d", common.QuotaForInviter+expectedReward, common.QuotaForInviter, expectedReward, savedInviter.AffQuota)
	}
	if savedInviter.AffHistoryQuota != common.QuotaForInviter+expectedReward {
		t.Fatalf("expected aff history quota %d, got %d", common.QuotaForInviter+expectedReward, savedInviter.AffHistoryQuota)
	}
}

func TestAffiliateRebateSkipsBelowMinimumAndIsIdempotent(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{Username: "idem_inviter", Password: "password123", DisplayName: "idem_inviter", AffCode: "IDEM"}
	invitee := &User{Username: "idem_invitee", Password: "password123", DisplayName: "idem_invitee", AffCode: "IDEE", InviterId: 1}
	if err := DB.Create(inviter).Error; err != nil {
		t.Fatalf("failed to create inviter: %v", err)
	}
	invitee.InviterId = inviter.Id
	if err := DB.Create(invitee).Error; err != nil {
		t.Fatalf("failed to create invitee: %v", err)
	}

	belowMin := int(9 * common.QuotaPerUnit)
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "too-small", belowMin)
	}); err != nil {
		t.Fatalf("below min rebate failed: %v", err)
	}

	qualified := int(10 * common.QuotaPerUnit)
	for i := 0; i < 2; i++ {
		if err := DB.Transaction(func(tx *gorm.DB) error {
			return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "same-order", qualified)
		}); err != nil {
			t.Fatalf("idempotent rebate failed: %v", err)
		}
	}
	if err := SettleAffiliateRebateOnConsume(invitee.Id, qualified/2); err != nil {
		t.Fatalf("failed to consume qualified topup: %v", err)
	}

	var savedInviter User
	if err := DB.First(&savedInviter, inviter.Id).Error; err != nil {
		t.Fatalf("failed to load inviter: %v", err)
	}
	expectedReward := int(float64(qualified) * 0.05)
	if savedInviter.AffQuota != expectedReward {
		t.Fatalf("expected one reward %d, got %d", expectedReward, savedInviter.AffQuota)
	}
}

func TestAffiliateRebateStopsAfterInviteeRewardCountLimit(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{Username: "limit_inviter", Password: "password123", DisplayName: "limit_inviter", AffCode: "LIMI"}
	if err := DB.Create(inviter).Error; err != nil {
		t.Fatalf("failed to create inviter: %v", err)
	}
	invitee := &User{Username: "limit_invitee", Password: "password123", DisplayName: "limit_invitee", AffCode: "LIME", InviterId: inviter.Id}
	if err := DB.Create(invitee).Error; err != nil {
		t.Fatalf("failed to create invitee: %v", err)
	}

	quota := int(10 * common.QuotaPerUnit)
	for i := 0; i < 6; i++ {
		sourceId := fmt.Sprintf("order-%d", i)
		if err := DB.Transaction(func(tx *gorm.DB) error {
			return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, sourceId, quota)
		}); err != nil {
			t.Fatalf("rebate %d failed: %v", i, err)
		}
	}
	if err := SettleAffiliateRebateOnConsume(invitee.Id, quota*6); err != nil {
		t.Fatalf("failed to consume pending topups: %v", err)
	}

	var savedInviter User
	if err := DB.First(&savedInviter, inviter.Id).Error; err != nil {
		t.Fatalf("failed to load inviter: %v", err)
	}
	expectedReward := int(float64(quota)*0.05) * 5
	if savedInviter.AffQuota != expectedReward {
		t.Fatalf("expected capped reward %d, got %d", expectedReward, savedInviter.AffQuota)
	}
}

func TestAffiliateRebateConsumptionSpansMultipleTopupsFIFO(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := &User{Username: "fifo_inviter", Password: "password123", DisplayName: "fifo_inviter", AffCode: "FIFO"}
	if err := DB.Create(inviter).Error; err != nil {
		t.Fatalf("failed to create inviter: %v", err)
	}
	invitee := &User{Username: "fifo_invitee", Password: "password123", DisplayName: "fifo_invitee", AffCode: "FIFE", InviterId: inviter.Id}
	if err := DB.Create(invitee).Error; err != nil {
		t.Fatalf("failed to create invitee: %v", err)
	}

	quota := int(10 * common.QuotaPerUnit)
	for i := 0; i < 2; i++ {
		sourceId := fmt.Sprintf("fifo-order-%d", i)
		if err := DB.Transaction(func(tx *gorm.DB) error {
			return RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, sourceId, quota)
		}); err != nil {
			t.Fatalf("failed to register topup %d: %v", i, err)
		}
	}
	if err := SettleAffiliateRebateOnConsume(invitee.Id, quota+quota/2); err != nil {
		t.Fatalf("failed to consume across topups: %v", err)
	}

	var savedInviter User
	if err := DB.First(&savedInviter, inviter.Id).Error; err != nil {
		t.Fatalf("failed to load inviter: %v", err)
	}
	expectedReward := int(float64(quota)*0.05) * 2
	if savedInviter.AffQuota != expectedReward {
		t.Fatalf("expected two FIFO rewards %d, got %d", expectedReward, savedInviter.AffQuota)
	}
}
