package model

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupRegistrationCodeIPTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")

	origDB := DB
	origUsingSQLite := common.UsingSQLite
	origUsingMySQL := common.UsingMySQL
	origUsingPostgreSQL := common.UsingPostgreSQL
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	DB = db

	t.Cleanup(func() {
		DB = origDB
		common.UsingSQLite = origUsingSQLite
		common.UsingMySQL = origUsingMySQL
		common.UsingPostgreSQL = origUsingPostgreSQL
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})

	require.NoError(t, db.AutoMigrate(&RegistrationCode{}, &RegistrationCodeUsage{}), "failed to migrate")
	return db
}

type legacyRegistrationCodeUsageWithoutUniqueIP struct {
	Id                 int            `gorm:"primaryKey"`
	RegistrationCodeId int            `gorm:"index"`
	UserId             int            `gorm:"index"`
	UsedAt             int64          `gorm:"bigint"`
	IP                 string         `gorm:"type:varchar(64)"`
	Notes              string         `gorm:"type:text"`
	DeletedAt          gorm.DeletedAt `gorm:"index"`
}

func (legacyRegistrationCodeUsageWithoutUniqueIP) TableName() string {
	return "registration_code_usages"
}

func TestCheckIPAlreadyUsedRegistrationCodeTx_FirstIP_Succeeds(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	err := db.Transaction(func(tx *gorm.DB) error {
		return CheckIPAlreadyUsedRegistrationCodeTx(tx, "192.168.1.1")
	})
	assert.NoError(t, err, "first usage of an IP should not be blocked")
}

func TestCheckIPAlreadyUsedRegistrationCodeTx_SameIP_Fails(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	// Insert a usage record for IP 10.0.0.1
	usage := RegistrationCodeUsage{
		RegistrationCodeId: 1,
		UserId:             100,
		UsedAt:             common.GetTimestamp(),
		IP:                 "10.0.0.1",
		Notes:              "register",
	}
	require.NoError(t, db.Create(&usage).Error, "setup: create usage record")

	err := db.Transaction(func(tx *gorm.DB) error {
		return CheckIPAlreadyUsedRegistrationCodeTx(tx, "10.0.0.1")
	})
	assert.True(t, errors.Is(err, ErrIPAlreadyUsedRegistrationCode), "expected ErrIPAlreadyUsedRegistrationCode, got %v", err)
}

func TestCheckIPAlreadyUsedRegistrationCodeTx_DifferentIP_Succeeds(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	// Insert a usage record for IP 10.0.0.1
	usage := RegistrationCodeUsage{
		RegistrationCodeId: 1,
		UserId:             100,
		UsedAt:             common.GetTimestamp(),
		IP:                 "10.0.0.1",
		Notes:              "register",
	}
	require.NoError(t, db.Create(&usage).Error, "setup: create usage record")

	// A different IP should be allowed
	err := db.Transaction(func(tx *gorm.DB) error {
		return CheckIPAlreadyUsedRegistrationCodeTx(tx, "10.0.0.2")
	})
	assert.NoError(t, err, "different IP should be allowed")
}

func TestCheckIPAlreadyUsedRegistrationCodeTx_EmptyIP_Fails(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	err := db.Transaction(func(tx *gorm.DB) error {
		return CheckIPAlreadyUsedRegistrationCodeTx(tx, "")
	})
	assert.True(t, errors.Is(err, ErrRegistrationCodeIPRequired),
		"empty IP should return ErrRegistrationCodeIPRequired, got %v", err)
}

func TestConsumeForUserTx_DuplicateIP_ReturnsClearError(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	// Create a registration code
	rc := &RegistrationCode{
		Code:    "TESTCODE1",
		Name:    "Test Code",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 10,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	// First consumption with IP 172.16.0.1
	err := db.Transaction(func(tx *gorm.DB) error {
		return rc.ConsumeForUserTx(tx, 1, "172.16.0.1", "register")
	})
	require.NoError(t, err, "first consumption should succeed")

	// Second consumption with the same IP should fail
	rc2 := &RegistrationCode{}
	require.NoError(t, db.Where("code = ?", "TESTCODE1").First(rc2).Error, "reload registration code")

	err = db.Transaction(func(tx *gorm.DB) error {
		return rc2.ConsumeForUserTx(tx, 2, "172.16.0.1", "register")
	})
	assert.True(t, errors.Is(err, ErrIPAlreadyUsedRegistrationCode),
		"second consumption with same IP should return ErrIPAlreadyUsedRegistrationCode, got %v", err)
}

func TestConsumeForUserTx_DifferentIP_Succeeds(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	rc := &RegistrationCode{
		Code:    "TESTCODE2",
		Name:    "Test Code 2",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 10,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	// First consumption with IP 172.16.0.10
	err := db.Transaction(func(tx *gorm.DB) error {
		return rc.ConsumeForUserTx(tx, 1, "172.16.0.10", "register")
	})
	require.NoError(t, err, "first consumption should succeed")

	// Second consumption with a different IP should succeed
	rc2 := &RegistrationCode{}
	require.NoError(t, db.Where("code = ?", "TESTCODE2").First(rc2).Error, "reload registration code")

	err = db.Transaction(func(tx *gorm.DB) error {
		return rc2.ConsumeForUserTx(tx, 2, "172.16.0.20", "register")
	})
	assert.NoError(t, err, "consumption with different IP should succeed")
}

func TestConsumeForUserTx_EmptyIP_Fails(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	rc := &RegistrationCode{
		Code:    "TESTCODE3",
		Name:    "Test Code 3",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 10,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	err := db.Transaction(func(tx *gorm.DB) error {
		return rc.ConsumeForUserTx(tx, 1, " ", "register")
	})
	assert.True(t, errors.Is(err, ErrRegistrationCodeIPRequired),
		"empty IP should return ErrRegistrationCodeIPRequired, got %v", err)
}

func TestIsDuplicateIPError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "MySQL duplicate entry for ip",
			err:      fmt.Errorf("Error 1062: Duplicate entry '10.0.0.1' for key 'ip'"),
			expected: true,
		},
		{
			name:     "PostgreSQL unique violation for ip",
			err:      fmt.Errorf("ERROR: duplicate key value violates unique constraint \"idx_ip\" (SQLSTATE 23505)"),
			expected: true,
		},
		{
			name:     "SQLite unique constraint failed for ip",
			err:      fmt.Errorf("UNIQUE constraint failed: registration_code_usages.ip"),
			expected: true,
		},
		{
			name:     "MySQL duplicate entry for other column",
			err:      fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'code'"),
			expected: false,
		},
		{
			name:     "unrelated error",
			err:      fmt.Errorf("connection refused"),
			expected: false,
		},
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, isDuplicateIPError(tt.err))
		})
	}
}

func TestConcurrentIPRegistration_UniqueConstraintGuard(t *testing.T) {
	db := setupRegistrationCodeIPTestDB(t)

	rc := &RegistrationCode{
		Code:    "CONCURRENT1",
		Name:    "Concurrent Test",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 100,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	// Simulate two concurrent registrations from the same IP.
	// The first should succeed; the second should fail with ErrIPAlreadyUsedRegistrationCode
	// either from the explicit check or the unique constraint.
	err1 := db.Transaction(func(tx *gorm.DB) error {
		if err := CheckIPAlreadyUsedRegistrationCodeTx(tx, "203.0.113.1"); err != nil {
			return err
		}
		rc2 := &RegistrationCode{}
		if err := tx.Where("code = ?", "CONCURRENT1").First(rc2).Error; err != nil {
			return err
		}
		return rc2.ConsumeForUserTx(tx, 1, "203.0.113.1", "register")
	})
	require.NoError(t, err1, "first registration should succeed")

	err2 := db.Transaction(func(tx *gorm.DB) error {
		if err := CheckIPAlreadyUsedRegistrationCodeTx(tx, "203.0.113.1"); err != nil {
			return err
		}
		rc2 := &RegistrationCode{}
		if err := tx.Where("code = ?", "CONCURRENT1").First(rc2).Error; err != nil {
			return err
		}
		return rc2.ConsumeForUserTx(tx, 2, "203.0.113.1", "register")
	})
	assert.True(t, errors.Is(err2, ErrIPAlreadyUsedRegistrationCode),
		"second registration from same IP should fail, got %v", err2)
}

func TestSanitizeRegistrationCodeUsageDuplicateIPs_AllowsLegacySQLiteMigration(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")

	origDB := DB
	DB = db
	t.Cleanup(func() {
		DB = origDB
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})

	require.NoError(t, db.AutoMigrate(&legacyRegistrationCodeUsageWithoutUniqueIP{}))
	require.NoError(t, db.Exec(`
		INSERT INTO registration_code_usages (registration_code_id, user_id, used_at, ip, notes)
		VALUES
			(1, 10, 100, '203.0.113.10', 'first'),
			(1, 11, 101, '203.0.113.10', 'second'),
			(1, 12, 102, '203.0.113.10', ''),
			(1, 13, 103, '', 'blank first'),
			(1, 14, 104, '', 'blank second')
	`).Error)

	require.NoError(t, sanitizeRegistrationCodeUsageDuplicateIPs())
	require.NoError(t, db.AutoMigrate(&RegistrationCodeUsage{}))

	var usages []RegistrationCodeUsage
	require.NoError(t, db.Unscoped().Order("id ASC").Find(&usages).Error)
	require.Len(t, usages, 5)
	assert.Equal(t, "203.0.113.10", usages[0].IP)
	assert.Equal(t, "__legacy_duplicate_ip_2", usages[1].IP)
	assert.Equal(t, "__legacy_duplicate_ip_3", usages[2].IP)
	assert.Equal(t, "", usages[3].IP)
	assert.Equal(t, "__legacy_duplicate_ip_5", usages[4].IP)
	assert.Contains(t, usages[1].Notes, "original duplicate registration IP: 203.0.113.10")
	assert.Contains(t, usages[4].Notes, "original duplicate registration IP:")
}
