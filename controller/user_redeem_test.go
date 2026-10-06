package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTopUpControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	gin.SetMode(gin.TestMode)
	originalDB := model.DB
	originalUsingSQLite := common.UsingSQLite
	originalUsingMySQL := common.UsingMySQL
	originalUsingPostgreSQL := common.UsingPostgreSQL
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db

	t.Cleanup(func() {
		model.DB = originalDB
		common.UsingSQLite = originalUsingSQLite
		common.UsingMySQL = originalUsingMySQL
		common.UsingPostgreSQL = originalUsingPostgreSQL
		sqlDB, sqlErr := db.DB()
		if sqlErr == nil {
			_ = sqlDB.Close()
		}
	})

	require.NoError(t, db.AutoMigrate(&model.Redemption{}))
	return db
}

// TestTopUpRedeemFailureReturnsGenericMessage asserts the official
// 1e11dfc semantic: every redeem failure answers with the uniform i18n
// message and never leaks the internal reason to the client.
func TestTopUpRedeemFailureReturnsGenericMessage(t *testing.T) {
	setupTopUpControllerTestDB(t)
	confirmPaymentComplianceForTest(t)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(
		http.MethodPost,
		"/api/user/topup",
		strings.NewReader(`{"key":"UNKNOWN-REDEEM-KEY-12345"}`),
	)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", 424242)

	TopUp(c)

	var body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	require.False(t, body.Success)
	require.Equal(t, i18n.MsgRedeemFailed, body.Message)
	require.NotContains(t, body.Message, "无效的兑换码")
	require.NotContains(t, body.Message, "兑换码")
}

// TestRedeemFailureSentinelContract asserts the local sentinel contract used
// by the TopUp branch: model.Redeem reports every business failure through
// ErrRedeemFailed, so errors.Is keeps working regardless of the internal
// reason (invalid, used, expired, quota overflow, ...).
func TestRedeemFailureSentinelContract(t *testing.T) {
	setupTopUpControllerTestDB(t)

	_, err := model.Redeem("UNKNOWN-REDEEM-KEY-12345", 424242)
	require.Error(t, err)
	require.True(t, errors.Is(err, model.ErrRedeemFailed))
}
