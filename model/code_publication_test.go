package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupCodePublicationTestDB(t *testing.T) func() {
	t.Helper()

	originalDB := DB
	originalLogDB := LOG_DB

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")

	DB = db
	LOG_DB = db

	require.NoError(t, db.AutoMigrate(
		&CodePublication{},
		&CodeDelivery{},
		&CodeDeliveryOperationLog{},
		&UserSubscription{},
		&SubscriptionCode{},
		&RegistrationCode{},
		&Redemption{},
		&User{},
		&Log{},
	), "failed to migrate test tables")

	return func() {
		DB = originalDB
		LOG_DB = originalLogDB
	}
}

func TestRevokePublishedResourcesTx_Subscription(t *testing.T) {
	cleanup := setupCodePublicationTestDB(t)
	defer cleanup()

	sub := &UserSubscription{
		UserId:    1,
		PlanId:    1,
		Status:    "active",
		Source:    "order",
		StartTime: 1000,
		EndTime:   9999,
	}
	require.NoError(t, DB.Create(sub).Error)

	pub := &CodePublication{
		CodeType:              common.OrderClaimGrantTypeSubscription,
		GrantedSubscriptionId: sub.Id,
		PublicationStatus:     common.CodePublicationStatusPublished,
	}
	require.NoError(t, DB.Create(pub).Error)

	err := DB.Transaction(func(tx *gorm.DB) error {
		return revokePublishedResourcesTx(tx, pub)
	})
	require.NoError(t, err)

	var updated UserSubscription
	require.NoError(t, DB.First(&updated, sub.Id).Error)
	assert.Equal(t, "cancelled", updated.Status)
}

func TestRevokePublishedResourcesTx_SubscriptionCode(t *testing.T) {
	cleanup := setupCodePublicationTestDB(t)
	defer cleanup()

	code := &SubscriptionCode{
		Code:   "SUB-CODE-1",
		Name:   "test sub code",
		PlanId: 1,
		Status: common.SubscriptionCodeStatusEnabled,
	}
	require.NoError(t, DB.Create(code).Error)

	pub := &CodePublication{
		CodeType:          common.OrderClaimGrantTypeSubscriptionCode,
		CodeId:            code.Id,
		PublicationStatus: common.CodePublicationStatusPublished,
	}
	require.NoError(t, DB.Create(pub).Error)

	err := DB.Transaction(func(tx *gorm.DB) error {
		return revokePublishedResourcesTx(tx, pub)
	})
	require.NoError(t, err)

	var updated SubscriptionCode
	require.NoError(t, DB.First(&updated, code.Id).Error)
	assert.Equal(t, common.SubscriptionCodeStatusDisabled, updated.Status)
}

func TestRevokePublishedResourcesTx_RegistrationCode(t *testing.T) {
	cleanup := setupCodePublicationTestDB(t)
	defer cleanup()

	code := &RegistrationCode{
		Code:   "REG-CODE-1",
		Name:   "test reg code",
		Status: common.RegistrationCodeStatusEnabled,
	}
	require.NoError(t, DB.Create(code).Error)

	pub := &CodePublication{
		CodeType:          common.OrderClaimGrantTypeRegistrationCode,
		CodeId:            code.Id,
		PublicationStatus: common.CodePublicationStatusPublished,
	}
	require.NoError(t, DB.Create(pub).Error)

	err := DB.Transaction(func(tx *gorm.DB) error {
		return revokePublishedResourcesTx(tx, pub)
	})
	require.NoError(t, err)

	var updated RegistrationCode
	require.NoError(t, DB.First(&updated, code.Id).Error)
	assert.Equal(t, common.RegistrationCodeStatusDisabled, updated.Status)
}

func TestRevokePublishedResourcesTx_Redemption(t *testing.T) {
	cleanup := setupCodePublicationTestDB(t)
	defer cleanup()

	code := &Redemption{
		Key:    "RED-CODE-1",
		Status: common.RedemptionCodeStatusEnabled,
		Quota:  1000,
	}
	require.NoError(t, DB.Create(code).Error)

	pub := &CodePublication{
		CodeType:          common.OrderClaimGrantTypeRedemption,
		CodeId:            code.Id,
		PublicationStatus: common.CodePublicationStatusPublished,
	}
	require.NoError(t, DB.Create(pub).Error)

	err := DB.Transaction(func(tx *gorm.DB) error {
		return revokePublishedResourcesTx(tx, pub)
	})
	require.NoError(t, err)

	var updated Redemption
	require.NoError(t, DB.First(&updated, code.Id).Error)
	assert.Equal(t, common.RedemptionCodeStatusDisabled, updated.Status)
}

func TestRevokePublishedResourcesTx_AlreadyInactiveResource(t *testing.T) {
	cleanup := setupCodePublicationTestDB(t)
	defer cleanup()

	sub := &UserSubscription{
		UserId:    1,
		PlanId:    1,
		Status:    "expired",
		Source:    "order",
		StartTime: 1000,
		EndTime:   2000,
	}
	require.NoError(t, DB.Create(sub).Error)

	pub := &CodePublication{
		CodeType:              common.OrderClaimGrantTypeSubscription,
		GrantedSubscriptionId: sub.Id,
		PublicationStatus:     common.CodePublicationStatusPublished,
	}
	require.NoError(t, DB.Create(pub).Error)

	err := DB.Transaction(func(tx *gorm.DB) error {
		return revokePublishedResourcesTx(tx, pub)
	})
	require.NoError(t, err)

	var updated UserSubscription
	require.NoError(t, DB.First(&updated, sub.Id).Error)
	assert.Equal(t, "expired", updated.Status)
}

func TestRevokePublishedResourcesTx_ZeroCodeId(t *testing.T) {
	cleanup := setupCodePublicationTestDB(t)
	defer cleanup()

	pub := &CodePublication{
		CodeType:          common.OrderClaimGrantTypeSubscriptionCode,
		CodeId:            0,
		PublicationStatus: common.CodePublicationStatusPublished,
	}
	require.NoError(t, DB.Create(pub).Error)

	err := DB.Transaction(func(tx *gorm.DB) error {
		return revokePublishedResourcesTx(tx, pub)
	})
	require.NoError(t, err)
}
