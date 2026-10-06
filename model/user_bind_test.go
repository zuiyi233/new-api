package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for UpdateUserBindColumn (model/user.go). The contract under test:
// the helper writes exactly one whitelisted binding column and never touches
// any other user field, so a binding flow cannot overwrite concurrent
// role/status/group/setting/quota changes the way User.Update(false) could.

func TestUpdateUserBindColumnOnlyTouchesTheBindingColumn(t *testing.T) {
	setupUserUpdateTestState(t)

	user := User{
		Id:           5,
		Username:     "bind-only-column-user",
		Password:     "password",
		DisplayName:  "before",
		Role:         common.RoleAdminUser,
		Status:       common.UserStatusEnabled,
		Group:        "vip-group",
		Setting:      `{"chat":{"enabled":true}}`,
		Remark:       "remark-before",
		Quota:        1234,
		UsedQuota:    56,
		RequestCount: 7,
	}
	user.SetAccessToken("old-token")
	require.NoError(t, DB.Create(&user).Error)

	require.NoError(t, UpdateUserBindColumn(user.Id, "github_id", "gh-12345"))

	var got User
	require.NoError(t, DB.First(&got, user.Id).Error)
	assert.Equal(t, "gh-12345", got.GitHubId, "github_id must be updated")
	assert.Equal(t, common.RoleAdminUser, got.Role, "role must not be touched")
	assert.Equal(t, common.UserStatusEnabled, got.Status, "status must not be touched")
	assert.Equal(t, "vip-group", got.Group, "group must not be touched")
	assert.Equal(t, `{"chat":{"enabled":true}}`, got.Setting, "setting must not be touched")
	assert.Equal(t, 1234, got.Quota, "quota must not be touched")
	assert.Equal(t, 56, got.UsedQuota, "used_quota must not be touched")
	assert.Equal(t, "old-token", got.GetAccessToken(), "access_token must not be touched")
	assert.Equal(t, "before", got.DisplayName, "display_name must not be touched")
	assert.Equal(t, "remark-before", got.Remark, "remark must not be touched")
	assert.Empty(t, got.DiscordId, "other binding columns must not be touched")
	assert.Empty(t, got.OidcId, "other binding columns must not be touched")
	assert.Empty(t, got.LinuxDOId, "other binding columns must not be touched")
	assert.Empty(t, got.WeChatId, "other binding columns must not be touched")
	assert.Empty(t, got.TelegramId, "other binding columns must not be touched")
}

func TestUpdateUserBindColumnPreservesRestrictiveChange(t *testing.T) {
	setupUserUpdateTestState(t)

	user := User{
		Id:       6,
		Username: "disabled-bind-user",
		Password: "password",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusDisabled,
		Group:    "default",
	}
	require.NoError(t, DB.Create(&user).Error)

	require.NoError(t, UpdateUserBindColumn(user.Id, "wechat_id", "wx-1001"))

	var got User
	require.NoError(t, DB.First(&got, user.Id).Error)
	assert.Equal(t, "wx-1001", got.WeChatId, "wechat_id must be updated")
	assert.Equal(t, common.UserStatusDisabled, got.Status,
		"binding a disabled user must not silently re-enable it")
	assert.Equal(t, common.RoleCommonUser, got.Role)
}

func TestUpdateUserBindColumnRejectsNonWhitelistedColumns(t *testing.T) {
	setupUserUpdateTestState(t)

	user := User{
		Id:       7,
		Username: "whitelist-user",
		Password: "password",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    1000,
	}
	user.SetAccessToken("keep-token")
	require.NoError(t, DB.Create(&user).Error)

	for _, column := range []string{
		"role", "status", "group", "quota", "username", "password", "id",
		"GITHUB_ID", "github_id; DROP TABLE users",
	} {
		t.Run(column, func(t *testing.T) {
			err := UpdateUserBindColumn(user.Id, column, "injected")
			require.Error(t, err, "column %q must be rejected", column)
		})
	}

	require.Error(t, UpdateUserBindColumn(0, "github_id", "gh-x"), "userId 0 must be rejected")
	require.Error(t, UpdateUserBindColumn(-5, "github_id", "gh-x"), "negative userId must be rejected")

	var count int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", user.Username).Count(&count).Error)
	assert.Equal(t, int64(1), count, "rejected columns must never alter the users table")

	var got User
	require.NoError(t, DB.First(&got, user.Id).Error)
	assert.Equal(t, common.RoleCommonUser, got.Role, "role must be untouched after rejections")
	assert.Equal(t, common.UserStatusEnabled, got.Status)
	assert.Equal(t, "default", got.Group)
	assert.Equal(t, 1000, got.Quota)
	assert.Equal(t, "whitelist-user", got.Username)
	assert.Equal(t, "keep-token", got.GetAccessToken())
	assert.Empty(t, got.GitHubId, "the injection string must never reach the database")
}
