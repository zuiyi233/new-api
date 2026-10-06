package model

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 批次 C：TransferAffQuotaToQuota 契约测试。
//
// 契约：
//   - 输入校验：quota<=0 / quota<QuotaPerUnit / quota>MaxQuota 在事务外直接拒绝，
//     无任何 DB 副作用；
//   - 事务内锁行 + 原子条件 UPDATE（aff_quota >= amount 且 quota + amount <=
//     MaxQuota），不允许内存增减 + 全量 Save 绕过 DB 边界；
//   - RowsAffected != 1 时按锁行快照区分错误：aff_quota 不足 → "邀请额度不足"，
//     否则 → 超出最大额度范围；
//   - commit 成功后 InvalidateUserQuotaCacheBestEffort：缓存键不存在，
//     下一次读取从 DB 完整水合。

func seedAffTransferUser(t *testing.T, quota, affQuota int) *User {
	t.Helper()
	user := &User{
		Username:    "aff_transfer_user",
		Password:    "password123",
		DisplayName: "aff_transfer_user",
		AffCode:     "AFTR",
	}
	require.NoError(t, DB.Create(user).Error, "failed to create transfer user")
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Updates(map[string]interface{}{
		"quota":     quota,
		"aff_quota": affQuota,
	}).Error)
	return user
}

func TestTransferAffQuotaToQuotaNormalSucceedsAndInvalidatesCache(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1
	srv := setupMiniRedisEnv(t)

	user := seedAffTransferUser(t, 100, 1000)
	seedCompleteUserHash(t, user.Id, 100)
	require.True(t, userCacheKeyExists(t, user.Id), "user cache must be seeded")

	require.NoError(t, user.TransferAffQuotaToQuota(100), "normal transfer must succeed")

	after := loadUser(t, user.Id)
	assert.Equal(t, 900, after.AffQuota, "aff_quota must decrease by the transferred amount")
	assert.Equal(t, 200, after.Quota, "quota must increase by the transferred amount")
	assert.False(t, srv.keyExists(t, getUserCacheKey(user.Id)), "user quota cache must be invalidated after commit")

	hydrated, err := GetUserCache(user.Id)
	require.NoError(t, err)
	require.NotNil(t, hydrated)
	assert.Equal(t, 200, hydrated.Quota, "re-hydration must serve the committed DB value")
}

func TestTransferAffQuotaToQuotaExactlyReachesMaxQuota(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1

	const amount = 100
	user := seedAffTransferUser(t, common.MaxQuota-amount, 1000)

	require.NoError(t, user.TransferAffQuotaToQuota(amount), "transfer landing exactly on MaxQuota must succeed")

	after := loadUser(t, user.Id)
	assert.Equal(t, common.MaxQuota, after.Quota, "quota must land exactly on MaxQuota")
	assert.Equal(t, 900, after.AffQuota, "aff_quota must decrease by the transferred amount")
}

func TestTransferAffQuotaToQuotaRejectsMaxQuotaOverflow(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1

	const amount = 100
	user := seedAffTransferUser(t, common.MaxQuota-amount+1, 1000)

	err := user.TransferAffQuotaToQuota(amount)
	require.Error(t, err, "transfer past MaxQuota must fail closed")
	assert.Contains(t, err.Error(), "超出最大额度范围", "aff_quota is sufficient, so the reject reason must be the quota bound")

	after := loadUser(t, user.Id)
	assert.Equal(t, common.MaxQuota-amount+1, after.Quota, "quota must stay untouched")
	assert.Equal(t, 1000, after.AffQuota, "aff_quota must stay untouched")
}

func TestTransferAffQuotaToQuotaRejectsInvalidInputs(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1

	user := seedAffTransferUser(t, 100, 1000)

	cases := []struct {
		name    string
		amount  int
		message string
	}{
		{name: "negative", amount: -100, message: "转移额度必须为正数"},
		{name: "zero", amount: 0, message: "转移额度必须为正数"},
		{name: "max_quota_plus_one", amount: common.MaxQuota + 1, message: "quota 超出合法范围"},
		{name: "huge_within_max", amount: common.MaxQuota - 1, message: "邀请额度不足"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := user.TransferAffQuotaToQuota(tc.amount)
			require.Error(t, err, "amount %d must be rejected", tc.amount)
			assert.Contains(t, err.Error(), tc.message)

			after := loadUser(t, user.Id)
			assert.Equal(t, 100, after.Quota, "quota must stay untouched")
			assert.Equal(t, 1000, after.AffQuota, "aff_quota must stay untouched")
		})
	}
}

func TestTransferAffQuotaToQuotaInvalidatesStaleCache(t *testing.T) {
	cleanup := setupAffiliateUserTestDB(t)
	defer cleanup()
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1
	srv := setupMiniRedisEnv(t)

	user := seedAffTransferUser(t, 100, 1000)
	seedCompleteUserHash(t, user.Id, 999999) // stale cache value differs from the DB
	require.True(t, srv.keyExists(t, getUserCacheKey(user.Id)), "stale cache must be seeded")

	require.NoError(t, user.TransferAffQuotaToQuota(100))

	assert.False(t, srv.keyExists(t, getUserCacheKey(user.Id)), "stale cache must be invalidated after transfer")

	hydrated, err := GetUserCache(user.Id)
	require.NoError(t, err)
	require.NotNil(t, hydrated)
	assert.Equal(t, 200, hydrated.Quota, "hydration must serve the committed value, not the stale 999999")
}

func TestTransferAffQuotaToQuotaConcurrentConservesBalance(t *testing.T) {
	truncateTables(t)
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1

	const (
		initialQuota    = 100
		initialAffQuota = 400
		amount          = 100
		workers         = 8
	)
	insertUserForPaymentGuardTest(t, 7601, initialQuota)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 7601).Update("aff_quota", initialAffQuota).Error)

	var (
		successes atomic.Int64
		failures  atomic.Int64
		wg        sync.WaitGroup
		start     = make(chan struct{})
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := (&User{Id: 7601}).TransferAffQuotaToQuota(amount); err != nil {
				failures.Add(1)
				return
			}
			successes.Add(1)
		}()
	}
	close(start)
	wg.Wait()

	success := int(successes.Load())
	assert.Equal(t, int64(workers), successes.Load()+failures.Load(), "every worker must either succeed or fail")
	assert.Equal(t, initialAffQuota/amount, success, "only aff_quota/amount transfers may succeed")

	after := loadUser(t, 7601)
	assert.Equal(t, initialAffQuota-success*amount, after.AffQuota, "aff_quota must shrink by the succeeded amount")
	assert.Equal(t, initialQuota+success*amount, after.Quota, "quota must grow by the succeeded amount")
	assert.GreaterOrEqual(t, after.AffQuota, 0, "aff_quota must never go negative")
	assert.LessOrEqual(t, after.Quota, common.MaxQuota, "quota must never exceed MaxQuota")
	assert.Equal(t, initialAffQuota+initialQuota, after.AffQuota+after.Quota, "aff_quota + quota must be conserved")
}
