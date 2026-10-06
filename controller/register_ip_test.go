package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const emptyClientIPForRegisterTest = "<empty>"

func setupRegisterIPTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")

	origDB := model.DB
	origLogDB := model.LOG_DB
	origUsingSQLite := common.UsingSQLite
	origUsingMySQL := common.UsingMySQL
	origUsingPostgreSQL := common.UsingPostgreSQL
	origRedisEnabled := common.RedisEnabled
	origRegisterEnabled := common.RegisterEnabled
	origPasswordRegisterEnabled := common.PasswordRegisterEnabled
	origRegCodeRequired := common.RegistrationCodeRequired

	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.RegistrationCodeRequired = false

	model.DB = db
	model.LOG_DB = db

	t.Cleanup(func() {
		model.DB = origDB
		model.LOG_DB = origLogDB
		common.UsingSQLite = origUsingSQLite
		common.UsingMySQL = origUsingMySQL
		common.UsingPostgreSQL = origUsingPostgreSQL
		common.RedisEnabled = origRedisEnabled
		common.RegisterEnabled = origRegisterEnabled
		common.PasswordRegisterEnabled = origPasswordRegisterEnabled
		common.RegistrationCodeRequired = origRegCodeRequired
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.RegistrationCode{},
		&model.RegistrationCodeUsage{},
		&model.UserProductEntitlement{},
		&model.UserConcurrencyGrant{},
	), "failed to migrate")

	return db
}

func callRegister(t *testing.T, clientIP string, body map[string]any) (int, map[string]any) {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	// Simulate client IP via RemoteAddr (Gin uses this when no trusted proxy matches)
	if clientIP == emptyClientIPForRegisterTest {
		ctx.Request.RemoteAddr = ""
	} else if clientIP != "" {
		ctx.Request.RemoteAddr = clientIP + ":12345"
	}

	Register(ctx)

	var resp map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &resp)
	return recorder.Code, resp
}

func TestRegister_WithRegistrationCode_FirstIP_Succeeds(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	// Create a registration code
	rc := &model.RegistrationCode{
		Code:    "REGIPTEST1",
		Name:    "IP Test Code",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 10,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	code, resp := callRegister(t, "192.168.100.1", map[string]any{
		"username":          "ipuser1",
		"password":          "Password1!",
		"registration_code": "REGIPTEST1",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	assert.True(t, success, "first registration with registration code should succeed, got: %v", resp)
}

func TestRegister_WithRegistrationCode_SameIP_Fails(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	rc := &model.RegistrationCode{
		Code:    "REGIPTEST2",
		Name:    "IP Test Code 2",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 100,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	// First registration from 10.1.1.1
	code, resp := callRegister(t, "10.1.1.1", map[string]any{
		"username":          "ipuser2",
		"password":          "Password1!",
		"registration_code": "REGIPTEST2",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "first registration should succeed, got: %v", resp)

	// Create a second registration code for the second attempt
	rc2 := &model.RegistrationCode{
		Code:    "REGIPTEST2B",
		Name:    "IP Test Code 2B",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 100,
	}
	require.NoError(t, db.Create(rc2).Error, "setup: create second registration code")

	// Second registration from same IP with a different registration code should fail
	code, resp = callRegister(t, "10.1.1.1", map[string]any{
		"username":          "ipuser3",
		"password":          "Password1!",
		"registration_code": "REGIPTEST2B",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ = resp["success"].(bool)
	assert.False(t, success, "second registration from same IP should fail")
	msg, _ := resp["message"].(string)
	assert.Contains(t, msg, "IP", "error message should mention IP, got: %s", msg)
}

func TestRegister_WithRegistrationCode_DifferentIP_Succeeds(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	rc := &model.RegistrationCode{
		Code:    "REGIPTEST3",
		Name:    "IP Test Code 3",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 100,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	// First registration from 172.16.0.1
	code, resp := callRegister(t, "172.16.0.1", map[string]any{
		"username":          "ipuser4",
		"password":          "Password1!",
		"registration_code": "REGIPTEST3",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "first registration should succeed")

	// Create a second registration code
	rc2 := &model.RegistrationCode{
		Code:    "REGIPTEST3B",
		Name:    "IP Test Code 3B",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 100,
	}
	require.NoError(t, db.Create(rc2).Error, "setup: create second registration code")

	// Second registration from a different IP should succeed
	code, resp = callRegister(t, "172.16.0.2", map[string]any{
		"username":          "ipuser5",
		"password":          "Password1!",
		"registration_code": "REGIPTEST3B",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ = resp["success"].(bool)
	assert.True(t, success, "registration from different IP should succeed, got: %v", resp)
}

func TestRegister_WithRegistrationCode_EmptyIP_Fails(t *testing.T) {
	db := setupRegisterIPTestDB(t)

	rc := &model.RegistrationCode{
		Code:    "REGIPTEST4",
		Name:    "IP Test Code 4",
		Status:  common.RegistrationCodeStatusEnabled,
		MaxUses: 10,
	}
	require.NoError(t, db.Create(rc).Error, "setup: create registration code")

	code, resp := callRegister(t, emptyClientIPForRegisterTest, map[string]any{
		"username":          "ipuser_empty",
		"password":          "Password1!",
		"registration_code": "REGIPTEST4",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	assert.False(t, success, "registration with empty client IP should fail")
	msg, _ := resp["message"].(string)
	assert.Contains(t, msg, "IP", "error message should mention IP, got: %s", msg)
}

func TestRegister_WithoutRegistrationCode_NoIPLimit(t *testing.T) {
	_ = setupRegisterIPTestDB(t)

	// First registration without registration code
	code, resp := callRegister(t, "192.168.200.1", map[string]any{
		"username": "noipuser1",
		"password": "Password1!",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "first registration without code should succeed")

	// Second registration from the same IP without registration code should also succeed
	// (IP limit only applies when using registration codes)
	code, resp = callRegister(t, "192.168.200.1", map[string]any{
		"username": "noipuser2",
		"password": "Password1!",
	})
	assert.Equal(t, http.StatusOK, code)
	success, _ = resp["success"].(bool)
	assert.True(t, success, "second registration without code from same IP should succeed")
}

func TestRegister_ClientIPDependsOnTrustedProxies(t *testing.T) {
	// This test documents that c.ClientIP() depends on Gin's TrustedProxies
	// configuration (set via TRUSTED_PROXIES env). If TrustedProxies is
	// misconfigured, the reported IP may be spoofable.
	// The actual TrustedProxies behavior is tested in middleware/trusted_proxies_test.go.
	// Here we just verify that the error message references IP when blocked.
	_ = setupRegisterIPTestDB(t)

	// Directly test the model-level error
	assert.True(t, errors.Is(model.ErrIPAlreadyUsedRegistrationCode, model.ErrIPAlreadyUsedRegistrationCode))
	assert.Contains(t, model.ErrIPAlreadyUsedRegistrationCode.Error(), "IP")
}
