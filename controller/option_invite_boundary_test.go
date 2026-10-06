package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// unconfirmPaymentComplianceForTest 将支付合规状态置为未确认，并在测试
// 结束后恢复原状态（与 confirmPaymentComplianceForTest 对称）。
func unconfirmPaymentComplianceForTest(t *testing.T) {
	t.Helper()
	paymentSetting := operation_setting.GetPaymentSetting()
	originalConfirmed := paymentSetting.ComplianceConfirmed
	originalTermsVersion := paymentSetting.ComplianceTermsVersion
	t.Cleanup(func() {
		paymentSetting.ComplianceConfirmed = originalConfirmed
		paymentSetting.ComplianceTermsVersion = originalTermsVersion
	})
	paymentSetting.ComplianceConfirmed = false
	paymentSetting.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
}

func TestValidateInviteQuotaOptionRejectsInvalidValues(t *testing.T) {
	keys := []string{"QuotaForInviter", "QuotaForInvitee", "QuotaForInviterMaxCount"}
	invalidValues := []string{
		"-1",                                // 负数
		"abc",                               // 非数字
		"1.5",                               // 小数
		"1e2",                               // 科学计数法
		"",                                  // 空串
		"   ",                               // 全空白
		"12 x",                              // 混入字符
		strconv.Itoa(common.MaxQuota) + "0", // 超过 common.MaxQuota
		"2147483648",                        // int32 溢出（MaxInt32+1）
		"99999999999999999999",              // int64 溢出
	}
	for _, key := range keys {
		for _, invalid := range invalidValues {
			t.Run(key+"_"+invalid, func(t *testing.T) {
				err := validateInviteQuotaOption(key, invalid)
				require.Error(t, err)
				assert.NotErrorIs(t, err, errPaymentComplianceRequired, "解析类错误不应被误判为合规错误")
			})
		}
	}
}

func TestValidateInviteQuotaOptionAcceptsValidBounds(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	keys := []string{"QuotaForInviter", "QuotaForInvitee", "QuotaForInviterMaxCount"}
	validValues := []string{
		"0",                                 // 关闭奖励 / 不限人数
		"1",                                 // 最小正数
		" 5 ",                               // 允许首尾空白
		strconv.Itoa(common.MaxQuota),       // 等于 MaxQuota 合法
		strconv.Itoa(common.MaxQuota - 1),   // 接近上限合法
		"+" + strconv.Itoa(common.MaxQuota), // 显式正号合法
	}
	for _, key := range keys {
		for _, valid := range validValues {
			t.Run(key+"_"+valid, func(t *testing.T) {
				require.NoError(t, validateInviteQuotaOption(key, valid))
			})
		}
	}
}

func TestValidateInviteQuotaOptionPaymentComplianceGating(t *testing.T) {
	t.Run("reward keys positive require compliance", func(t *testing.T) {
		unconfirmPaymentComplianceForTest(t)
		for _, key := range []string{"QuotaForInviter", "QuotaForInvitee"} {
			err := validateInviteQuotaOption(key, "10")
			require.ErrorIs(t, err, errPaymentComplianceRequired, "%s 非零正数未确认合规必须被拦截", key)
		}
	})
	t.Run("reward keys zero does not require compliance", func(t *testing.T) {
		unconfirmPaymentComplianceForTest(t)
		for _, key := range []string{"QuotaForInviter", "QuotaForInvitee"} {
			require.NoError(t, validateInviteQuotaOption(key, "0"), "%s 置 0 关闭奖励不需要合规确认", key)
		}
	})
	t.Run("max count positive does not require compliance", func(t *testing.T) {
		unconfirmPaymentComplianceForTest(t)
		require.NoError(t, validateInviteQuotaOption("QuotaForInviterMaxCount", "10"),
			"人数上限不是奖励值，沿用现有语义不要求合规确认")
	})
	t.Run("reward amount positive passes after compliance", func(t *testing.T) {
		confirmPaymentComplianceForTest(t)
		for _, key := range []string{"QuotaForInviter", "QuotaForInvitee"} {
			require.NoError(t, validateInviteQuotaOption(key, "10"))
		}
	})
}

func TestValidateInviteQuotaOptionMaxCountErrorMessage(t *testing.T) {
	err := validateInviteQuotaOption("QuotaForInviterMaxCount", "-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "0 表示不限制")
	assert.Contains(t, err.Error(), strconv.Itoa(common.MaxQuota))
}

// setupOptionHTTPTestEnv 构建 UpdateOption 的 HTTP 测试环境：
//   - SQLite 内存库（glebarez/sqlite）迁移 Option / Log 表并接管
//     model.DB / model.LOG_DB（成功路径的审计日志写入 Log 表）；
//   - OptionMap 预置三个邀请 key（isKnownUpdateOptionKey 依赖 OptionMap
//     判定已知配置项），并保存/恢复邀请奖励运行时变量；
//   - 与 DB 相关的全局开关（UsingSQLite/RedisEnabled 等）一并保存恢复。
//
// 测试结束后全部还原。
func setupOptionHTTPTestEnv(t *testing.T) *gorm.DB {
	t.Helper()

	common.OptionMapRWMutex.Lock()
	originalOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMap["QuotaForInviter"] = "0"
	common.OptionMap["QuotaForInvitee"] = "0"
	common.OptionMap["QuotaForInviterMaxCount"] = "0"
	common.OptionMapRWMutex.Unlock()

	originalInviter := common.QuotaForInviter
	originalInvitee := common.QuotaForInvitee
	originalMaxCount := common.QuotaForInviterMaxCount

	origDB := model.DB
	origLogDB := model.LOG_DB
	origUsingSQLite := common.UsingSQLite
	origUsingMySQL := common.UsingMySQL
	origUsingPostgreSQL := common.UsingPostgreSQL
	origRedisEnabled := common.RedisEnabled

	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Log{}), "failed to migrate")

	model.DB = db
	model.LOG_DB = db

	t.Cleanup(func() {
		model.DB = origDB
		model.LOG_DB = origLogDB
		common.UsingSQLite = origUsingSQLite
		common.UsingMySQL = origUsingMySQL
		common.UsingPostgreSQL = origUsingPostgreSQL
		common.RedisEnabled = origRedisEnabled
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalOptionMap
		common.OptionMapRWMutex.Unlock()
		common.QuotaForInviter = originalInviter
		common.QuotaForInvitee = originalInvitee
		common.QuotaForInviterMaxCount = originalMaxCount
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})

	return db
}

// callUpdateOption 以真实 HTTP 请求调用 UpdateOption handler
// （gin.CreateTestContext + httptest），返回 HTTP 状态码与解析后的响应体。
func callUpdateOption(t *testing.T, body map[string]any) (int, map[string]any) {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/option/update", bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateOption(ctx)

	var resp map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &resp)
	return recorder.Code, resp
}

// loadOptionRow 读取 Option 表中指定 key 的当前值（durable truth）。
func loadOptionRow(t *testing.T, db *gorm.DB, key string) (value string, exists bool) {
	t.Helper()
	var option model.Option
	err := db.Where("key = ?", key).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false
	}
	require.NoError(t, err)
	return option.Value, true
}

// TestUpdateOptionHTTPContractRejectsInvalidInviteValue 固定 UpdateOption 的
// 传输层/业务层双层契约：发送非法邀请值（QuotaForInviter=-1）时——
//   - HTTP 200（传输层成功，success:false 表达业务失败，与 common.ApiError*
//     既有契约一致，不改 400）；
//   - body success=false、message 非空且描述非法原因；
//   - 非法值未落库、运行时与 OptionMap 保持旧值。
func TestUpdateOptionHTTPContractRejectsInvalidInviteValue(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	unconfirmPaymentComplianceForTest(t)
	require.NoError(t, model.UpdateOption("QuotaForInviter", "100"))

	code, resp := callUpdateOption(t, map[string]any{"key": "QuotaForInviter", "value": -1})

	assert.Equal(t, http.StatusOK, code, "传输层必须是 HTTP 200（业务失败用 success:false 表达）")
	success, _ := resp["success"].(bool)
	assert.False(t, success, "业务层必须失败")
	msg, _ := resp["message"].(string)
	assert.NotEmpty(t, msg, "业务失败必须带非空 message")
	assert.Contains(t, msg, "非负整数", "message 应说明非法值原因，got: %s", msg)

	value, exists := loadOptionRow(t, db, "QuotaForInviter")
	require.True(t, exists)
	assert.Equal(t, "100", value, "非法值不得写入数据库")
	assert.Equal(t, 100, common.QuotaForInviter, "非法值不得写入运行时变量")
	assert.Equal(t, "100", common.OptionMap["QuotaForInviter"], "非法值不得写入 OptionMap")
}

// TestUpdateOptionHTTPContractRequiresPaymentComplianceForPositiveReward 验证
// 未确认支付合规时，邀请奖励的非零正数被拦在业务层：HTTP 200 + success:false
// + 非空 message（i18n 合规提示），且数据库保持旧值。
func TestUpdateOptionHTTPContractRequiresPaymentComplianceForPositiveReward(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	unconfirmPaymentComplianceForTest(t)
	require.NoError(t, model.UpdateOption("QuotaForInvitee", "0"))

	code, resp := callUpdateOption(t, map[string]any{"key": "QuotaForInvitee", "value": 10})

	assert.Equal(t, http.StatusOK, code, "传输层必须是 HTTP 200")
	success, _ := resp["success"].(bool)
	assert.False(t, success, "未确认合规的非零正数必须被业务层拒绝")
	msg, _ := resp["message"].(string)
	assert.NotEmpty(t, msg, "合规提示 message 必须非空（ApiErrorI18n）")

	value, exists := loadOptionRow(t, db, "QuotaForInvitee")
	require.True(t, exists)
	assert.Equal(t, "0", value, "未确认合规不得写入正数奖励值")
	assert.Zero(t, common.QuotaForInvitee, "运行时保持旧值")
}

// TestUpdateOptionHTTPContractSuccessPathPersistsValue 验证确认合规后的合法
// 请求全链路成功：HTTP 200 + success=true，值落库并进入运行时。
func TestUpdateOptionHTTPContractSuccessPathPersistsValue(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	confirmPaymentComplianceForTest(t)
	require.NoError(t, model.UpdateOption("QuotaForInvitee", "0"))

	code, resp := callUpdateOption(t, map[string]any{"key": "QuotaForInvitee", "value": 10})

	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "确认合规后合法值必须成功，got: %v", resp)

	value, exists := loadOptionRow(t, db, "QuotaForInvitee")
	require.True(t, exists)
	assert.Equal(t, "10", value, "合法值必须落库")
	assert.Equal(t, 10, common.QuotaForInvitee, "合法值必须进入运行时变量")
	assert.Equal(t, "10", common.OptionMap["QuotaForInvitee"], "合法值必须进入 OptionMap")
}

// TestUpdateOptionHTTPContractModelRejectionStillReturns200 固定"模型层拒绝
// 后 controller 的兜底契约"：当模型层 UpdateOption 返回错误（这里关闭底层
// sql.DB 模拟数据库故障；controller 层校验通过、模型层落库失败）时，handler
// 必须走 common.ApiError 回到 HTTP 200 + success:false + 非空 message，
// 不得 panic 或返回 5xx。非法/失败路径不写审计日志，运行时保持不变。
func TestUpdateOptionHTTPContractModelRejectionStillReturns200(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	confirmPaymentComplianceForTest(t)
	require.NoError(t, model.UpdateOption("QuotaForInviter", "100"))

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close(), "setup: 关闭底层连接模拟模型层 DB 写入失败")

	code, resp := callUpdateOption(t, map[string]any{"key": "QuotaForInviter", "value": 200})

	assert.Equal(t, http.StatusOK, code, "模型层拒绝后传输层仍是 HTTP 200")
	success, _ := resp["success"].(bool)
	assert.False(t, success, "模型层拒绝必须表达为业务失败")
	msg, _ := resp["message"].(string)
	assert.NotEmpty(t, msg, "模型层错误必须透传非空 message")
	assert.Equal(t, 100, common.QuotaForInviter, "DB 故障时运行时不得被更新")
	assert.Equal(t, "100", common.OptionMap["QuotaForInviter"], "DB 故障时 OptionMap 不得被更新")
}
