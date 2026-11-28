package model

import (
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupInviteQuotaOptionMapTest 初始化 common.OptionMap（updateOptionMap
// 会写入它，nil map 会 panic），并保存/恢复邀请奖励相关的全局运行时变量。
func setupInviteQuotaOptionMapTest(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	originalOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()

	originalInviter := common.QuotaForInviter
	originalInvitee := common.QuotaForInvitee
	originalMaxCount := common.QuotaForInviterMaxCount

	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalOptionMap
		common.OptionMapRWMutex.Unlock()
		common.QuotaForInviter = originalInviter
		common.QuotaForInvitee = originalInvitee
		common.QuotaForInviterMaxCount = originalMaxCount
	})
}

// updateOptionMap 是加载路径的核心：LoadOptionsFromDatabase（DB 启动加载）
// 与 UpdateOption / UpdateOptionsBulk（运行时更新）都会逐条调用它，因此
// 直接调用 updateOptionMap 等价于测试加载路径的 fail-closed 语义。

func TestUpdateOptionMapInviteQuotaKeepsPreviousValueOnInvalid(t *testing.T) {
	setupInviteQuotaOptionMapTest(t)

	cases := []struct {
		name         string
		key          string
		previous     int
		invalidValue string
	}{
		{name: "inviter negative", key: "QuotaForInviter", previous: 100, invalidValue: "-1"},
		{name: "inviter non-numeric", key: "QuotaForInviter", previous: 100, invalidValue: "abc"},
		{name: "inviter decimal", key: "QuotaForInviter", previous: 100, invalidValue: "2.5"},
		{name: "inviter int32 overflow", key: "QuotaForInviter", previous: 100, invalidValue: "2147483648"},
		{name: "inviter int64 overflow", key: "QuotaForInviter", previous: 100, invalidValue: "99999999999999999999"},
		{name: "inviter exceeds max", key: "QuotaForInviter", previous: 100, invalidValue: strconv.Itoa(common.MaxQuota) + "0"},
		{name: "invitee negative", key: "QuotaForInvitee", previous: 70, invalidValue: "-5"},
		{name: "invitee overflow", key: "QuotaForInvitee", previous: 70, invalidValue: "2147483648"},
		{name: "max count negative", key: "QuotaForInviterMaxCount", previous: 3, invalidValue: "-1"},
		{name: "max count overflow", key: "QuotaForInviterMaxCount", previous: 3, invalidValue: "9223372036854775808"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			switch tc.key {
			case "QuotaForInviter":
				common.QuotaForInviter = tc.previous
			case "QuotaForInvitee":
				common.QuotaForInvitee = tc.previous
			case "QuotaForInviterMaxCount":
				common.QuotaForInviterMaxCount = tc.previous
			}

			err := updateOptionMap(tc.key, tc.invalidValue)

			require.Error(t, err, "非法值必须返回错误，加载路径才会记录 failed to update option map")
			assert.Equal(t, tc.previous, inviteQuotaRuntimeValue(tc.key),
				"非法值不得写入全局运行时变量，必须保留上一次合法值")
			assert.Equal(t, strconv.Itoa(tc.previous), common.OptionMap[tc.key],
				"非法值也不得留在 OptionMap（全局运行时状态）中")
		})
	}
}

func TestUpdateOptionMapInviteValidValuesApplied(t *testing.T) {
	setupInviteQuotaOptionMapTest(t)

	cases := []struct {
		name  string
		key   string
		valid []string
	}{
		{name: "inviter", key: "QuotaForInviter", valid: []string{"0", "1", " 250 ", strconv.Itoa(common.MaxQuota)}},
		{name: "invitee", key: "QuotaForInvitee", valid: []string{"0", "20", strconv.Itoa(common.MaxQuota - 1)}},
		{name: "max count", key: "QuotaForInviterMaxCount", valid: []string{"0", "5", strconv.Itoa(common.MaxQuota)}},
	}
	for _, tc := range cases {
		for _, value := range tc.valid {
			t.Run(tc.name+"_"+value, func(t *testing.T) {
				require.NoError(t, updateOptionMap(tc.key, value))
				assert.Equal(t, value, common.OptionMap[tc.key], "合法值应原样进入 OptionMap")
			})
		}
	}

	// 末次赋值即最终期望值：QuotaForInviter=MaxQuota，QuotaForInvitee=MaxQuota-1，MaxCount=MaxQuota。
	assert.Equal(t, common.MaxQuota, common.QuotaForInviter)
	assert.Equal(t, common.MaxQuota-1, common.QuotaForInvitee)
	assert.Equal(t, common.MaxQuota, common.QuotaForInviterMaxCount)
}

func TestUpdateOptionMapInviteZeroSemantics(t *testing.T) {
	setupInviteQuotaOptionMapTest(t)

	// 0 对三个 key 都合法：QuotaForInviter/QuotaForInvitee 表示关闭奖励，
	// QuotaForInviterMaxCount 表示不限制人数。
	require.NoError(t, updateOptionMap("QuotaForInviter", "0"))
	require.NoError(t, updateOptionMap("QuotaForInvitee", "0"))
	require.NoError(t, updateOptionMap("QuotaForInviterMaxCount", "0"))
	assert.Zero(t, common.QuotaForInviter)
	assert.Zero(t, common.QuotaForInvitee)
	assert.Zero(t, common.QuotaForInviterMaxCount)
}

func TestUpdateOptionsBulkInviteQuotaFailClosed(t *testing.T) {
	// UpdateOptionsBulk 批量写库前需要真实 DB；这里只验证其提交阶段依赖的
	// updateOptionMap fail-closed 语义不被绕开：非法值返回错误。
	setupInviteQuotaOptionMapTest(t)
	common.QuotaForInviter = 55

	err := updateOptionMap("QuotaForInviter", strconv.Itoa(common.MaxQuota+1))
	require.Error(t, err)
	assert.Equal(t, 55, common.QuotaForInviter)
	assert.Equal(t, "55", common.OptionMap["QuotaForInviter"])
}
