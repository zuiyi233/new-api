package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 契约背景：二开新增的写白名单（isKnownUpdateOptionKey）只放行 OptionMap 中
// 已存在的 key。HeaderNavModules / SidebarModulesAdmin /
// model_deployment.ionet.* 由前端设置页经通用 UpdateOption API 首次创建，
// 不在 GlobalConfig 注册表里——必须在 InitOptionMap 中播种，否则全新库上
// 首击保存会被「未知配置项」拒绝且永远无法通过该 API 建行（鸡生蛋死循环）。

// frontendWritableJSONOptionKeys 固定必须播种的前端直写 key 与启动种子值。
var frontendWritableJSONOptionKeys = map[string]string{
	"HeaderNavModules":               "",
	"SidebarModulesAdmin":            "",
	"model_deployment.ionet.enabled": "false",
	"model_deployment.ionet.api_key": "",
	"LinuxDOClientId":                "",
	"LinuxDOClientSecret":            "",
	"LinuxDOMinimumTrustLevel":       "0",
}

// TestUpdateOptionHTTPContractRejectsUnknownKeyDocumentedRegression 复现
// 2026-09-12 线上缺陷：未播种 key 在全新库上的首击保存被白名单拒绝
// （HTTP 200 + success:false +「未知配置项」），库中不落行。
func TestUpdateOptionHTTPContractRejectsUnknownKeyDocumentedRegression(t *testing.T) {
	setupOptionHTTPTestEnv(t) // OptionMap 仅含邀请 key，模拟未播种状态

	code, resp := callUpdateOption(t, map[string]any{"key": "SidebarModulesAdmin", "value": "{}"})

	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	assert.False(t, success, "未播种 key 必须被白名单拒绝")
	msg, _ := resp["message"].(string)
	assert.Contains(t, msg, "未知配置项")
}

// TestInitOptionMapSeedsFrontendWritableJSONOptionKeys 验证启动播种：真实
// InitOptionMap 之后，全部前端直写 key（含 LinuxDO 三键）必须存在于
// OptionMap，使写白名单放行全新库上的首次保存。
func TestInitOptionMapSeedsFrontendWritableJSONOptionKeys(t *testing.T) {
	setupOptionHTTPTestEnv(t)
	common.RegisterSMTPUsageStatsPersistor(nil)
	t.Cleanup(func() { common.RegisterSMTPUsageStatsPersistor(nil) })

	model.InitOptionMap()

	for key, seed := range frontendWritableJSONOptionKeys {
		common.OptionMapRWMutex.RLock()
		value, ok := common.OptionMap[key]
		common.OptionMapRWMutex.RUnlock()
		require.True(t, ok, "InitOptionMap 必须播种 %s", key)
		assert.Equal(t, seed, value, "key %s 的种子值语义必须与未设置一致", key)
	}
}

// TestUpdateOptionHTTPContractFreshInstallFirstSave 固定修复后的端到端契约：
// 完成启动（InitOptionMap 播种）后，前端直写 key 的首击保存必须成功——
// HTTP 200 + success:true，值落库并进入 OptionMap。
func TestUpdateOptionHTTPContractFreshInstallFirstSave(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	common.RegisterSMTPUsageStatsPersistor(nil)
	t.Cleanup(func() { common.RegisterSMTPUsageStatsPersistor(nil) })
	model.InitOptionMap()

	firstSaveValues := map[string]string{
		"HeaderNavModules":               `{"home":true}`,
		"SidebarModulesAdmin":            `{"chat":true}`,
		"model_deployment.ionet.enabled": "true",
		"model_deployment.ionet.api_key": "io-v1-test-key",
		"LinuxDOClientId":                "io-cli-test",
		"LinuxDOClientSecret":            "io-secret-test",
		// 非默认值首击写入才有区分度：种子为 "0"，保存后必须原样为 "1"。
		"LinuxDOMinimumTrustLevel": "1",
	}
	for key, value := range firstSaveValues {
		t.Run(key, func(t *testing.T) {
			code, resp := callUpdateOption(t, map[string]any{"key": key, "value": value})

			assert.Equal(t, http.StatusOK, code)
			success, _ := resp["success"].(bool)
			require.True(t, success, "播种后的首击保存必须成功，got: %v", resp)

			rowValue, exists := loadOptionRow(t, db, key)
			require.True(t, exists, "首击保存必须建行")
			assert.Equal(t, value, rowValue, "首击保存的值必须原样落库")

			common.OptionMapRWMutex.RLock()
			mapValue := common.OptionMap[key]
			common.OptionMapRWMutex.RUnlock()
			assert.Equal(t, value, mapValue, "首击保存的值必须进入 OptionMap")
		})
	}
}

// TestUpdateOptionHTTPContractRejectsMalformedChatsJSON 验证 Chats 的写库前
// JSON 预校验：坏 JSON 返回 HTTP 200 + success:false + 明确 message，且不落库
// （坏值报错但不产生 DB 行，杜绝"报错但已落库"）。
func TestUpdateOptionHTTPContractRejectsMalformedChatsJSON(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	common.OptionMapRWMutex.Lock()
	common.OptionMap["Chats"] = `[{"AionUI":"aionui://provider/add"}]`
	common.OptionMapRWMutex.Unlock()

	code, resp := callUpdateOption(t, map[string]any{"key": "Chats", "value": "not-json"})

	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	assert.False(t, success, "坏 JSON 必须被预校验拒绝")
	msg, _ := resp["message"].(string)
	assert.Contains(t, msg, "JSON", "message 应说明 JSON 格式错误，got: %s", msg)

	_, exists := loadOptionRow(t, db, "Chats")
	assert.False(t, exists, "坏 JSON 不得落库")
}

// TestUpdateOptionHTTPContractRejectsMalformedAutoGroupsJSON 验证 AutoGroups
// 的写库前 JSON 预校验（与 Chats 对称）：坏 JSON 拒绝且不落库。
func TestUpdateOptionHTTPContractRejectsMalformedAutoGroupsJSON(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	common.OptionMapRWMutex.Lock()
	common.OptionMap["AutoGroups"] = `["default"]`
	common.OptionMapRWMutex.Unlock()

	code, resp := callUpdateOption(t, map[string]any{"key": "AutoGroups", "value": `["unclosed`})

	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	assert.False(t, success, "坏 JSON 必须被预校验拒绝")
	msg, _ := resp["message"].(string)
	assert.Contains(t, msg, "JSON", "message 应说明 JSON 格式错误，got: %s", msg)

	_, exists := loadOptionRow(t, db, "AutoGroups")
	assert.False(t, exists, "坏 JSON 不得落库")
}

// TestUpdateOptionHTTPContractRejectsInvalidCheckinAmount 验证签到金额换算
// 的拒绝契约：NaN/±Inf/负值经 convertCheckinOptionValueToStorage 返回格式
// 错误 → HTTP 200 + success:false，且不落库。0 值保持合法（转 "0" 落库）。
func TestUpdateOptionHTTPContractRejectsInvalidCheckinAmount(t *testing.T) {
	db := setupOptionHTTPTestEnv(t)
	common.OptionMapRWMutex.Lock()
	common.OptionMap["checkin_setting.min_quota"] = "0"
	common.OptionMapRWMutex.Unlock()

	invalid := []string{"NaN", "+Inf", "-Inf", "Inf", "-1", "-0.5"}
	for _, value := range invalid {
		t.Run(value, func(t *testing.T) {
			code, resp := callUpdateOption(t, map[string]any{"key": "checkin_setting.min_quota", "value": value})

			assert.Equal(t, http.StatusOK, code)
			success, _ := resp["success"].(bool)
			assert.False(t, success, "非法金额 %q 必须被拒绝，got: %v", value, resp)
			msg, _ := resp["message"].(string)
			assert.Contains(t, msg, "格式错误", "非法金额 message 应说明格式错误，got: %s", msg)

			_, exists := loadOptionRow(t, db, "checkin_setting.min_quota")
			assert.False(t, exists, "非法金额 %q 不得落库", value)
		})
	}

	code, resp := callUpdateOption(t, map[string]any{"key": "checkin_setting.min_quota", "value": "0"})
	assert.Equal(t, http.StatusOK, code)
	success, _ := resp["success"].(bool)
	require.True(t, success, "0 值必须保持合法，got: %v", resp)
	rowValue, exists := loadOptionRow(t, db, "checkin_setting.min_quota")
	require.True(t, exists, "0 值必须落库")
	assert.Equal(t, "0", rowValue, "0 值转 storage 后为 \"0\"")
}
