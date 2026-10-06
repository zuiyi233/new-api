package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSubscriptionSQLiteMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	originalDB := DB
	originalMainDBType := common.MainDatabaseType()
	originalLogDBType := common.LogDatabaseType()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)

	t.Cleanup(func() {
		DB = originalDB
		common.SetDatabaseTypes(originalMainDBType, originalLogDBType)
		sqlDB, sqlErr := db.DB()
		if sqlErr == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

func subscriptionPlanSQLiteColumns(t *testing.T, db *gorm.DB) map[string]struct{} {
	t.Helper()

	var cols []struct {
		Name string `gorm:"column:name"`
	}
	require.NoError(t, db.Raw("PRAGMA table_info(`subscription_plans`)").Scan(&cols).Error)

	got := make(map[string]struct{}, len(cols))
	for _, col := range cols {
		got[col.Name] = struct{}{}
	}
	return got
}

func requireSubscriptionPlanSQLiteColumns(t *testing.T, db *gorm.DB, names ...string) {
	t.Helper()

	cols := subscriptionPlanSQLiteColumns(t, db)
	for _, name := range names {
		_, ok := cols[name]
		require.Truef(t, ok, "expected subscription_plans column %q", name)
	}
}

func TestEnsureSubscriptionPlanTableSQLiteCreatesLocalSubscriptionColumns(t *testing.T) {
	db := setupSubscriptionSQLiteMigrationTestDB(t)

	require.NoError(t, ensureSubscriptionPlanTableSQLite())

	requireSubscriptionPlanSQLiteColumns(t, db,
		"allow_balance_pay",
		"allow_wallet_overflow",
		"downgrade_group",
		"gift_quota_amount",
		"product_key",
		"product_plan_key",
		"product_entitlements_json",
	)
}

func TestEnsureSubscriptionPlanTableSQLiteIsIdempotent(t *testing.T) {
	setupSubscriptionSQLiteMigrationTestDB(t)

	require.NoError(t, ensureSubscriptionPlanTableSQLite())
	require.NoError(t, ensureSubscriptionPlanTableSQLite())
}

func TestEnsureSubscriptionPlanTableSQLiteAddsMissingLocalSubscriptionColumns(t *testing.T) {
	db := setupSubscriptionSQLiteMigrationTestDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE subscription_plans (
		id integer,
		title varchar(128) NOT NULL,
		allow_balance_pay numeric DEFAULT 1,
		PRIMARY KEY (id)
	)`).Error)

	require.NoError(t, ensureSubscriptionPlanTableSQLite())

	requireSubscriptionPlanSQLiteColumns(t, db,
		"allow_balance_pay",
		"allow_wallet_overflow",
		"downgrade_group",
		"gift_quota_amount",
		"product_key",
		"product_plan_key",
		"product_entitlements_json",
	)
}
