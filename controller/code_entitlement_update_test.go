package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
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

func setupCodeEntitlementUpdateTestDB(t *testing.T) func() {
	t.Helper()

	gin.SetMode(gin.TestMode)
	originalDB := model.DB
	originalLogDB := model.LOG_DB
	originalUsingSQLite := common.UsingSQLite
	originalUsingMySQL := common.UsingMySQL
	originalUsingPostgreSQL := common.UsingPostgreSQL
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false

	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db

	require.NoError(t, db.AutoMigrate(
		&model.RegistrationCode{},
		&model.SubscriptionCode{},
		&model.SubscriptionPlan{},
		&model.CodeOperationLog{},
		&model.User{},
		&model.Log{},
	))

	return func() {
		model.DB = originalDB
		model.LOG_DB = originalLogDB
		common.UsingSQLite = originalUsingSQLite
		common.UsingMySQL = originalUsingMySQL
		common.UsingPostgreSQL = originalUsingPostgreSQL
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	}
}

func TestUpdateRegistrationCodePersistsProductEntitlementFields(t *testing.T) {
	cleanup := setupCodeEntitlementUpdateTestDB(t)
	defer cleanup()

	code := &model.RegistrationCode{
		Code:       "REG-UPDATE-ENTITLEMENT",
		Name:       "old",
		Status:     common.RegistrationCodeStatusEnabled,
		ProductKey: common.ProductKeyNovel,
		PlanKey:    model.ProductPlanFree,
		MaxUses:    1,
	}
	require.NoError(t, model.DB.Create(code).Error)

	payload := map[string]any{
		"id":                code.Id,
		"name":              "updated",
		"status":            common.RegistrationCodeStatusEnabled,
		"product_key":       common.ProductKeyNovel,
		"plan_key":          model.ProductPlanPro,
		"entitlements_json": `{"max_projects":77}`,
		"max_uses":          2,
	}
	body, err := common.Marshal(payload)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/registration-code", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("id", 1)

	UpdateRegistrationCode(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)

	var updated model.RegistrationCode
	require.NoError(t, model.DB.First(&updated, code.Id).Error)
	assert.Equal(t, model.ProductPlanPro, updated.PlanKey)
	assert.Contains(t, updated.EntitlementsJSON, `"max_projects":77`)
}

func TestUpdateSubscriptionCodePersistsProductEntitlementFields(t *testing.T) {
	cleanup := setupCodeEntitlementUpdateTestDB(t)
	defer cleanup()

	plan := &model.SubscriptionPlan{
		Title:         "Test Plan",
		DurationUnit:  model.SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
		Enabled:       true,
	}
	require.NoError(t, model.DB.Create(plan).Error)

	code := &model.SubscriptionCode{
		Code:      "SUB-UPDATE-ENTITLEMENT",
		Name:      "old",
		PlanId:    plan.Id,
		Status:    common.SubscriptionCodeStatusEnabled,
		ExpiresAt: 0,
		MaxUses:   1,
		CreatedBy: 1,
	}
	require.NoError(t, model.DB.Create(code).Error)

	payload := map[string]any{
		"id":                        code.Id,
		"name":                      "updated",
		"plan_id":                   plan.Id,
		"status":                    common.SubscriptionCodeStatusEnabled,
		"product_key":               common.ProductKeyNovel,
		"product_plan_key":          model.ProductPlanCreator,
		"product_entitlements_json": `{"monthly_agent_runs":456}`,
		"max_uses":                  3,
	}
	body, err := common.Marshal(payload)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/subscription-code", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("id", 1)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(code.Id)}}

	UpdateSubscriptionCode(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)

	var updated model.SubscriptionCode
	require.NoError(t, model.DB.First(&updated, code.Id).Error)
	assert.Equal(t, common.ProductKeyNovel, updated.ProductKey)
	assert.Equal(t, model.ProductPlanCreator, updated.ProductPlanKey)
	assert.Contains(t, updated.ProductEntitlementsJSON, `"monthly_agent_runs":456`)
}
