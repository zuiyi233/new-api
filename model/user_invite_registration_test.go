package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Invite registration immediate-reward contract tests.
//
// Contract: an invited registration atomically bumps aff_count and (when the
// reward is enabled, payment compliance is confirmed, and the
// QuotaForInviterMaxCount cap allows it) aff_quota/aff_history inside the same
// transaction that creates the invitee. Failures abort the whole registration.

func loadUser(t *testing.T, id int) User {
	t.Helper()
	var u User
	require.NoError(t, DB.First(&u, id).Error, "failed to load user %d", id)
	return u
}

func createInviter(t *testing.T, username, affCode string) *User {
	t.Helper()
	inviter := &User{Username: username, Password: "password123", DisplayName: username, AffCode: affCode}
	require.NoError(t, DB.Create(inviter).Error, "failed to create inviter")
	return inviter
}

func TestInsertWithTxRewardsInviterExactlyOnce(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "tx_inviter", "TXIV")
	invitee := &User{Username: "tx_invitee", Password: "password123", DisplayName: "tx_invitee"}

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return invitee.InsertWithTx(tx, inviter.Id)
	}), "OAuth-style InsertWithTx failed")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, 1, inviterAfter.AffCount)
	assert.Equal(t, common.QuotaForInviter, inviterAfter.AffQuota)
	assert.Equal(t, common.QuotaForInviter, inviterAfter.AffHistoryQuota)

	// Finalizer must not repeat the reward; calling it again changes nothing.
	invitee.FinalizeOAuthUserCreation(inviter.Id)
	inviterAfterFinalize := loadUser(t, inviter.Id)
	assert.Equal(t, inviterAfter.AffCount, inviterAfterFinalize.AffCount, "finalizer must not bump aff_count again")
	assert.Equal(t, inviterAfter.AffQuota, inviterAfterFinalize.AffQuota, "finalizer must not repeat the reward")
	assert.Equal(t, inviterAfter.AffHistoryQuota, inviterAfterFinalize.AffHistoryQuota)
}

func TestInsertWithTxRollsBackUserAndRewardOnTxFailure(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "rollback_inviter", "ROLB")
	invitee := &User{Username: "rollback_invitee", Password: "password123", DisplayName: "rollback_invitee"}

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := invitee.InsertWithTx(tx, inviter.Id); err != nil {
			return err
		}
		return assert.AnError // force rollback after user creation and reward
	})
	require.Error(t, err, "transaction must fail")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "rollback_invitee").Count(&count).Error)
	assert.Zero(t, count, "invitee must not persist after rollback")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Zero(t, inviterAfter.AffCount, "inviter aff_count must roll back")
	assert.Zero(t, inviterAfter.AffQuota, "inviter aff_quota must roll back")
	assert.Zero(t, inviterAfter.AffHistoryQuota, "inviter aff_history must roll back")
}

func TestInsertWithoutInviterChangesNothing(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "noinv_inviter", "NOIV")
	invitee := &User{Username: "noinv_invitee", Password: "password123", DisplayName: "noinv_invitee"}

	require.NoError(t, invitee.Insert(0), "registration without inviter must succeed")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Zero(t, inviterAfter.AffCount)
	assert.Zero(t, inviterAfter.AffQuota)
	assert.Zero(t, inviterAfter.AffHistoryQuota)
}

func TestQuotaForInviterZeroOnlyCountsInvitation(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	originalQuotaForInviter := common.QuotaForInviter
	common.QuotaForInviter = 0
	t.Cleanup(func() { common.QuotaForInviter = originalQuotaForInviter })

	inviter := createInviter(t, "zero_inviter", "ZERO")
	invitee := &User{Username: "zero_invitee", Password: "password123", DisplayName: "zero_invitee"}

	require.NoError(t, invitee.Insert(inviter.Id), "registration with zero reward must succeed")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, 1, inviterAfter.AffCount, "aff_count must still track the invitation")
	assert.Zero(t, inviterAfter.AffQuota, "no quota reward when QuotaForInviter is 0")
	assert.Zero(t, inviterAfter.AffHistoryQuota, "no history reward when QuotaForInviter is 0")
}

func TestQuotaForInviterMaxCountCapsRewardsNotCounts(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	originalMaxCount := common.QuotaForInviterMaxCount
	common.QuotaForInviterMaxCount = 1
	t.Cleanup(func() { common.QuotaForInviterMaxCount = originalMaxCount })

	inviter := createInviter(t, "cap_inviter", "CAPS")

	first := &User{Username: "cap_first", Password: "password123", DisplayName: "cap_first"}
	require.NoError(t, first.Insert(inviter.Id), "first invited registration failed")
	inviterAfterFirst := loadUser(t, inviter.Id)
	assert.Equal(t, 1, inviterAfterFirst.AffCount)
	assert.Equal(t, common.QuotaForInviter, inviterAfterFirst.AffQuota, "first invitation within cap earns the reward")

	second := &User{Username: "cap_second", Password: "password123", DisplayName: "cap_second"}
	require.NoError(t, second.Insert(inviter.Id), "second invited registration failed")
	inviterAfterSecond := loadUser(t, inviter.Id)
	assert.Equal(t, 2, inviterAfterSecond.AffCount, "aff_count keeps counting beyond the cap")
	assert.Equal(t, common.QuotaForInviter, inviterAfterSecond.AffQuota, "no quota reward beyond the cap")
	assert.Equal(t, common.QuotaForInviter, inviterAfterSecond.AffHistoryQuota, "no history reward beyond the cap")
}

func TestQuotaForInviterMaxCountZeroIsUnlimited(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "uncap_inviter", "UNCP")

	for i := 0; i < 2; i++ {
		invitee := &User{Username: "uncap_invitee_" + string(rune('a'+i)), Password: "password123", DisplayName: "u"}
		require.NoError(t, invitee.Insert(inviter.Id), "registration %d failed", i)
	}

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, 2, inviterAfter.AffCount)
	assert.Equal(t, 2*common.QuotaForInviter, inviterAfter.AffQuota, "unlimited cap rewards every invitation")
	assert.Equal(t, 2*common.QuotaForInviter, inviterAfter.AffHistoryQuota)
}

func TestMaxQuotaBoundaryRejectsOverflowAndRollsBack(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "maxq_inviter", "MXQT")
	require.NoError(t, DB.Model(inviter).Updates(map[string]interface{}{
		"aff_quota":   common.MaxQuota - common.QuotaForInviter,
		"aff_history": common.MaxQuota - common.QuotaForInviter,
	}).Error)

	invitee := &User{Username: "maxq_invitee", Password: "password123", DisplayName: "maxq_invitee"}
	require.NoError(t, invitee.Insert(inviter.Id), "reward exactly at MaxQuota must succeed")

	inviterAtMax := loadUser(t, inviter.Id)
	assert.Equal(t, common.MaxQuota, inviterAtMax.AffQuota, "aff_quota lands exactly on MaxQuota")
	assert.Equal(t, common.MaxQuota, inviterAtMax.AffHistoryQuota, "aff_history lands exactly on MaxQuota")

	// One more invited registration would overflow: the whole registration must
	// roll back and the inviter values must stay untouched (no negative wrap).
	overflow := &User{Username: "maxq_overflow", Password: "password123", DisplayName: "maxq_overflow"}
	err := overflow.Insert(inviter.Id)
	require.Error(t, err, "registration past MaxQuota must fail closed")
	assert.NotContains(t, err.Error(), "record", "overflow must be the reject reason")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "maxq_overflow").Count(&count).Error)
	assert.Zero(t, count, "overflowing registration must not persist the invitee")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, common.MaxQuota, inviterAfter.AffQuota, "inviter aff_quota must stay at MaxQuota")
	assert.Equal(t, common.MaxQuota, inviterAfter.AffHistoryQuota, "inviter aff_history must stay at MaxQuota")
	assert.Equal(t, 1, inviterAfter.AffCount, "inviter aff_count must stay at the last successful registration")
}

func TestMissingInviterFailsRegistrationClosed(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	invitee := &User{Username: "missing_invitee", Password: "password123", DisplayName: "missing_invitee"}
	err := invitee.Insert(999999)
	require.Error(t, err, "registration with a resolved-but-missing inviter must fail closed")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "missing_invitee").Count(&count).Error)
	assert.Zero(t, count, "invitee must not persist when the inviter row is missing")

	// RowsAffected == 0 on the direct update path is covered by the same
	// fail-closed branch (the locked read fails before any UPDATE is issued).
	err = DB.Transaction(func(tx *gorm.DB) error {
		return recordInviteRegistrationTx(tx, 999999)
	})
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "missing inviter must surface ErrRecordNotFound")
}

func TestUnconfirmedComplianceStillCountsInvitationWithoutQuota(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.ComplianceConfirmed = false

	inviter := createInviter(t, "comp_inviter", "CMPL")
	invitee := &User{Username: "comp_invitee", Password: "password123", DisplayName: "comp_invitee"}

	require.NoError(t, invitee.Insert(inviter.Id), "registration must succeed without compliance confirmation")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, 1, inviterAfter.AffCount, "invitation relationship is recorded regardless of compliance")
	assert.Zero(t, inviterAfter.AffQuota, "no quota reward before payment compliance is confirmed")
	assert.Zero(t, inviterAfter.AffHistoryQuota, "no history reward before payment compliance is confirmed")
}

func TestTransferAffQuotaToQuotaConsumesImmediateReward(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	originalQuotaForInviter := common.QuotaForInviter
	common.QuotaForInviter = int(2 * common.QuotaPerUnit)
	t.Cleanup(func() { common.QuotaForInviter = originalQuotaForInviter })

	inviter := createInviter(t, "transfer_inviter", "TRNS")
	invitee := &User{Username: "transfer_invitee", Password: "password123", DisplayName: "transfer_invitee"}
	require.NoError(t, invitee.Insert(inviter.Id), "invited registration failed")

	inviterBefore := loadUser(t, inviter.Id)
	assert.Equal(t, common.QuotaForInviter, inviterBefore.AffQuota)

	// GetSelf / Hub read the same durable row.
	hubView, err := GetUserById(inviter.Id, true)
	require.NoError(t, err, "Hub-style read failed")
	assert.Equal(t, inviterBefore.AffQuota, hubView.AffQuota, "Hub read must equal durable DB")
	assert.Equal(t, inviterBefore.AffHistoryQuota, hubView.AffHistoryQuota, "Hub read must equal durable DB history")

	require.NoError(t, inviter.TransferAffQuotaToQuota(common.QuotaForInviter), "transfer of the immediate reward failed")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Zero(t, inviterAfter.AffQuota, "aff_quota reduced after transfer")
	assert.Equal(t, common.QuotaForInviter, inviterAfter.AffHistoryQuota, "aff_history is not reduced by transfer")
	inviterAfterQuota := inviterAfter.Quota
	assert.Equal(t, inviterBefore.Quota+common.QuotaForInviter, inviterAfterQuota, "quota increased by the transferred reward")
}

func TestInvitedRegistrationAtMaxQuotaMinusOneLandsExactlyOnMaxQuota(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "nearmax_inviter", "NRMX")
	require.NoError(t, DB.Model(inviter).Update("aff_count", common.MaxQuota-1).Error)

	invitee := &User{Username: "nearmax_invitee", Password: "password123", DisplayName: "nearmax_invitee"}
	require.NoError(t, invitee.Insert(inviter.Id), "counter at MaxQuota-1 must still accept one registration")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, common.MaxQuota, inviterAfter.AffCount, "aff_count lands exactly on MaxQuota")
	assert.Equal(t, common.QuotaForInviter, inviterAfter.AffQuota, "reward is still granted at MaxQuota-1")
	assert.Equal(t, common.QuotaForInviter, inviterAfter.AffHistoryQuota, "history reward is still granted at MaxQuota-1")
}

// Regression: previously the aff_count + 1 gorm.Expr ran even when the reward
// was suppressed (QuotaForInviter == 0, unconfirmed compliance, reached
// MaxCount), letting a saturated counter overflow/wrap at the DB layer. A
// saturated counter must now reject the whole registration and roll it back.
func TestInvitedAtCountSaturatedMaxQuotaRejectsAndRollsBack(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "satmax_inviter", "SATX")
	require.NoError(t, DB.Model(&inviter).Updates(map[string]interface{}{
		"aff_count": common.MaxQuota,
	}).Error)

	invitee := &User{Username: "satmax_invitee", Password: "password123", DisplayName: "satmax_invitee"}
	err := invitee.Insert(inviter.Id)
	require.Error(t, err, "saturated aff_count must reject the registration")
	assert.NotContains(t, err.Error(), "record", "saturation must be the reject reason")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "satmax_invitee").Count(&count).Error)
	assert.Zero(t, count, "rejected invitee must not persist")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, common.MaxQuota, inviterAfter.AffCount, "saturated aff_count must stay untouched")
	assert.Zero(t, inviterAfter.AffQuota, "no partial reward write on rejection")
	assert.Zero(t, inviterAfter.AffHistoryQuota, "no partial history write on rejection")
}

func TestQuotaForInviterZeroSaturatedCounterStillRejects(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	originalQuotaForInviter := common.QuotaForInviter
	common.QuotaForInviter = 0
	t.Cleanup(func() { common.QuotaForInviter = originalQuotaForInviter })

	inviter := createInviter(t, "zero_sat_inviter", "ZSAT")
	require.NoError(t, DB.Model(&inviter).Updates(map[string]interface{}{
		"aff_count": common.MaxQuota,
	}).Error)

	invitee := &User{Username: "zero_sat_invitee", Password: "password123", DisplayName: "zero_sat_invitee"}
	require.Error(t, invitee.Insert(inviter.Id), "QuotaForInviter==0 must not bypass the saturated counter guard")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "zero_sat_invitee").Count(&count).Error)
	assert.Zero(t, count, "rejected invitee must not persist")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, common.MaxQuota, inviterAfter.AffCount, "saturated aff_count must stay untouched")
	assert.Zero(t, inviterAfter.AffQuota)
	assert.Zero(t, inviterAfter.AffHistoryQuota)
}

func TestUnconfirmedComplianceSaturatedCounterStillRejects(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.ComplianceConfirmed = false

	inviter := createInviter(t, "comp_sat_inviter", "CSAT")
	require.NoError(t, DB.Model(&inviter).Updates(map[string]interface{}{
		"aff_count": common.MaxQuota,
	}).Error)

	invitee := &User{Username: "comp_sat_invitee", Password: "password123", DisplayName: "comp_sat_invitee"}
	require.Error(t, invitee.Insert(inviter.Id), "unconfirmed compliance must not bypass the saturated counter guard")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "comp_sat_invitee").Count(&count).Error)
	assert.Zero(t, count, "rejected invitee must not persist")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, common.MaxQuota, inviterAfter.AffCount, "saturated aff_count must stay untouched")
	assert.Zero(t, inviterAfter.AffQuota)
	assert.Zero(t, inviterAfter.AffHistoryQuota)
}

func TestQuotaForInviterMaxCountReachedSaturatedCounterStillRejects(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	originalMaxCount := common.QuotaForInviterMaxCount
	common.QuotaForInviterMaxCount = 1
	t.Cleanup(func() { common.QuotaForInviterMaxCount = originalMaxCount })

	inviter := createInviter(t, "maxc_sat_inviter", "MCSAT")
	require.NoError(t, DB.Model(&inviter).Updates(map[string]interface{}{
		"aff_count": common.MaxQuota,
	}).Error)

	invitee := &User{Username: "maxc_sat_invitee", Password: "password123", DisplayName: "maxc_sat_invitee"}
	require.Error(t, invitee.Insert(inviter.Id), "reached QuotaForInviterMaxCount must not bypass the saturated counter guard")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "maxc_sat_invitee").Count(&count).Error)
	assert.Zero(t, count, "rejected invitee must not persist")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, common.MaxQuota, inviterAfter.AffCount, "saturated aff_count must stay untouched")
	assert.Zero(t, inviterAfter.AffQuota)
	assert.Zero(t, inviterAfter.AffHistoryQuota)
}

func TestNegativeAffCountFailsClosedAndRollsBack(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	inviter := createInviter(t, "negc_inviter", "NGCT")
	require.NoError(t, DB.Model(&inviter).Updates(map[string]interface{}{
		"aff_count": -1,
	}).Error)

	invitee := &User{Username: "negc_invitee", Password: "password123", DisplayName: "negc_invitee"}
	require.Error(t, invitee.Insert(inviter.Id), "negative aff_count is corrupted data and must fail closed")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "negc_invitee").Count(&count).Error)
	assert.Zero(t, count, "rejected invitee must not persist")

	inviterAfter := loadUser(t, inviter.Id)
	assert.Equal(t, -1, inviterAfter.AffCount, "corrupted aff_count must not be normalized by an unconditional +1")
	assert.Zero(t, inviterAfter.AffQuota)
	assert.Zero(t, inviterAfter.AffHistoryQuota)
}

func TestNegativeAffQuotaOrAffHistoryFailsClosed(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	quotaInviter := createInviter(t, "negq_inviter", "NGQ1")
	require.NoError(t, DB.Model(&quotaInviter).Updates(map[string]interface{}{
		"aff_count":   1,
		"aff_quota":   -1,
		"aff_history": 0,
	}).Error)

	historyInviter := createInviter(t, "negh_inviter", "NGH1")
	require.NoError(t, DB.Model(&historyInviter).Updates(map[string]interface{}{
		"aff_count":   1,
		"aff_quota":   0,
		"aff_history": -1,
	}).Error)

	for _, inviter := range []*User{quotaInviter, historyInviter} {
		invitee := &User{Username: "negq_invitee_" + inviter.AffCode, Password: "password123", DisplayName: "neg"}
		require.Error(t, invitee.Insert(inviter.Id), "negative quota field for inviter %s must fail closed", inviter.AffCode)

		var count int64
		require.NoError(t, DB.Model(&User{}).Where("username = ?", "negq_invitee_"+inviter.AffCode).Count(&count).Error)
		assert.Zero(t, count, "rejected invitee for inviter %s must not persist", inviter.AffCode)
	}

	quotaAfter := loadUser(t, quotaInviter.Id)
	assert.Equal(t, -1, quotaAfter.AffQuota, "corrupted aff_quota must stay untouched")
	assert.Equal(t, 1, quotaAfter.AffCount, "aff_count must not advance when the reward fields are corrupted")
	historyAfter := loadUser(t, historyInviter.Id)
	assert.Equal(t, -1, historyAfter.AffHistoryQuota, "corrupted aff_history must stay untouched")
	assert.Equal(t, 1, historyAfter.AffCount, "aff_count must not advance when the history field is corrupted")
}

func TestAffQuotaOrAffHistoryAtMaxRejectsBeforeAnyBump(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()

	quotaInviter := createInviter(t, "mq_inviter", "MQOT")
	require.NoError(t, DB.Model(&quotaInviter).Updates(map[string]interface{}{
		"aff_count":   1,
		"aff_quota":   common.MaxQuota,
		"aff_history": 0,
	}).Error)

	historyInviter := createInviter(t, "mh_inviter", "MHST")
	require.NoError(t, DB.Model(&historyInviter).Updates(map[string]interface{}{
		"aff_count":   1,
		"aff_quota":   0,
		"aff_history": common.MaxQuota,
	}).Error)

	for _, inviter := range []*User{quotaInviter, historyInviter} {
		invitee := &User{Username: "max_" + inviter.AffCode, Password: "password123", DisplayName: "m"}
		require.Error(t, invitee.Insert(inviter.Id), "reward on top of MaxQuota for inviter %s must fail closed", inviter.AffCode)

		var count int64
		require.NoError(t, DB.Model(&User{}).Where("username = ?", "max_"+inviter.AffCode).Count(&count).Error)
		assert.Zero(t, count, "rejected invitee for inviter %s must not persist", inviter.AffCode)
	}

	quotaAfter := loadUser(t, quotaInviter.Id)
	assert.Equal(t, common.MaxQuota, quotaAfter.AffQuota, "saturated aff_quota must stay untouched")
	assert.Equal(t, 1, quotaAfter.AffCount, "aff_count must not bump when the reward would overflow")
	historyAfter := loadUser(t, historyInviter.Id)
	assert.Equal(t, common.MaxQuota, historyAfter.AffHistoryQuota, "saturated aff_history must stay untouched")
	assert.Equal(t, 1, historyAfter.AffCount, "aff_count must not bump when the history reward would overflow")
}
