package controller

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func loadUserByUsername(t *testing.T, db *gorm.DB, username string) *model.User {
	t.Helper()
	var user model.User
	require.NoError(t, db.Unscoped().Where("username = ?", username).First(&user).Error, "user %q must exist", username)
	return &user
}

// TestRegisterWithoutAffCodeCreatesNoInviter: a registration with no aff_code
// succeeds and creates a user with no inviter.
func TestRegisterWithoutAffCodeCreatesNoInviter(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	code, resp := callRegister(t, "10.0.0.1", map[string]any{
		"username": "noaff_user",
		"password": "Password1!",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "registration without aff code must succeed, got: %v", resp)

	user := loadUserByUsername(t, db, "noaff_user")
	assert.Equal(t, 0, user.InviterId, "no aff code must not attach an inviter")
}

// TestRegisterWhitespaceAffCodeCreatesNoInviter: a whitespace-only aff_code is
// the same as no aff code — no database lookup, no inviter, registration ok.
func TestRegisterWhitespaceAffCodeCreatesNoInviter(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	code, resp := callRegister(t, "10.0.0.2", map[string]any{
		"username": "blankaff_user",
		"password": "Password1!",
		"aff_code": "   ",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "registration with whitespace aff code must succeed, got: %v", resp)

	user := loadUserByUsername(t, db, "blankaff_user")
	assert.Equal(t, 0, user.InviterId, "whitespace aff code must not attach an inviter")
}

// TestRegisterUnknownAffCodeCreatesNoInviter: an unknown aff code must not fail
// the registration; the user is created without an inviter and without rewards.
func TestRegisterUnknownAffCodeCreatesNoInviter(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	code, resp := callRegister(t, "10.0.0.3", map[string]any{
		"username": "unknownaff_user",
		"password": "Password1!",
		"aff_code": "NOPE99",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "registration with unknown aff code must succeed, got: %v", resp)

	user := loadUserByUsername(t, db, "unknownaff_user")
	assert.Equal(t, 0, user.InviterId, "unknown aff code must not attach an inviter")
}

// TestRegisterValidAffCodeLinksInviterAndRewards: a valid aff code attaches the
// inviter and records the invitation (inviter aff_count) end to end through the
// HTTP registration path.
func TestRegisterValidAffCodeLinksInviterAndRewards(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	inviter := &model.User{
		Username:    "validaff_inviter",
		Password:    "password123",
		DisplayName: "validaff_inviter",
		AffCode:     "RGA1",
	}
	require.NoError(t, db.Create(inviter).Error, "setup: create inviter")

	code, resp := callRegister(t, "10.0.0.4", map[string]any{
		"username": "validaff_user",
		"password": "Password1!",
		"aff_code": "RGA1",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "registration with valid aff code must succeed, got: %v", resp)

	user := loadUserByUsername(t, db, "validaff_user")
	assert.Equal(t, inviter.Id, user.InviterId, "valid aff code must attach the inviter")

	var inviterAfter model.User
	require.NoError(t, db.First(&inviterAfter, inviter.Id).Error)
	assert.Equal(t, 1, inviterAfter.AffCount, "invitation must be recorded on the inviter")
}

// TestRegisterWithAffCodeLookupDBFailureAborts: when the database fails during
// registration (here: the underlying connection is closed, so the aff code
// lookup cannot complete), the registration must fail and no user may be
// created — a database failure must never degrade into a silent no-inviter
// registration. A second connection to the same shared-cache sqlite database
// proves no user row appeared.
func TestRegisterWithAffCodeLookupDBFailureAborts(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	inviter := &model.User{
		Username:    "dbfail_inviter",
		Password:    "password123",
		DisplayName: "dbfail_inviter",
		AffCode:     "DBF1",
	}
	require.NoError(t, db.Create(inviter).Error, "setup: create inviter")

	// Open a keepalive connection to the same shared-cache in-memory database
	// so we can inspect its state after the primary connection is closed.
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	reader, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err, "setup: open keepalive connection")
	readerDB, err := reader.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = readerDB.Close() })

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close(), "setup: close primary connection to simulate database failure")

	_, resp := callRegister(t, "10.0.0.5", map[string]any{
		"username": "dbfail_user",
		"password": "Password1!",
		"aff_code": "DBF1",
	})
	success, _ := resp["success"].(bool)
	assert.False(t, success, "registration must fail when the database is down, got: %v", resp)

	var count int64
	require.NoError(t, reader.Model(&model.User{}).Unscoped().Where("username = ?", "dbfail_user").Count(&count).Error)
	assert.Equal(t, int64(0), count, "no user may be created when the database failed during registration")

	var inviterAfter model.User
	require.NoError(t, reader.First(&inviterAfter, inviter.Id).Error)
	assert.Equal(t, 0, inviterAfter.AffCount, "no invitation may be recorded when the database failed")
}
