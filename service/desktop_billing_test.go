package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/desktopgrant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDesktopFundingPreConsumeReservedAlreadyDoneSucceeds(t *testing.T) {
	ledger := desktopgrant.NewMemoryQuotaLedger(map[string]int64{"7": 100})
	funding := NewDesktopFunding(7, "grant-jti", "op-reuse", "device-1", "install-1", desktopgrant.DefaultClientType)
	funding.ledger = ledger

	require.NoError(t, funding.PreConsume(20))
	require.EqualValues(t, 20, funding.reservation.Units)
	require.False(t, funding.reservation.AlreadyDone)

	// Second PreConsume with same units must succeed (reuse reservation), not
	// return ErrIdempotencyConflict.
	require.NoError(t, funding.PreConsume(20))
	require.EqualValues(t, 20, funding.reservation.Units)
	require.False(t, funding.reservation.AlreadyDone)

	require.NoError(t, funding.Settle(0))
	// After settle, PreConsume same units is AlreadyDone without double charge.
	require.NoError(t, funding.PreConsume(20))
	require.True(t, funding.reservation.AlreadyDone)
}

func TestBillingSessionSettleDeltaZeroMarksDesktopChargeSettled(t *testing.T) {
	ledger := desktopgrant.NewMemoryQuotaLedger(map[string]int64{"9": 100})
	funding := NewDesktopFunding(9, "grant-jti", "op-settle-eq", "device-1", "install-1", desktopgrant.DefaultClientType)
	funding.ledger = ledger
	require.NoError(t, funding.PreConsume(40))

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:          9,
			IsDesktopDirect: true,
			IsPlayground:    true,
		},
		funding:          funding,
		preConsumedQuota: 40,
		tokenConsumed:    0,
	}
	// actual == preConsumed ⇒ delta==0; DesktopFunding.Settle must still run
	// so the durable receipt leaves reserved and becomes settled.
	require.NoError(t, session.Settle(40))
	require.True(t, session.settled)
	require.True(t, session.fundingSettled)

	again, err := ledger.ReserveWithIdentity(context.Background(), "9", "grant-jti", "op-settle-eq", "device-1", "install-1", desktopgrant.DefaultClientType, 40)
	require.NoError(t, err)
	require.True(t, again.AlreadyDone, "delta==0 settle must mark charge settled so reuse is AlreadyDone")
}

func TestBillingSessionNeedsRefundRecognizesDesktopFunding(t *testing.T) {
	ledger := desktopgrant.NewMemoryQuotaLedger(map[string]int64{"11": 100})
	funding := NewDesktopFunding(11, "grant-jti", "op-refund", "device-1", "install-1", desktopgrant.DefaultClientType)
	funding.ledger = ledger
	require.NoError(t, funding.PreConsume(15))

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:          11,
			IsDesktopDirect: true,
			IsPlayground:    true,
		},
		funding:          funding,
		preConsumedQuota: 15,
		tokenConsumed:    0, // playground path often leaves tokenConsumed at 0
	}
	require.True(t, session.NeedsRefund())

	require.NoError(t, session.Settle(15))
	require.False(t, session.NeedsRefund())
}

func TestDesktopFundingSettleViaDatabaseLedgerMarksSettled(t *testing.T) {
	originalDB := model.DB
	originalSQLite := common.UsingSQLite
	originalMySQL := common.UsingMySQL
	originalPG := common.UsingPostgreSQL
	db, err := gorm.Open(sqlite.Open("file:desktop-funding-settle?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	model.DB = db
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	t.Cleanup(func() {
		model.DB = originalDB
		common.UsingSQLite = originalSQLite
		common.UsingMySQL = originalMySQL
		common.UsingPostgreSQL = originalPG
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.DesktopAICharge{}))
	require.NoError(t, db.Create(&model.User{Id: 21, Username: "desktop-funding", Password: "password", Quota: 100, Status: 1}).Error)

	funding := NewDesktopFunding(21, "grant-jti", "db-settle-eq", "device-1", "install-1", desktopgrant.DefaultClientType)
	require.NoError(t, funding.PreConsume(35))

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:          21,
			IsDesktopDirect: true,
			IsPlayground:    true,
		},
		funding:          funding,
		preConsumedQuota: 35,
	}
	require.NoError(t, session.Settle(35))

	var charge model.DesktopAICharge
	require.NoError(t, db.Where("user_id = ? AND operation_id = ?", 21, "db-settle-eq").First(&charge).Error)
	require.Equal(t, "settled", charge.Status)
	require.EqualValues(t, 35, charge.Actual)

	var user model.User
	require.NoError(t, db.First(&user, 21).Error)
	require.Equal(t, 65, user.Quota)
}
