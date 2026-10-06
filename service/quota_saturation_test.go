package service

import (
	"context"
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCalcOpenRouterCacheCreateTokensSaturatesProviderCost(t *testing.T) {
	priceData := types.PriceData{
		ModelRatio:         common.QuotaPerUnit,
		CacheRatio:         0.5,
		CacheCreationRatio: 2,
	}

	t.Run("overflow is capped at quota boundary", func(t *testing.T) {
		got := CalcOpenRouterCacheCreateTokens(dto.Usage{Cost: math.Inf(1)}, priceData)
		assert.Equal(t, common.MaxQuota, got)
	})

	t.Run("negative estimate is treated as no cache creation", func(t *testing.T) {
		got := CalcOpenRouterCacheCreateTokens(dto.Usage{Cost: -1.0}, priceData)
		assert.Equal(t, 0, got)
	})
}

func TestAttachQuotaSaturationNestsUnderAdminInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(nil)

	relayInfo := &relaycommon.RelayInfo{
		UserId:          7,
		OriginModelName: "gpt-image-1",
		QuotaClamp: &common.QuotaClamp{
			Op:       "QuotaFromDecimal",
			Kind:     common.QuotaClampOverflow,
			Original: 1.8e19,
			Clamped:  common.MaxQuota,
		},
	}

	other := model.NewLogOther()
	other.SetPublic("model_price", 0.004)
	attachQuotaSaturation(ctx, relayInfo, other)

	snapshot := other.Snapshot()
	adminInfo, ok := snapshot["admin_info"].(map[string]any)
	require.True(t, ok)
	saturation, ok := adminInfo["quota_saturation"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "QuotaFromDecimal", saturation["op"])
	assert.Equal(t, common.QuotaClampOverflow, saturation["kind"])
	assert.Equal(t, common.MaxQuota, saturation["clamped"])
}

func TestAttachQuotaSaturationPreservesExistingAdminInfo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(nil)

	relayInfo := &relaycommon.RelayInfo{
		QuotaClamp: &common.QuotaClamp{Op: "QuotaFromFloat", Kind: common.QuotaClampUnderflow, Clamped: common.MinQuota},
	}
	other := model.NewLogOther()
	other.SetAdmin("admin_username", "root")

	attachQuotaSaturation(ctx, relayInfo, other)

	snapshot := other.Snapshot()
	adminInfo := snapshot["admin_info"].(map[string]any)
	assert.Equal(t, "root", adminInfo["admin_username"])
	assert.NotNil(t, adminInfo["quota_saturation"])
}

func TestRecalculateTaskQuotaRecordsQuotaSaturation(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 15, 15, 15
	const initQuota, preConsumed = common.MaxQuota + 1000, 2000
	const tokenRemain = common.MaxQuota + 1000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-recalc-clamp", tokenRemain)
	seedChannel(t, channelID)
	// 结算 delta 近 MaxQuota 时，有限令牌无法同时满足补扣守卫
	// remain_quota >= amount 与 remain_quota <= MaxQuota-amount；改用
	// unlimited 令牌（token 差额可正常结算），测试聚焦饱和信息的落账。
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenID).Updates(map[string]any{
		"unlimited_quota": true,
		"remain_quota":    0,
		"used_quota":      0,
	}).Error)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	clamp := &common.QuotaClamp{
		Op:       "QuotaFromFloat",
		Kind:     common.QuotaClampOverflow,
		Original: 1.8e19,
		Clamped:  common.MaxQuota,
	}

	RecalculateTaskQuota(ctx, task, common.MaxQuota, "saturation adjustment", clamp)

	log := getLastLog(t)
	require.NotNil(t, log)
	other, err := common.StrToMap(log.Other)
	require.NoError(t, err)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	saturation, ok := adminInfo["quota_saturation"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "QuotaFromFloat", saturation["op"])
	assert.Equal(t, common.QuotaClampOverflow, saturation["kind"])
	assert.EqualValues(t, common.MaxQuota, saturation["clamped"])
}
