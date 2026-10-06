package model

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createQuotaTestUser(t *testing.T, username string, quota int) *User {
	t.Helper()
	user := &User{
		Username: username,
		Password: "password",
		Status:   common.UserStatusEnabled,
		Quota:    quota,
		AffCode:  fmt.Sprintf("aff%s%d", username, quota),
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func loadUserQuota(t *testing.T, id int) int {
	t.Helper()
	var u User
	require.NoError(t, DB.First(&u, id).Error)
	return u.Quota
}

func TestIncreaseUserQuota_MaxQuotaBounds(t *testing.T) {
	setupUserQuotaTestState(t)

	tests := []struct {
		name     string
		start    int
		increase int
		wantErr  bool
		want     int
	}{
		{name: "zero-to-max-succeeds", start: 0, increase: common.MaxQuota, wantErr: false, want: common.MaxQuota},
		{name: "one-plus-max-rejected", start: 1, increase: common.MaxQuota, wantErr: true, want: 1},
		{name: "max-plus-one-rejected", start: common.MaxQuota, increase: 1, wantErr: true, want: common.MaxQuota},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := createQuotaTestUser(t, fmt.Sprintf("qinc-bound-%d", i), tt.start)
			err := IncreaseUserQuota(user.Id, tt.increase, false)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, loadUserQuota(t, user.Id))
		})
	}
}

func TestIncreaseUserQuota_RejectsInvalidAmounts(t *testing.T) {
	setupUserQuotaTestState(t)
	user := createQuotaTestUser(t, "qinc-invalid", 100)

	err := IncreaseUserQuota(user.Id, common.MaxQuota+1, false)
	require.Error(t, err)
	assert.Equal(t, "quota 超出合法范围", err.Error())
	assert.Equal(t, 100, loadUserQuota(t, user.Id))

	err = IncreaseUserQuota(user.Id, -1, false)
	require.Error(t, err)
	assert.Equal(t, "quota 不能为负数！", err.Error())
	assert.Equal(t, 100, loadUserQuota(t, user.Id))

	// zero amount is a no-op success and must not change quota
	require.NoError(t, IncreaseUserQuota(user.Id, 0, false))
	assert.Equal(t, 100, loadUserQuota(t, user.Id))
}

func TestIncreaseUserQuota_UserNotFound(t *testing.T) {
	setupUserQuotaTestState(t)
	err := IncreaseUserQuota(1234567, 100, false)
	require.Error(t, err)
	assert.Equal(t, "用户额度增加失败：用户不存在或超出最大额度范围", err.Error())
}

func TestIncreaseUserQuotaTx_BasicContract(t *testing.T) {
	setupUserQuotaTestState(t)
	user := createQuotaTestUser(t, "qinc-tx-basic", 100)

	require.Error(t, IncreaseUserQuotaTx(nil, user.Id, 1))

	require.NoError(t, IncreaseUserQuotaTx(DB, user.Id, 0))
	assert.Equal(t, 100, loadUserQuota(t, user.Id))

	require.Error(t, IncreaseUserQuotaTx(DB, user.Id, common.MaxQuota+1))
	assert.Equal(t, 100, loadUserQuota(t, user.Id))

	require.Error(t, IncreaseUserQuotaTx(DB, user.Id, common.MaxQuota))
	assert.Equal(t, 100, loadUserQuota(t, user.Id))

	require.Error(t, IncreaseUserQuotaTx(DB, 1234567, 1))
}

func TestIncreaseUserQuotaTx_CommitAndRollback(t *testing.T) {
	setupUserQuotaTestState(t)
	user := createQuotaTestUser(t, "qinc-tx-rollback", 100)

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, IncreaseUserQuotaTx(tx, user.Id, 50))
		return nil
	}))
	assert.Equal(t, 150, loadUserQuota(t, user.Id))

	// IncreaseUserQuotaTx must not open a nested transaction: the +50 must be
	// rolled back together with the outer transaction's abort.
	require.Error(t, DB.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, IncreaseUserQuotaTx(tx, user.Id, 50))
		return errors.New("abort outer transaction")
	}))
	assert.Equal(t, 150, loadUserQuota(t, user.Id))

	// A failing IncreaseUserQuotaTx must roll back other writes of the same tx.
	require.Error(t, DB.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Model(&User{}).Where("id = ?", user.Id).
			Update("display_name", "mutated-inside-tx").Error)
		return IncreaseUserQuotaTx(tx, user.Id, common.MaxQuota)
	}))
	var after User
	require.NoError(t, DB.First(&after, user.Id).Error)
	assert.Equal(t, 150, after.Quota)
	assert.Equal(t, "", after.DisplayName)
}

func TestIncreaseUserQuota_ConcurrentCannotExceedMax(t *testing.T) {
	setupUserQuotaTestState(t)
	user := createQuotaTestUser(t, "qinc-concurrent", common.MaxQuota-500)

	const workers = 12
	const each = 100
	var successes int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			if err := IncreaseUserQuota(user.Id, each, false); err == nil {
				atomic.AddInt32(&successes, 1)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(5), atomic.LoadInt32(&successes), "exactly 5 of 12 increases may succeed")
	assert.Equal(t, common.MaxQuota, loadUserQuota(t, user.Id))
}

func TestDecreaseUserQuota_DelegatesToReserve(t *testing.T) {
	setupUserQuotaTestState(t)
	user := createQuotaTestUser(t, "qdec-delegate", 100)

	require.NoError(t, DecreaseUserQuota(user.Id, 60, true))
	assert.Equal(t, 40, loadUserQuota(t, user.Id))

	err := DecreaseUserQuota(user.Id, 50, true)
	require.Error(t, err)
	assert.Equal(t, "用户额度不足", err.Error())
	assert.Equal(t, 40, loadUserQuota(t, user.Id))

	require.NoError(t, DecreaseUserQuota(user.Id, 0, true))
	assert.Equal(t, 40, loadUserQuota(t, user.Id))
}

func TestRedeemWithDetail_MaxQuotaBoundRollsBack(t *testing.T) {
	setupUserQuotaTestState(t)
	// LOCAL-ADAPT: 兑换码走 creditTopUpQuota（与 topup 一致），钱包上限为
	// common.MaxWalletQuota（64 位钱包），不再是旧 32 位 common.MaxQuota。
	user := createQuotaTestUser(t, "qinc-redeem-bound", common.MaxWalletQuota-10)

	key := "20000000000000000000000000000001"
	redemption := &Redemption{
		Name:        "redeem-quota-bound",
		Key:         key,
		Status:      common.RedemptionCodeStatusEnabled,
		Quota:       20,
		CreatedTime: common.GetTimestamp(),
	}
	require.NoError(t, DB.Create(redemption).Error)

	_, err := Redeem(key, user.Id)
	require.Error(t, err)

	var afterRedemption Redemption
	require.NoError(t, DB.First(&afterRedemption, "name = ?", "redeem-quota-bound").Error)
	assert.Equal(t, common.RedemptionCodeStatusEnabled, afterRedemption.Status,
		"redemption code must stay enabled after rolled-back redeem")
	assert.Equal(t, common.MaxWalletQuota-10, loadUserQuota(t, user.Id),
		"user quota must be unchanged after rolled-back redeem")
}
