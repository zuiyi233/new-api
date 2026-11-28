package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAuthCacheIntegrityRejectsTamperedSnapshots covers the signed cache
// contract: a hash whose metadata no longer matches its signature is never
// served, the database answer is returned instead, and the cache is repaired
// without losing the quota counters that live outside the signature.
func TestAuthCacheIntegrityRejectsTamperedSnapshots(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	concurrencyOverride := 0
	user := User{
		Username:            "cache-integrity-user",
		Password:            "password",
		Role:                common.RoleCommonUser,
		Status:              common.UserStatusEnabled,
		Group:               "default",
		AuthVersion:         1,
		Quota:               100,
		AffCode:             "cache-int",
		ConcurrencyOverride: &concurrencyOverride,
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, populateUserCache(user))
	quotaResult, err := cacheApplyUserQuotaDelta(user.Id, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, quotaResult)

	t.Run("user_metadata", func(t *testing.T) {
		for _, fields := range []map[string]any{
			{"Role": common.RoleRootUser},
			{"Group": "admin"},
			{"Status": common.UserStatusDisabled},
			{"Setting": `{"language":"evil"}`},
		} {
			require.NoError(t, common.RDB.HSet(t.Context(), getUserCacheKey(user.Id), fields).Err())
			_, err := cacheGetUserBase(user.Id)
			require.Error(t, err, "tampered user cache must not be served")

			loaded, err := GetUserCache(user.Id)
			require.NoError(t, err)
			assert.Equal(t, common.RoleCommonUser, loaded.Role)
			assert.Equal(t, "default", loaded.Group)
			assert.Equal(t, common.UserStatusEnabled, loaded.Status)

			cached, err := cacheGetUserBase(user.Id)
			require.NoError(t, err, "the database read must repair the cache")
			assert.Equal(t, common.RoleCommonUser, cached.Role)
			assert.Equal(t, "default", cached.Group)
			assert.Equal(t, 30, cached.Quota, "quota counters survive the repair")
		}
	})

	allowIPs := "192.168.0.0/16"
	token := Token{
		UserId:             user.Id,
		Key:                "cache-integrity-token",
		Status:             common.TokenStatusEnabled,
		ExpiredTime:        -1,
		RemainQuota:        100,
		ModelLimitsEnabled: true,
		ModelLimits:        "allowed-model",
		AllowIps:           &allowIPs,
		Group:              "auto",
		AutoGroups:         `["default"]`,
	}
	require.NoError(t, DB.Create(&token).Error)
	_, err = GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	tokenQuotaResult, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, tokenQuotaResult)

	t.Run("token_identity_and_permissions", func(t *testing.T) {
		for _, fields := range []map[string]any{
			{"UserId": user.Id + 1},
			{"UnlimitedQuota": "true"},
			{"ModelLimitsEnabled": "false"},
			{"ModelLimits": "all-models"},
			{"Status": common.TokenStatusDisabled},
		} {
			require.NoError(t, common.RDB.HSet(t.Context(), getTokenCacheKey(token.Key), fields).Err())
			_, err := cacheGetTokenByKey(token.Key)
			require.Error(t, err, "tampered token cache must not be served")

			loaded, err := GetTokenByKey(token.Key, false)
			require.NoError(t, err)
			assert.Equal(t, user.Id, loaded.UserId)
			assert.False(t, loaded.UnlimitedQuota)
			assert.True(t, loaded.ModelLimitsEnabled)
			assert.Equal(t, "allowed-model", loaded.ModelLimits)
			assert.Equal(t, common.TokenStatusEnabled, loaded.Status)

			cached, err := cacheGetTokenByKey(token.Key)
			require.NoError(t, err, "the database read must repair the cache")
			assert.Equal(t, 30, cached.RemainQuota, "quota counters survive the repair")
			assert.Equal(t, 70, cached.UsedQuota)
		}
	})

	session := newTestUserSession("cache-integrity-session", user.Id, time.Now().Unix())
	require.NoError(t, CreateUserSession(session))
	_, err = GetUserSessionCached(session.SID)
	require.NoError(t, err)

	t.Run("session_owner_and_version", func(t *testing.T) {
		for _, fields := range []map[string]any{
			{"UserID": user.Id + 1},
			{"UserAuthVersion": 2},
			{"ExpiresAt": session.ExpiresAt + 3600},
		} {
			require.NoError(t, common.RDB.HSet(t.Context(), userSessionCacheKey(session.SID), fields).Err())
			_, err := getUserSessionCache(session.SID)
			require.Error(t, err, "tampered session cache must not be served")

			loaded, err := GetUserSessionCached(session.SID)
			require.NoError(t, err)
			assert.Equal(t, user.Id, loaded.UserID)
			assert.Equal(t, session.ExpiresAt, loaded.ExpiresAt)

			cached, err := getUserSessionCache(session.SID)
			require.NoError(t, err, "the database read must repair the cache")
			assert.Equal(t, session.Version, cached.Version)
			assert.Equal(t, user.Id, cached.UserID)
		}
	})

	t.Run("session_version_bump", func(t *testing.T) {
		// A bumped version changes signed metadata, so the cache is rejected
		// until the database read republishes it.
		require.NoError(t, common.RDB.HSet(t.Context(), userSessionCacheKey(session.SID), "Version", 2).Err())
		_, err := getUserSessionCache(session.SID)
		assert.Error(t, err)
		require.NoError(t, common.RDB.HSet(t.Context(), userSessionCacheKey(session.SID), "Version", session.Version).Err())
		_, err = GetUserSessionCached(session.SID)
		require.NoError(t, err)
		cached, err := getUserSessionCache(session.SID)
		require.NoError(t, err)
		assert.Equal(t, session.Version, cached.Version)
	})

	t.Run("unsigned_and_expired_entries", func(t *testing.T) {
		for _, key := range []string{
			getUserCacheKey(user.Id),
			getTokenCacheKey(token.Key),
			userSessionCacheKey(session.SID),
		} {
			require.NoError(t, common.RDB.HDel(t.Context(), key, "CacheMAC").Err())
		}
		_, err := cacheGetUserBase(user.Id)
		assert.Error(t, err)
		_, err = cacheGetTokenByKey(token.Key)
		assert.Error(t, err)
		_, err = getUserSessionCache(session.SID)
		assert.Error(t, err)
		_, err = GetUserCache(user.Id)
		require.NoError(t, err)
		_, err = GetTokenByKey(token.Key, false)
		require.NoError(t, err)
		_, err = GetUserSessionCached(session.SID)
		require.NoError(t, err)

		for _, key := range []string{
			getUserCacheKey(user.Id),
			getTokenCacheKey(token.Key),
			userSessionCacheKey(session.SID),
		} {
			expired := time.Now().Add(-time.Second).UnixMilli()
			require.NoError(t, common.RDB.HSet(t.Context(), key, "CacheExpiresAt", expired).Err())
		}
		_, err = cacheGetUserBase(user.Id)
		assert.Error(t, err)
		_, err = cacheGetTokenByKey(token.Key)
		assert.Error(t, err)
		_, err = getUserSessionCache(session.SID)
		assert.Error(t, err)
		_, err = GetUserCache(user.Id)
		require.NoError(t, err)
		_, err = GetTokenByKey(token.Key, false)
		require.NoError(t, err)
		_, err = GetUserSessionCached(session.SID)
		require.NoError(t, err)
	})

	t.Run("cross_identity_copy", func(t *testing.T) {
		fields, err := common.RDB.HGetAll(t.Context(), getUserCacheKey(user.Id)).Result()
		require.NoError(t, err)
		require.NotEmpty(t, fields)
		require.NoError(t, common.RDB.HSet(t.Context(), getUserCacheKey(user.Id+1000), fieldsToArgs(fields)...).Err())
		_, err = cacheGetUserBase(user.Id + 1000)
		assert.Error(t, err, "a snapshot copied to another key must not verify")

		tokenFields, err := common.RDB.HGetAll(t.Context(), getTokenCacheKey(token.Key)).Result()
		require.NoError(t, err)
		require.NotEmpty(t, tokenFields)
		require.NoError(t, common.RDB.HSet(t.Context(), getTokenCacheKey("unknown-token"), fieldsToArgs(tokenFields)...).Err())
		_, err = cacheGetTokenByKey("unknown-token")
		assert.Error(t, err, "a token snapshot copied to another key must not verify")
	})
}

func fieldsToArgs(fields map[string]string) []any {
	args := make([]any, 0, len(fields)*2)
	for field, value := range fields {
		args = append(args, field, value)
	}
	return args
}
