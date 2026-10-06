package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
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

func setupOrderClaimTestDB(t *testing.T) func() {
	t.Helper()

	gin.SetMode(gin.TestMode)
	originalDB := model.DB
	originalLogDB := model.LOG_DB
	originalUsingSQLite := common.UsingSQLite
	originalUsingMySQL := common.UsingMySQL
	originalUsingPostgreSQL := common.UsingPostgreSQL
	originalRedisEnabled := common.RedisEnabled
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}

	model.DB = db
	model.LOG_DB = db

	if err := db.AutoMigrate(
		&model.OrderClaim{},
		&model.User{},
		&model.Log{},
	); err != nil {
		t.Fatalf("failed to migrate order claim test db: %v", err)
	}

	return func() {
		model.DB = originalDB
		model.LOG_DB = originalLogDB
		common.UsingSQLite = originalUsingSQLite
		common.UsingMySQL = originalUsingMySQL
		common.UsingPostgreSQL = originalUsingPostgreSQL
		common.RedisEnabled = originalRedisEnabled
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	}
}

func createOrderClaimTestUser(t *testing.T, db *gorm.DB) *model.User {
	t.Helper()
	user := &model.User{
		Username:    "order_claim_user",
		Password:    "Test123456!",
		DisplayName: "Order Claim Test",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("failed to create test user: %v", err)
	}
	return user
}

func TestCreateOrderClaim_ResponseExcludesSensitiveFields(t *testing.T) {
	cleanup := setupOrderClaimTestDB(t)
	defer cleanup()

	db := model.DB
	user := createOrderClaimTestUser(t, db)

	requestBody := map[string]any{
		"source_platform":   "taobao",
		"external_order_no": "TB2025010100001",
		"buyer_contact":     "test@example.com",
		"claimed_product":   "novel_pro",
		"claim_note":        "test claim note",
		"proof_images":      []string{"https://img.example.com/1.jpg"},
	}
	payload, err := common.Marshal(requestBody)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/order_claim", bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("id", user.Id)

	CreateOrderClaim(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)

	var response map[string]any
	err = json.Unmarshal(recorder.Body.Bytes(), &response)
	require.NoError(t, err)

	data, ok := response["data"].(map[string]any)
	require.True(t, ok, "response should contain data object")

	claim, ok := data["claim"].(map[string]any)
	require.True(t, ok, "data should contain claim object")

	sensitiveKeys := []string{
		"buyer_contact",
		"proof_images",
		"reviewer_id",
		"granted_code",
		"granted_redemption_id",
		"granted_registration_code_id",
		"granted_subscription_code_id",
		"granted_subscription_id",
		"granted_quota",
		"granted_plan_id",
		"granted_product_key",
		"review_note",
		"reviewed_at",
	}
	for _, key := range sensitiveKeys {
		_, exists := claim[key]
		assert.False(t, exists, "claim should NOT contain sensitive key: %s", key)
	}

	expectedSafeKeys := []string{
		"id",
		"source_platform",
		"external_order_no",
		"claimed_product",
		"claim_note",
		"claim_status",
		"grant_type",
		"created_at",
	}
	for _, key := range expectedSafeKeys {
		_, exists := claim[key]
		assert.True(t, exists, "claim should contain safe key: %s", key)
	}
}

func TestCreateOrderClaim_ResponseHasClaimIdAndStatus(t *testing.T) {
	cleanup := setupOrderClaimTestDB(t)
	defer cleanup()

	db := model.DB
	user := createOrderClaimTestUser(t, db)

	requestBody := map[string]any{
		"source_platform":   "jd",
		"external_order_no": "JD2025010200002",
		"buyer_contact":     "user@example.com",
		"claimed_product":   "novel_basic",
		"claim_note":        "another claim",
		"proof_images":      []string{},
	}
	payload, err := common.Marshal(requestBody)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/order_claim", bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("id", user.Id)

	CreateOrderClaim(ctx)

	assert.Equal(t, http.StatusOK, recorder.Code)

	var response map[string]any
	err = json.Unmarshal(recorder.Body.Bytes(), &response)
	require.NoError(t, err)

	data, ok := response["data"].(map[string]any)
	require.True(t, ok, "response should contain data object")

	claimId, exists := data["claim_id"]
	assert.True(t, exists, "data should contain claim_id")
	assert.NotNil(t, claimId, "claim_id should not be nil")

	claimIdFloat, ok := claimId.(float64)
	assert.True(t, ok, "claim_id should be a number")
	assert.Greater(t, claimIdFloat, float64(0), "claim_id should be positive")

	status, exists := data["status"]
	assert.True(t, exists, "data should contain status")
	assert.NotNil(t, status, "status should not be nil")

	statusStr, ok := status.(string)
	assert.True(t, ok, "status should be a string")
	assert.Equal(t, "pending_review", statusStr, "status should be pending_review for new claim")
}
