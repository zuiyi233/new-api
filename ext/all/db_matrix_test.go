package all_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	_ "github.com/QuantumNous/new-api/ext/all"
	"github.com/QuantumNous/new-api/ext/checkin"
	"github.com/QuantumNous/new-api/ext/codecenter"
	"github.com/QuantumNous/new-api/ext/concurrency"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabaseMatrix(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("EXT_DB_MATRIX_DSN"))
	if dsn == "" {
		t.Skip("EXT_DB_MATRIX_DSN is not set")
	}
	phase := strings.TrimSpace(os.Getenv("EXT_DB_MATRIX_PHASE"))
	if phase == "" {
		phase = "fresh"
	}
	t.Setenv("SQL_DSN", dsn)
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = phase != "nonmaster"
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.LogConsumeEnabled = true
	require.NoError(t, model.InitDB())
	t.Cleanup(func() {
		if model.DB == nil {
			return
		}
		if model.LOG_DB == nil {
			model.LOG_DB = model.DB
		}
		_ = model.CloseDB()
	})

	ctx := context.Background()
	if phase == "nonmaster" {
		require.NoError(t, ext.Migrate(ctx))
		for _, table := range []string{"ext_channel_policy", "ext_billing_compensation_tasks", "ext_redemption_ext", "ext_checkin_ext", "ext_checkin_daily_budgets", "users", "channels"} {
			assert.False(t, model.DB.Migrator().HasTable(table), "non-master must not create table %s", table)
		}
		return
	}

	require.NoError(t, model.InitLogDB())
	ext.RegisterConfig()
	ext.RegisterEarlyHooks()
	require.NoError(t, ext.Migrate(ctx))
	require.NoError(t, ext.Migrate(ctx))

	for _, m := range ext.RegisteredModules() {
		for _, md := range m.Models() {
			assert.True(t, model.DB.Migrator().HasTable(md), "module %s model table missing", m.Name())
		}
	}
	for _, table := range []string{
		"ext_channel_policy", "ext_checkin_ext", "ext_checkin_daily_budgets", "ext_redemption_ext", "ext_subscription_plan_ext",
		"ext_subscription_gift_ledger", "ext_codecenter_cursors", "ext_invite_cursors",
		"ext_user_concurrency", "ext_billing_compensation_tasks", "checkin_states",
		"checkin_milestone_rewards", "checkin_makeup_card_ledgers", "egress_nodes",
		"oauth_clients", "oauth_authorization_codes", "oauth_tokens", "oauth_signing_keys",
	} {
		assert.True(t, model.DB.Migrator().HasTable(table), "expected table %s", table)
	}

	switch phase {
	case "fresh":
		assertFreshMatrixBehavior(t)
	case "upgrade":
		assertUpgradeMatrixBackfill(t)
	default:
		t.Fatalf("unknown EXT_DB_MATRIX_PHASE %q", phase)
	}
}

func assertFreshMatrixBehavior(t *testing.T) {
	t.Helper()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	// H9: non-quota redemption must not alter wallet balance and must not
	// require a positive base quota.
	quotaUser := &model.User{Username: "matrix-quota-" + suffix, Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "MQ" + suffix}
	require.NoError(t, model.DB.Create(quotaUser).Error)
	now := common.GetTimestamp()
	stackKey := "MSTK" + suffix
	stackRed := &model.Redemption{Name: "matrix-stack", Key: stackKey, Status: common.RedemptionCodeStatusEnabled, Quota: 10, CreatedTime: now}
	require.NoError(t, model.DB.Create(stackRed).Error)
	require.NoError(t, model.DB.Create(&codecenter.ExtRedemption{RedemptionId: stackRed.Id, BenefitType: "concurrency_stack", ConcurrencyMode: "stack", ConcurrencyValue: 2, BenefitExpiresAt: now + 3600}).Error)
	quota, err := model.Redeem(stackKey, quotaUser.Id)
	require.NoError(t, err)
	assert.Zero(t, quota)
	var quotaUserRow model.User
	require.NoError(t, model.DB.First(&quotaUserRow, quotaUser.Id).Error)
	assert.Zero(t, quotaUserRow.Quota)
	var grant concurrency.UserConcurrencyGrant
	require.NoError(t, model.DB.Where("source_type = ? AND source_id = ?", concurrency.SourceRedemption, stackRed.Id).First(&grant).Error)
	assert.Equal(t, 2, grant.Value)
	assert.Equal(t, concurrency.ModeStack, grant.Mode)

	makeupKey := "MMK" + suffix
	makeupRed := &model.Redemption{Name: "matrix-makeup", Key: makeupKey, Status: common.RedemptionCodeStatusEnabled, Quota: 3, CreatedTime: now}
	require.NoError(t, model.DB.Create(makeupRed).Error)
	require.NoError(t, model.DB.Create(&codecenter.ExtRedemption{RedemptionId: makeupRed.Id, BenefitType: "makeup_card"}).Error)
	quota, err = model.Redeem(makeupKey, quotaUser.Id)
	require.NoError(t, err)
	assert.Zero(t, quota)
	balance, err := checkin.GetUserMakeupCardBalance(quotaUser.Id)
	require.NoError(t, err)
	assert.Equal(t, 3, balance)

	mixedKey := "MIX" + suffix
	mixedRed := &model.Redemption{Name: "matrix-mixed", Key: mixedKey, Status: common.RedemptionCodeStatusEnabled, Quota: 15, CreatedTime: now}
	require.NoError(t, model.DB.Create(mixedRed).Error)
	require.NoError(t, model.DB.Create(&codecenter.ExtRedemption{RedemptionId: mixedRed.Id, BenefitType: "mixed", ConcurrencyMode: "stack", ConcurrencyValue: 1, BenefitExpiresAt: now + 3600}).Error)
	quota, err = model.Redeem(mixedKey, quotaUser.Id)
	require.NoError(t, err)
	assert.Equal(t, 15, quota)
	require.NoError(t, model.DB.First(&quotaUserRow, quotaUser.Id).Error)
	assert.Equal(t, 15, quotaUserRow.Quota)

	// H8: chain downgrade runs only when no active upgraded subscription
	// remains, using the subscriptions due in this expiration round. A
	// sequential second round that expires only B keeps g1 (matching the old
	// line, which also reads only current active due rows); expiring A and B in
	// the same round resolves to the chain root g0.
	chainUser := &model.User{Username: "matrix-chain-" + suffix, Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "g2", AffCode: "MC" + suffix}
	require.NoError(t, model.DB.Create(chainUser).Error)
	subA := &model.UserSubscription{UserId: chainUser.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g0", UpgradeGroup: "g1"}
	subB := &model.UserSubscription{UserId: chainUser.Id, Status: "active", EndTime: now + 3600, PrevUserGroup: "g1", UpgradeGroup: "g2"}
	require.NoError(t, model.DB.Create(subA).Error)
	require.NoError(t, model.DB.Create(subB).Error)
	_, err = model.ExpireDueSubscriptions(200)
	require.NoError(t, err)
	var chainRow model.User
	require.NoError(t, model.DB.First(&chainRow, chainUser.Id).Error)
	assert.Equal(t, "g2", chainRow.Group)
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("id = ?", subB.Id).Update("end_time", now-5).Error)
	_, err = model.ExpireDueSubscriptions(200)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&chainRow, chainUser.Id).Error)
	assert.Equal(t, "g1", chainRow.Group)

	chainRootUser := &model.User{Username: "matrix-chain-root-" + suffix, Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "g2", AffCode: "MR" + suffix}
	require.NoError(t, model.DB.Create(chainRootUser).Error)
	require.NoError(t, model.DB.Create(&model.UserSubscription{UserId: chainRootUser.Id, Status: "active", EndTime: now - 20, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
	require.NoError(t, model.DB.Create(&model.UserSubscription{UserId: chainRootUser.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g1", UpgradeGroup: "g2"}).Error)
	_, err = model.ExpireDueSubscriptions(200)
	require.NoError(t, err)
	var chainRootRow model.User
	require.NoError(t, model.DB.First(&chainRootRow, chainRootUser.Id).Error)
	assert.Equal(t, "g0", chainRootRow.Group)

	// H10: local checkin hook creates upstream checkins row, ext row and state.
	checkinUser := &model.User{Username: "matrix-checkin-" + suffix, Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "MK" + suffix, Quota: 0}
	require.NoError(t, model.DB.Create(checkinUser).Error)
	require.NoError(t, model.DB.Where(&model.Option{Key: "checkin_setting.enabled"}).Delete(&model.Option{}).Error)
	require.NoError(t, model.DB.Create(&model.Option{Key: "checkin_setting.enabled", Value: "true"}).Error)
	require.NoError(t, checkin.RefreshCheckinSettingForTest())
	require.NoError(t, model.LOG_DB.Create(&model.Log{
		UserId: checkinUser.Id, CreatedAt: common.GetTimestamp(), Type: model.LogTypeConsume,
		Quota: int(6 * common.QuotaPerUnit), ModelName: "gpt-4", Username: checkinUser.Username, Group: "default",
	}).Error)
	checked, err := model.UserCheckin(checkinUser.Id)
	require.NoError(t, err)
	require.NotNil(t, checked)
	assert.Greater(t, checked.QuotaAwarded, 0)
	var extRow checkin.CheckinExt
	require.NoError(t, model.DB.Where("checkin_id = ?", checked.Id).First(&extRow).Error)
	var stateRow checkin.CheckinState
	require.NoError(t, model.DB.Where("user_id = ?", checkinUser.Id).First(&stateRow).Error)
	assert.Equal(t, 1, stateRow.CurrentStreakDays)

	// Keyword and batch filters must stay valid SQL on SQLite, MySQL and PostgreSQL.
	likeKeyword := "50%_!"
	_, _, err = codecenter.SearchRegistrationCodes(likeKeyword, 0, 10, codecenter.RegistrationCodeQuery{Keyword: likeKeyword, BatchNo: likeKeyword})
	require.NoError(t, err)
	_, _, err = codecenter.GetAllSubscriptionCodes(0, 10, codecenter.SubscriptionCodeQuery{Keyword: likeKeyword, BatchNo: likeKeyword})
	require.NoError(t, err)
	_, _, err = codecenter.GetRedemptionViews(0, 10, codecenter.RedemptionQuery{Keyword: likeKeyword})
	require.NoError(t, err)
	_, _, err = codecenter.GetCodeOperationLogs(0, 10, codecenter.CodeOperationLogQuery{Keyword: likeKeyword, BatchNo: likeKeyword})
	require.NoError(t, err)
	_, _, err = codecenter.GetAllOrderClaims(0, 10, codecenter.OrderClaimQuery{Keyword: likeKeyword})
	require.NoError(t, err)
	_, _, err = codecenter.GetAllCodePublications(0, 10, codecenter.CodePublicationQuery{Keyword: likeKeyword})
	require.NoError(t, err)
	_, _, err = codecenter.GetAllCodeDeliveries(0, 10, codecenter.CodeDeliveryQuery{Keyword: likeKeyword})
	require.NoError(t, err)

	batchNo := "MBATCH-" + suffix
	campaignName := "MCAMPAIGN_" + suffix
	batchOne := &model.Redemption{Name: "matrix-batch-one", Key: "MB1" + suffix, Status: common.RedemptionCodeStatusEnabled, Quota: 5, CreatedTime: now}
	require.NoError(t, model.DB.Create(batchOne).Error)
	require.NoError(t, model.DB.Create(&codecenter.ExtRedemption{
		RedemptionId: batchOne.Id, BenefitType: "quota", BatchNo: batchNo, CampaignName: campaignName,
		Channel: "matrix-channel", SourcePlatform: "matrix-source", ExternalOrderNo: "MORD-1-" + suffix, Notes: "matrix-note",
	}).Error)
	batchTwo := &model.Redemption{Name: "matrix-batch-two", Key: "MB2" + suffix, Status: common.RedemptionCodeStatusDisabled, Quota: 5, CreatedTime: now + 1}
	require.NoError(t, model.DB.Create(batchTwo).Error)
	require.NoError(t, model.DB.Create(&codecenter.ExtRedemption{
		RedemptionId: batchTwo.Id, BenefitType: "quota", BatchNo: batchNo, CampaignName: campaignName,
		Channel: "matrix-channel", SourcePlatform: "matrix-source", ExternalOrderNo: "MORD-2-" + suffix, Notes: "matrix-note-two",
	}).Error)
	views, total, err := codecenter.GetRedemptionViews(0, 10, codecenter.RedemptionQuery{
		Keyword: "matrix-note", BatchNo: batchNo, CampaignName: campaignName,
		Channel: "matrix-channel", SourcePlatform: "matrix-source", ExternalOrderNo: "MORD-1-" + suffix,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, views, 1)
	assert.Equal(t, batchNo, views[0].BatchNo)
	assert.Equal(t, campaignName, views[0].CampaignName)
	assert.Equal(t, "matrix-channel", views[0].Channel)
	summaries, err := codecenter.GetRedemptionBatchSummaries(codecenter.RedemptionQuery{BatchNo: batchNo}, 100)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, batchNo, summaries[0].BatchNo)
	assert.Equal(t, int64(2), summaries[0].TotalCount)
	assert.Equal(t, int64(1), summaries[0].EnabledCount)
	assert.Equal(t, int64(1), summaries[0].DisabledCount)
	assert.Equal(t, int64(1), summaries[0].AvailableCount)

	usedRed := &model.Redemption{Name: "matrix-used", Key: "MU" + suffix, Status: common.RedemptionCodeStatusUsed, Quota: 9, CreatedTime: now}
	require.NoError(t, model.DB.Create(usedRed).Error)
	require.NoError(t, model.DB.Create(&codecenter.ExtRedemption{
		RedemptionId: usedRed.Id, BenefitType: "mixed", ConcurrencyMode: "stack", ConcurrencyValue: 2, BatchNo: "MOLD-" + suffix,
	}).Error)
	updatedUsed, err := codecenter.UpdateRedemptionWithExt(usedRed.Id, &codecenter.RedemptionAdminPayload{
		Id: usedRed.Id, Name: "matrix-used-updated", Quota: 999, Status: common.RedemptionCodeStatusUsed,
		BatchNo: "MUSED-" + suffix, CampaignName: campaignName, Channel: "matrix-channel",
		SourcePlatform: "matrix-source", ExternalOrderNo: "MORD-USED-" + suffix, Notes: "used-matrix-note",
	}, false)
	require.NoError(t, err)
	assert.Equal(t, "matrix-used-updated", updatedUsed.Name)
	assert.Equal(t, 9, updatedUsed.Quota)
	assert.Equal(t, "mixed", updatedUsed.BenefitType)
	assert.Equal(t, 2, updatedUsed.ConcurrencyValue)
	assert.Equal(t, "MUSED-"+suffix, updatedUsed.BatchNo)
	assert.Equal(t, "used-matrix-note", updatedUsed.Notes)
}

func assertUpgradeMatrixBackfill(t *testing.T) {
	t.Helper()
	var legacyRedemption struct {
		BenefitType      string
		ConcurrencyValue int
	}
	require.NoError(t, model.DB.Raw("SELECT benefit_type, concurrency_value FROM redemptions WHERE id = ?", 9101).Scan(&legacyRedemption).Error)
	assert.Equal(t, "concurrency_stack", legacyRedemption.BenefitType)
	assert.Equal(t, 2, legacyRedemption.ConcurrencyValue)
	var extRed codecenter.ExtRedemption
	require.NoError(t, model.DB.Where("redemption_id = ?", 9101).First(&extRed).Error)
	assert.Equal(t, "concurrency_stack", extRed.BenefitType)
	assert.Equal(t, 2, extRed.ConcurrencyValue)
	assert.Equal(t, int64(12345), extRed.BenefitExpiresAt)
	assert.Equal(t, "MATRIX-BATCH-9101", extRed.BatchNo)
	assert.Equal(t, "Matrix Campaign", extRed.CampaignName)
	assert.Equal(t, "matrix-channel", extRed.Channel)
	assert.Equal(t, "matrix-source", extRed.SourcePlatform)
	assert.Equal(t, "MATRIX-ORDER-9101", extRed.ExternalOrderNo)
	assert.Equal(t, "matrix legacy note", extRed.Notes)
	var extRedCount int64
	require.NoError(t, model.DB.Model(&codecenter.ExtRedemption{}).Where("redemption_id = ?", 9101).Count(&extRedCount).Error)
	assert.Equal(t, int64(1), extRedCount)

	var legacyPlan struct {
		GiftQuotaAmount float64
	}
	require.NoError(t, model.DB.Raw("SELECT gift_quota_amount FROM subscription_plans WHERE id = ?", 9101).Scan(&legacyPlan).Error)
	assert.InDelta(t, 25.0, legacyPlan.GiftQuotaAmount, 0.000001)
	var extPlan codecenter.ExtSubscriptionPlan
	require.NoError(t, model.DB.Where("plan_id = ?", 9101).First(&extPlan).Error)
	assert.InDelta(t, 25.0, extPlan.GiftQuotaAmount, 0.000001)

	var rawSetting string
	require.NoError(t, model.DB.Raw("SELECT setting FROM channels WHERE id = ?", 9101).Scan(&rawSetting).Error)
	assert.Contains(t, rawSetting, "peak_skip_models")
	var policy struct {
		ScheduleEnabled  bool
		ScheduleTimezone string
		ScheduleWindows  string
		PeakSkipModels   string
		CooldownSeconds  *int
		EgressIDs        string
		MaxConcurrency   int
	}
	require.NoError(t, model.DB.Raw("SELECT schedule_enabled, schedule_timezone, schedule_windows, peak_skip_models, cooldown_seconds, egress_ids, max_concurrency FROM ext_channel_policy WHERE channel_id = ?", 9101).Scan(&policy).Error)
	assert.True(t, policy.ScheduleEnabled)
	assert.Equal(t, "Asia/Shanghai", policy.ScheduleTimezone)
	assert.Contains(t, policy.ScheduleWindows, "09:00")
	assert.Contains(t, policy.PeakSkipModels, "gpt-4")
	require.NotNil(t, policy.CooldownSeconds)
	assert.Equal(t, 45, *policy.CooldownSeconds)
	assert.Contains(t, policy.EgressIDs, "eg-a")
	assert.Equal(t, 5, policy.MaxConcurrency)
	var policyCount int64
	require.NoError(t, model.DB.Table("ext_channel_policy").Where("channel_id = ?", 9101).Count(&policyCount).Error)
	assert.Equal(t, int64(1), policyCount)

	var legacyCheckin struct {
		QuotaAwarded       int
		CheckinTier        string
		TodayConsumedQuota int
		IsMakeup           bool
	}
	require.NoError(t, model.DB.Raw("SELECT quota_awarded, checkin_tier, today_consumed_quota, is_makeup FROM checkins WHERE id = ?", 9101).Scan(&legacyCheckin).Error)
	assert.Equal(t, 77, legacyCheckin.QuotaAwarded)
	assert.Equal(t, "advanced", legacyCheckin.CheckinTier)
	assert.Equal(t, 1234, legacyCheckin.TodayConsumedQuota)
	assert.True(t, legacyCheckin.IsMakeup)
	var extCheckin checkin.CheckinExt
	require.NoError(t, model.DB.Where("checkin_id = ?", 9101).First(&extCheckin).Error)
	assert.Equal(t, "advanced", extCheckin.CheckinTier)
	assert.Equal(t, 1234, extCheckin.TodayConsumedQuota)
	assert.True(t, extCheckin.IsMakeup)
	var extCheckinCount int64
	require.NoError(t, model.DB.Model(&checkin.CheckinExt{}).Where("checkin_id = ?", 9101).Count(&extCheckinCount).Error)
	assert.Equal(t, int64(1), extCheckinCount)

	var legacyUser struct {
		Quota               int
		ConcurrencyOverride *int
	}
	require.NoError(t, model.DB.Raw("SELECT quota, concurrency_override FROM users WHERE id = ?", 9101).Scan(&legacyUser).Error)
	assert.Equal(t, 4321, legacyUser.Quota)
	require.NotNil(t, legacyUser.ConcurrencyOverride)
	assert.Equal(t, 7, *legacyUser.ConcurrencyOverride)
	var override concurrency.UserConcurrencyOverride
	require.NoError(t, model.DB.Where("user_id = ?", 9101).First(&override).Error)
	require.NotNil(t, override.ConcurrencyOverride)
	assert.Equal(t, 7, *override.ConcurrencyOverride)

	var oauthName string
	require.NoError(t, model.DB.Raw("SELECT name FROM oauth_clients WHERE client_id = ?", "matrix-legacy-client").Scan(&oauthName).Error)
	assert.Equal(t, "Matrix Legacy Client", oauthName)
	var egressWeight int
	require.NoError(t, model.DB.Raw("SELECT weight FROM egress_nodes WHERE id = ?", "matrix-legacy-egress").Scan(&egressWeight).Error)
	assert.Equal(t, 77, egressWeight)
	var regCodeName string
	require.NoError(t, model.DB.Raw("SELECT name FROM registration_codes WHERE id = ?", 9101).Scan(&regCodeName).Error)
	assert.Equal(t, "matrix-legacy-reg", regCodeName)
	var entitlementCount int64
	require.NoError(t, model.DB.Table("user_product_entitlements").Where("id = ?", 9101).Count(&entitlementCount).Error)
	assert.Equal(t, int64(1), entitlementCount)
	var grantCount int64
	require.NoError(t, model.DB.Model(&concurrency.UserConcurrencyGrant{}).Where("id = ?", 9101).Count(&grantCount).Error)
	assert.Equal(t, int64(1), grantCount)
}
