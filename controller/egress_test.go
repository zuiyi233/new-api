package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupEgressControllerTestDB(t *testing.T) {
	t.Helper()
	originalDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.EgressNode{}))
	model.DB = db
	t.Cleanup(func() {
		model.DB = originalDB
	})
}

func newEgressCleanupContext(t *testing.T, ids []string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	body, err := common.Marshal(map[string]any{"ids": ids})
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/egress-nodes/cleanup/historical", bytes.NewReader(body))
	return ctx, recorder
}

func newEgressNodeUpdateContext(t *testing.T, id string, payload map[string]any) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	body, err := common.Marshal(payload)
	require.NoError(t, err)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = gin.Params{{Key: "id", Value: id}}
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/egress-nodes/"+id, bytes.NewReader(body))
	return ctx, recorder
}

func TestCleanupHistoricalEgressNodesDeletesOnlyHistoricalNodes(t *testing.T) {
	setupEgressControllerTestDB(t)
	now := common.GetTimestamp()
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:              "a4861368d946",
		Name:            "old container",
		Source:          model.EgressNodeSourceAutoDiscovered,
		ClusterNodeName: "a4861368d946",
		LastSeenAt:      now - model.EgressNodeHeartbeatStaleSeconds - 1,
		Enabled:         true,
	}))
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:              "161",
		Name:            "161",
		Source:          model.EgressNodeSourceAutoDiscovered,
		ClusterNodeName: "161",
		LastSeenAt:      now,
		Enabled:         true,
	}))

	ctx, recorder := newEgressCleanupContext(t, []string{"a4861368d946"})
	CleanupHistoricalEgressNodes(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var res struct {
		Success bool `json:"success"`
		Data    struct {
			Deleted int `json:"deleted"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &res))
	require.True(t, res.Success)
	require.Equal(t, 1, res.Data.Deleted)
	_, err := model.GetEgressNodeByID("a4861368d946")
	require.Error(t, err)
	_, err = model.GetEgressNodeByID("161")
	require.NoError(t, err)
}

func TestCleanupHistoricalEgressNodesDeletesUnnormalizedHistoricalNodeID(t *testing.T) {
	setupEgressControllerTestDB(t)
	now := common.GetTimestamp()
	require.NoError(t, model.DB.Create(&model.EgressNode{
		Id:              "A4861368D946",
		Name:            "old unnormalized container",
		Source:          model.EgressNodeSourceAutoDiscovered,
		ClusterNodeName: "A4861368D946",
		LastSeenAt:      now - model.EgressNodeHeartbeatStaleSeconds - 1,
		Enabled:         true,
	}).Error)

	ctx, recorder := newEgressCleanupContext(t, []string{"A4861368D946"})
	CleanupHistoricalEgressNodes(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var res struct {
		Success bool `json:"success"`
		Data    struct {
			Deleted    int      `json:"deleted"`
			DeletedIds []string `json:"deleted_ids"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &res))
	require.True(t, res.Success)
	require.Equal(t, 1, res.Data.Deleted)
	require.Equal(t, []string{"a4861368d946"}, res.Data.DeletedIds)
	_, err := model.GetEgressNodeByRawID("A4861368D946")
	require.Error(t, err)
}

func TestUpdateEgressNodePreservesProxyWhenProxyURLFieldMissing(t *testing.T) {
	setupEgressControllerTestDB(t)
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:        "tokyo",
		Name:      "Tokyo",
		Source:    model.EgressNodeSourceManual,
		ProxyUrl:  "socks5://user:pass@127.0.0.1:1080",
		Enabled:   true,
		Weight:    100,
		CreatedAt: common.GetTimestamp(),
	}))

	ctx, recorder := newEgressNodeUpdateContext(t, "tokyo", map[string]any{
		"id":      "tokyo",
		"name":    "Tokyo updated",
		"source":  model.EgressNodeSourceManual,
		"enabled": true,
		"weight":  100,
	})
	UpdateEgressNode(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var res struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &res))
	require.True(t, res.Success, res.Message)
	node, err := model.GetEgressNodeByID("tokyo")
	require.NoError(t, err)
	require.Equal(t, "Tokyo updated", node.Name)
	require.Equal(t, "socks5://user:pass@127.0.0.1:1080", node.ProxyUrl)
}

func TestCleanupHistoricalEgressNodesUsesNormalizedIDForStoredNode(t *testing.T) {
	setupEgressControllerTestDB(t)
	now := common.GetTimestamp()
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:              "A4861368D946",
		Name:            "old normalized container",
		Source:          model.EgressNodeSourceAutoDiscovered,
		ClusterNodeName: "A4861368D946",
		LastSeenAt:      now - model.EgressNodeHeartbeatStaleSeconds - 1,
		Enabled:         true,
	}))

	ctx, recorder := newEgressCleanupContext(t, []string{"A4861368D946"})
	CleanupHistoricalEgressNodes(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var res struct {
		Success bool `json:"success"`
		Data    struct {
			Deleted    int      `json:"deleted"`
			DeletedIds []string `json:"deleted_ids"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &res))
	require.True(t, res.Success)
	require.Equal(t, 1, res.Data.Deleted)
	require.Equal(t, []string{"a4861368d946"}, res.Data.DeletedIds)
	_, err := model.GetEgressNodeByID("a4861368d946")
	require.Error(t, err)
}

func TestCleanupHistoricalEgressNodesRejectsFreshStableNode(t *testing.T) {
	setupEgressControllerTestDB(t)
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:              "161",
		Name:            "161",
		Source:          model.EgressNodeSourceAutoDiscovered,
		ClusterNodeName: "161",
		LastSeenAt:      common.GetTimestamp(),
		Enabled:         true,
	}))

	ctx, recorder := newEgressCleanupContext(t, []string{"161"})
	CleanupHistoricalEgressNodes(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var res struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &res))
	require.False(t, res.Success)
	require.Contains(t, res.Message, "不是可批量清理的历史离线节点")
	_, err := model.GetEgressNodeByID("161")
	require.NoError(t, err)
}
