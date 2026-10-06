package model

import (
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSearchRedemptionsFiltersAndPaginates(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Redemption{}))
	require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&Redemption{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&Redemption{}).Error)
	})

	now := common.GetTimestamp()
	redemptions := []Redemption{
		{Id: 1, Name: "alpha-active", Key: "00000000000000000000000000000001", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: 0},
		{Id: 2, Name: "alpha-future", Key: "00000000000000000000000000000002", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: now + 3600},
		{Id: 3, Name: "alpha-expired", Key: "00000000000000000000000000000003", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: now - 10},
		{Id: 4, Name: "beta-disabled", Key: "00000000000000000000000000000004", Status: common.RedemptionCodeStatusDisabled, ExpiredTime: 0},
		{Id: 5, Name: "beta-used", Key: "00000000000000000000000000000005", Status: common.RedemptionCodeStatusUsed, ExpiredTime: 0},
	}
	require.NoError(t, DB.Create(&redemptions).Error)

	tests := []struct {
		name         string
		keyword      string
		status       int
		availability string
		startIdx     int
		num          int
		wantTotal    int64
		wantIds      []int
	}{
		{
			name:      "no filters returns all rows",
			num:       10,
			wantTotal: 5,
			wantIds:   []int{5, 4, 3, 2, 1},
		},
		{
			name:      "keyword filters by name prefix",
			keyword:   "alpha",
			num:       10,
			wantTotal: 3,
			wantIds:   []int{3, 2, 1},
		},
		{
			name:         "available filter excludes expired rows",
			availability: "available",
			num:          10,
			wantTotal:    2,
			wantIds:      []int{2, 1},
		},
		{
			name:         "expired filter returns enabled expired rows",
			availability: "expired",
			num:          10,
			wantTotal:    1,
			wantIds:      []int{3},
		},
		{
			name:         "disabled filter",
			availability: "disabled",
			num:          10,
			wantTotal:    1,
			wantIds:      []int{4},
		},
		{
			name:         "used filter",
			availability: "used",
			num:          10,
			wantTotal:    1,
			wantIds:      []int{5},
		},
		{
			name:      "pagination keeps unpaged total",
			startIdx:  1,
			num:       2,
			wantTotal: 5,
			wantIds:   []int{4, 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, total, err := SearchRedemptions(tt.keyword, tt.startIdx, tt.num, RedemptionQuery{
				Status:       tt.status,
				Availability: tt.availability,
			})
			require.NoError(t, err)
			assert.Equal(t, tt.wantTotal, total)
			gotIds := make([]int, 0, len(rows))
			for _, row := range rows {
				gotIds = append(gotIds, row.Id)
			}
			assert.Equal(t, tt.wantIds, gotIds)
		})
	}
}

func setupRedeemFixture(t *testing.T, quota int) (userId int, key string) {
	t.Helper()
	require.NoError(t, DB.AutoMigrate(&Redemption{}))
	require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&Redemption{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&Redemption{}).Error)
		DB.Exec("DELETE FROM users")
		DB.Exec("DELETE FROM logs")
	})

	user := &User{Username: "redeem-user", Password: "password", Status: common.UserStatusEnabled, Quota: 0}
	require.NoError(t, DB.Create(user).Error)

	key = "10000000000000000000000000000001"
	redemption := &Redemption{
		Name:        "redeem-test",
		Key:         key,
		Status:      common.RedemptionCodeStatusEnabled,
		Quota:       quota,
		CreatedTime: common.GetTimestamp(),
	}
	require.NoError(t, DB.Create(redemption).Error)
	return user.Id, key
}

func TestRedeemCreditsQuotaExactlyOnce(t *testing.T) {
	userId, key := setupRedeemFixture(t, 500)

	quota, err := Redeem(key, userId)
	require.NoError(t, err)
	assert.Equal(t, 500, quota)

	var user User
	require.NoError(t, DB.First(&user, "id = ?", userId).Error)
	assert.Equal(t, 500, user.Quota)

	var redemption Redemption
	require.NoError(t, DB.First(&redemption, "name = ?", "redeem-test").Error)
	assert.Equal(t, common.RedemptionCodeStatusUsed, redemption.Status)
	assert.Equal(t, userId, redemption.UsedUserId)

	// Redeeming the same code again must fail and must not credit quota.
	_, err = Redeem(key, userId)
	require.Error(t, err)
	require.NoError(t, DB.First(&user, "id = ?", userId).Error)
	assert.Equal(t, 500, user.Quota)
}

// Exactly one of several concurrent redeems of the same code may win, and
// quota must be credited exactly once.
func TestRedeemConcurrentSingleSuccess(t *testing.T) {
	userId, key := setupRedeemFixture(t, 300)

	const goroutines = 5
	successes := make([]bool, goroutines)
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(idx int) {
			defer wg.Done()
			if _, err := Redeem(key, userId); err == nil {
				successes[idx] = true
			}
		}(i)
	}
	wg.Wait()

	successCount := 0
	for _, ok := range successes {
		if ok {
			successCount++
		}
	}
	assert.Equal(t, 1, successCount, "exactly one concurrent redeem should succeed")

	var user User
	require.NoError(t, DB.First(&user, "id = ?", userId).Error)
	assert.Equal(t, 300, user.Quota, "quota must be credited exactly once")
}

// resetRedemptionTable 清空兑换码表并为每个测试注册清理钩子。
func resetRedemptionTable(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.AutoMigrate(&Redemption{}))
	require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&Redemption{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(&Redemption{}).Error)
	})
}

// 状态数值筛选与 keyword 组合筛选。available/disabled/used 等 Availability 语义
// 已由 TestSearchRedemptionsFiltersAndPaginates 覆盖，这里补充 numeric Status 分支、
// keyword+status 组合，以及 expired 只看 expired_time（不限定 status）的真实契约。
// 仅跑 SQLite 内存库（见 TestMain）；MySQL/PostgreSQL 实库 NOT RUN。
func TestSearchRedemptionsStatusFilter(t *testing.T) {
	resetRedemptionTable(t)

	now := common.GetTimestamp()
	redemptions := []Redemption{
		{Id: 1, Name: "alpha-active", Key: "10000000000000000000000000000011", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: 0},
		{Id: 2, Name: "alpha-future", Key: "10000000000000000000000000000012", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: now + 3600},
		{Id: 3, Name: "alpha-expired", Key: "10000000000000000000000000000013", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: now - 10},
		{Id: 4, Name: "beta-disabled", Key: "10000000000000000000000000000014", Status: common.RedemptionCodeStatusDisabled, ExpiredTime: 0},
		{Id: 5, Name: "beta-used", Key: "10000000000000000000000000000015", Status: common.RedemptionCodeStatusUsed, ExpiredTime: 0},
		{Id: 6, Name: "gamma-disabled-expired", Key: "10000000000000000000000000000016", Status: common.RedemptionCodeStatusDisabled, ExpiredTime: now - 100},
	}
	require.NoError(t, DB.Create(&redemptions).Error)

	tests := []struct {
		name         string
		keyword      string
		status       int
		availability string
		wantIds      []int
	}{
		{
			name:    "numeric status enabled returns only enabled rows",
			status:  common.RedemptionCodeStatusEnabled,
			wantIds: []int{3, 2, 1},
		},
		{
			name:    "numeric status disabled returns only disabled rows",
			status:  common.RedemptionCodeStatusDisabled,
			wantIds: []int{6, 4},
		},
		{
			name:    "numeric status used returns only used rows",
			status:  common.RedemptionCodeStatusUsed,
			wantIds: []int{5},
		},
		{
			name:    "keyword combined with numeric status",
			keyword: "beta",
			status:  common.RedemptionCodeStatusDisabled,
			wantIds: []int{4},
		},
		{
			name:         "expired selects by expired_time regardless of status",
			availability: "expired",
			wantIds:      []int{6, 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows, _, err := SearchRedemptions(tt.keyword, 0, 10, RedemptionQuery{
				Status:       tt.status,
				Availability: tt.availability,
			})
			require.NoError(t, err)
			gotIds := make([]int, 0, len(rows))
			for _, row := range rows {
				gotIds = append(gotIds, row.Id)
			}
			assert.Equal(t, tt.wantIds, gotIds)
		})
	}
}

// DeleteInvalidRedemptions 必须精确删除 used、disabled、已过期 enabled 三类码，
// 保留未过期（含永不过期）的 enabled 码；重复执行必须幂等（0 行、无错误）。
// 仅跑 SQLite 内存库（见 TestMain）；MySQL/PostgreSQL 实库 NOT RUN。
func TestDeleteInvalidRedemptions(t *testing.T) {
	resetRedemptionTable(t)

	now := common.GetTimestamp()
	redemptions := []Redemption{
		{Id: 1, Name: "keep-active", Key: "20000000000000000000000000000001", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: 0},
		{Id: 2, Name: "keep-future", Key: "20000000000000000000000000000002", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: now + 3600},
		{Id: 3, Name: "delete-expired", Key: "20000000000000000000000000000003", Status: common.RedemptionCodeStatusEnabled, ExpiredTime: now - 10},
		{Id: 4, Name: "delete-disabled", Key: "20000000000000000000000000000004", Status: common.RedemptionCodeStatusDisabled, ExpiredTime: 0},
		{Id: 5, Name: "delete-used", Key: "20000000000000000000000000000005", Status: common.RedemptionCodeStatusUsed, ExpiredTime: 0},
	}
	require.NoError(t, DB.Create(&redemptions).Error)

	rowsAffected, err := DeleteInvalidRedemptions()
	require.NoError(t, err)
	assert.Equal(t, int64(3), rowsAffected, "exactly used, disabled and expired-enabled codes must be deleted")

	var remaining []*Redemption
	require.NoError(t, DB.Find(&remaining).Error)
	require.Len(t, remaining, 2)
	gotIds := make([]int, 0, len(remaining))
	for _, row := range remaining {
		gotIds = append(gotIds, row.Id)
	}
	assert.ElementsMatch(t, []int{1, 2}, gotIds, "only non-expired enabled codes must survive")

	rowsAffected, err = DeleteInvalidRedemptions()
	require.NoError(t, err)
	assert.Equal(t, int64(0), rowsAffected, "second cleanup must be a no-op")
}
