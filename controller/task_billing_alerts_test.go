package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTaskBillingAlertsTestDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	common.UsingSQLite = true
	common.RedisEnabled = false
	db, err := gorm.Open(sqlite.Open("file:task_alerts_"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.Task{}))
}

func TestGetTaskBillingSettleAlerts_Abandoned(t *testing.T) {
	setupTaskBillingAlertsTestDB(t)
	now := time.Now().Unix()
	task := &model.Task{
		TaskID:    "task_abandoned_1",
		UserId:    7,
		CreatedAt: now,
		Status:    model.TaskStatusSuccess,
		Quota:     100,
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleAbandoned,
			BillingPreConsumed:    100,
			BillingSettleQuota:    100,
			BillingSettleAttempts: 12,
			BillingSettleLastErr:  "token key unavailable",
		},
	}
	require.NoError(t, task.Insert())

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/task/billing-settle-alerts/?status=abandoned&page=1&page_size=20", nil)
	GetTaskBillingSettleAlerts(c)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items          []taskBillingSettleAlertDTO `json:"items"`
			AbandonedCount int                         `json:"abandoned_count"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Len(t, resp.Data.Items, 1)
	assert.Equal(t, "task_abandoned_1", resp.Data.Items[0].TaskID)
	assert.Equal(t, model.TaskBillingSettleAbandoned, resp.Data.Items[0].BillingSettleStatus)
	assert.GreaterOrEqual(t, resp.Data.AbandonedCount, 1)
}

func TestGetTaskBillingSettleAlerts_IncludesFinalizingInPending(t *testing.T) {
	setupTaskBillingAlertsTestDB(t)
	now := time.Now().Unix()
	task := &model.Task{
		TaskID:    "task_finalizing_alert_1",
		UserId:    8,
		CreatedAt: now,
		Status:    model.TaskStatusSubmitted,
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus: model.TaskBillingSettleFinalizing,
			BillingSettleNextAt: now - 1,
		},
	}
	require.NoError(t, task.Insert())

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/task/billing-settle-alerts/?status=pending&page=1&page_size=20", nil)
	GetTaskBillingSettleAlerts(c)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items        []taskBillingSettleAlertDTO `json:"items"`
			PendingCount int                         `json:"pending_count"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Len(t, resp.Data.Items, 1)
	assert.Equal(t, "task_finalizing_alert_1", resp.Data.Items[0].TaskID)
	assert.Equal(t, model.TaskBillingSettleFinalizing, resp.Data.Items[0].BillingSettleStatus)
	assert.Equal(t, 1, resp.Data.PendingCount)
}

func TestAckTaskBillingSettleAlert(t *testing.T) {
	setupTaskBillingAlertsTestDB(t)
	task := &model.Task{
		TaskID:    "task_ack_1",
		UserId:    1,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleAbandoned,
			BillingFundingApplied: true,
			BillingTokenApplied:   true,
			BillingConsumeState:   model.TaskBillingConsumeStateRecorded,
			BillingLogRecorded:    true,
			BillingUsageRecorded:  true,
		},
	}
	require.NoError(t, task.Insert())

	var stored model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_ack_1").First(&stored).Error)

	body, err := common.Marshal(map[string]string{"note": "reconciled"})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	idStr := strconv.FormatInt(stored.ID, 10)
	c.Params = gin.Params{{Key: "id", Value: idStr}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/task/billing-settle-alerts/"+idStr+"/ack", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	AckTaskBillingSettleAlert(c)

	require.Equal(t, http.StatusOK, w.Code)
	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_ack_1").First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleDone, got.PrivateData.BillingSettleStatus)
	assert.Contains(t, got.PrivateData.BillingSettleLastErr, "acked")
}

func TestAckTaskBillingSettleAlert_DoesNotForceFinalizeOpenSettlement(t *testing.T) {
	setupTaskBillingAlertsTestDB(t)
	task := &model.Task{
		TaskID:    "task_ack_finalizing_1",
		UserId:    1,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleFinalizing,
			BillingFundingApplied: true,
			BillingTokenApplied:   true,
			BillingLogRecorded:    false,
			BillingUsageRecorded:  false,
		},
	}
	require.NoError(t, task.Insert())

	var stored model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&stored).Error)
	idStr := strconv.FormatInt(stored.ID, 10)
	body, err := common.Marshal(map[string]interface{}{
		"force": true,
		"note":  "manual reconcile",
	})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: idStr}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/task/billing-settle-alerts/"+idStr+"/ack", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	AckTaskBillingSettleAlert(c)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Contains(t, resp.Message, "only abandoned")

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleFinalizing, got.PrivateData.BillingSettleStatus)
	assert.False(t, got.PrivateData.BillingLogRecorded)
	assert.False(t, got.PrivateData.BillingUsageRecorded)
}

func TestAckTaskBillingSettleAlert_RejectsAbandonedWithoutVisibleAccounting(t *testing.T) {
	setupTaskBillingAlertsTestDB(t)
	task := &model.Task{
		TaskID:    "task_ack_abandoned_incomplete",
		UserId:    1,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleAbandoned,
			BillingFundingApplied: true,
			BillingTokenApplied:   true,
			BillingConsumeState:   model.TaskBillingConsumeStateRecorded,
			BillingLogRecorded:    false,
			BillingUsageRecorded:  false,
		},
	}
	require.NoError(t, task.Insert())

	var stored model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&stored).Error)
	idStr := strconv.FormatInt(stored.ID, 10)
	body, err := common.Marshal(map[string]interface{}{"force": true})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: idStr}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/task/billing-settle-alerts/"+idStr+"/ack", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	AckTaskBillingSettleAlert(c)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Contains(t, resp.Message, "billing log receipt is incomplete")

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleAbandoned, got.PrivateData.BillingSettleStatus)
}
