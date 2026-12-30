package oidcidp

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

type oidcTestEnv struct {
	db     *gorm.DB
	router *gin.Engine
}
type adminEnvelope[T any] struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}
type clientSecretData struct {
	Client       oidcClientResponse `json:"client"`
	ClientSecret string             `json:"client_secret"`
}
type testTokenResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int    `json:"expires_in"`
	RefreshToken     string `json:"refresh_token"`
	IDToken          string `json:"id_token"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}
type testIntrospectResponse struct {
	Active    bool   `json:"active"`
	ClientID  string `json:"client_id"`
	Sub       string `json:"sub"`
	Scope     string `json:"scope"`
	Exp       int64  `json:"exp"`
	Iat       int64  `json:"iat"`
	TokenType string `json:"token_type"`
}

func setOIDCSetting(s Setting) {
	common.OptionMapRWMutex.Lock()
	setting = s
	common.OptionMapRWMutex.Unlock()
}
func resetOIDCSettingForTest(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := setting
	setting = DefaultSetting()
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() { setOIDCSetting(previous) })
}
func setupOIDCEnv(t *testing.T) *oidcTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	resetOIDCSettingForTest(t)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousCritical := common.RedisEnabled, common.CriticalRateLimitEnable
	previousSecret, previousErrorWriter := common.SessionSecret, gin.DefaultErrorWriter
	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled, common.CriticalRateLimitEnable = false, false
	common.SessionSecret = "oidcidp-test-secret"
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.UserAccessToken{}, &model.Option{}, &model.SystemTask{}, &model.SystemTaskLock{}, &model.AuditLog{}))
	require.NoError(t, db.AutoMigrate(New().Models()...))
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	t.Cleanup(func() {
		_ = db.Model(&model.Option{}).Where("key = ?", "LegacyAccessTokenRetireAt").Update("value", "1").Error
		_ = model.EnsureLegacyAccessTokenRetireAt(0)
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled, common.CriticalRateLimitEnable = previousRedis, previousCritical
		common.SessionSecret, gin.DefaultErrorWriter = previousSecret, previousErrorWriter
		_ = sqlDB.Close()
	})
	router := gin.New()
	New().RegisterTopLevelRoutes(router)
	New().RegisterAPIRoutes(router.Group("/api"))
	return &oidcTestEnv{db: db, router: router}
}
func (e *oidcTestEnv) do(method, path, body, contentType string, headers map[string]string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}
func (e *oidcTestEnv) form(path string, values url.Values, headers map[string]string) *httptest.ResponseRecorder {
	return e.do(http.MethodPost, path, values.Encode(), "application/x-www-form-urlencoded", headers)
}
func createOIDCTestUser(t *testing.T, db *gorm.DB, username string, role int, legacyToken string) *model.User {
	t.Helper()
	var accessToken *string
	if legacyToken != "" {
		accessToken = &legacyToken
	}
	user := &model.User{
		Username: username, Password: "password-placeholder", DisplayName: username + "-display",
		Role: role, Status: common.UserStatusEnabled, Group: "default", Email: username + "@example.com",
		AccessToken: accessToken, AuthVersion: 1, AffCode: "aff-" + username, Quota: 100, UsedQuota: 10,
	}
	require.NoError(t, db.Create(user).Error)
	return user
}
func issueOIDCDashboardToken(t *testing.T, db *gorm.DB, user *model.User) string {
	t.Helper()
	identity := service.AuthIdentity{UserID: user.Id, SessionID: "oidc-test-session-" + user.Username, UserAuthVersion: user.AuthVersion, SessionVersion: 1}
	token, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.UserSession{
		SID: identity.SessionID, UserID: user.Id, Version: 1, UserAuthVersion: user.AuthVersion,
		Status: model.UserSessionStatusActive, RefreshHash: "r", LoginMethod: "password",
		ExpiresAt: now + 3600, CreatedAt: now, LastActiveAt: now,
	}).Error)
	return token
}
func basic(clientID, secret string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(clientID+":"+secret))
}
func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), v))
}
func decodeEnvelope[T any](t *testing.T, rec *httptest.ResponseRecorder) adminEnvelope[T] {
	t.Helper()
	var out adminEnvelope[T]
	decodeJSON(t, rec, &out)
	return out
}
func parseJWKPublicKey(t *testing.T, jwk map[string]any) *rsa.PublicKey {
	t.Helper()
	nRaw, _ := jwk["n"].(string)
	eRaw, _ := jwk["e"].(string)
	nBytes, err := base64.RawURLEncoding.DecodeString(nRaw)
	require.NoError(t, err)
	eBytes, err := base64.RawURLEncoding.DecodeString(eRaw)
	require.NoError(t, err)
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: int(new(big.Int).SetBytes(eBytes).Int64())}
}
func verifyOIDCIDToken(t *testing.T, raw string, jwk map[string]any) jwt.MapClaims {
	t.Helper()
	pub := parseJWKPublicKey(t, jwk)
	parsed, err := jwt.Parse(raw, func(token *jwt.Token) (any, error) {
		require.Equal(t, "RS256", token.Method.Alg())
		return pub, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithoutClaimsValidation())
	require.NoError(t, err)
	require.True(t, parsed.Valid)
	claims, ok := parsed.Claims.(jwt.MapClaims)
	require.True(t, ok)
	return claims
}
func authorizeTestCode(t *testing.T, env *oidcTestEnv, headers map[string]string, params url.Values) (string, string) {
	t.Helper()
	rec := env.do(http.MethodGet, "/oauth/authorize?"+params.Encode(), "", "", headers)
	require.Equal(t, http.StatusFound, rec.Code)
	location, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	code := location.Query().Get("code")
	require.True(t, strings.HasPrefix(code, "oidc_code_"))
	return code, location.Query().Get("state")
}
func TestOIDCProviderSettingDefaultsNormalizationAndEnv(t *testing.T) {
	resetOIDCSettingForTest(t)
	t.Setenv(envEnabled, "")
	t.Setenv(envIssuer, "")
	t.Setenv(envCleanupIntervalSeconds, "")
	assert.Equal(t, DefaultSetting(), GetSetting())
	New().RegisterConfig()
	assert.Same(t, &setting, config.GlobalConfig.Get(SettingName))
	configMap, err := config.ConfigToMap(&setting)
	require.NoError(t, err)
	for key, want := range map[string]string{"enabled": "true", "cleanup_interval_seconds": "600", "authorization_code_ttl_seconds": "300", "access_token_ttl_seconds": "3600", "refresh_token_ttl_seconds": "2592000", "issuer": ""} {
		assert.Equal(t, want, configMap[key], key)
	}
	normalized := NormalizeSetting(Setting{Enabled: true, Issuer: " https://idp.example/// ", CleanupIntervalSeconds: -1, AuthorizationCodeTTLSeconds: 0, AccessTokenTTLSeconds: 999999999, RefreshTokenTTLSeconds: -5})
	assert.Equal(t, Setting{Enabled: true, Issuer: "https://idp.example", CleanupIntervalSeconds: 600, AuthorizationCodeTTLSeconds: 300, AccessTokenTTLSeconds: 3600, RefreshTokenTTLSeconds: 2592000}, normalized)
	setOIDCSetting(Setting{Enabled: true, Issuer: "https://config.example/", CleanupIntervalSeconds: 120, AuthorizationCodeTTLSeconds: 60, AccessTokenTTLSeconds: 600, RefreshTokenTTLSeconds: 86400})
	t.Setenv(envEnabled, "false")
	t.Setenv(envIssuer, " https://env.example/ ")
	t.Setenv(envCleanupIntervalSeconds, "30")
	envSetting := GetSetting()
	assert.False(t, envSetting.Enabled)
	assert.Equal(t, "https://env.example", envSetting.Issuer)
	assert.Equal(t, 30, envSetting.CleanupIntervalSeconds)
	t.Setenv(envEnabled, "not-bool")
	t.Setenv(envCleanupIntervalSeconds, "bad")
	fallback := GetSetting()
	assert.True(t, fallback.Enabled)
	assert.Equal(t, 120, fallback.CleanupIntervalSeconds)
	t.Setenv(envEnabled, "true")
	t.Setenv(envCleanupIntervalSeconds, "0")
	assert.Equal(t, DefaultCleanupIntervalSeconds, GetSetting().CleanupIntervalSeconds)
}
func TestOIDCProviderDisabledSkipsRoutes(t *testing.T) {
	resetOIDCSettingForTest(t)
	t.Setenv(envEnabled, "false")
	router := gin.New()
	New().RegisterTopLevelRoutes(router)
	New().RegisterAPIRoutes(router.Group("/api"))
	assert.Empty(t, router.Routes())
}
func TestOIDCMigrationAndClientValidation(t *testing.T) {
	env := setupOIDCEnv(t)
	module := New()
	require.Len(t, module.Models(), 4)
	require.NoError(t, module.Migrate(context.Background(), env.db))
	require.NoError(t, module.Migrate(context.Background(), env.db))
	require.NoError(t, env.db.AutoMigrate(module.Models()...))
	for _, table := range []string{"oauth_clients", "oauth_authorization_codes", "oauth_tokens", "oauth_signing_keys"} {
		assert.True(t, env.db.Migrator().HasTable(table), table)
	}
	require.Error(t, module.Migrate(context.Background(), nil))
	client, secret, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "conf-client", RedirectURIs: []string{"https://client.example/cb", "https://client.example/cb", "https://client.example/alt"}, Scopes: []string{"openid", "profile", "email"}, ClientType: "confidential"})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(client.ClientID, "oidc_"))
	assert.True(t, strings.HasPrefix(secret, "oidc_sec_"))
	assert.Equal(t, hashOIDCValue(secret), client.ClientSecretHash)
	redirects, err := client.GetRedirectURIList()
	require.NoError(t, err)
	assert.Equal(t, []string{"https://client.example/cb", "https://client.example/alt"}, redirects)
	marshaled, err := common.Marshal(client)
	require.NoError(t, err)
	assert.NotContains(t, string(marshaled), client.ClientSecretHash)
	_, _, err = CreateOIDCClient(&CreateOIDCClientInput{ClientID: client.ClientID, Name: "dup", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid"}})
	require.Error(t, err)
	require.NoError(t, env.db.Create(&OIDCAuthorizationCode{CodeHash: "dup-code-hash", ClientID: "c", UserID: 1, RedirectURI: "https://client.example/cb", ExpiresAt: time.Now()}).Error)
	require.Error(t, env.db.Create(&OIDCAuthorizationCode{CodeHash: "dup-code-hash", ClientID: "c", UserID: 1, RedirectURI: "https://client.example/cb", ExpiresAt: time.Now()}).Error)
	require.NoError(t, env.db.Create(&OIDCToken{ClientID: "c", UserID: 1, AccessTokenHash: "dup-access-hash", AccessTokenExpiresAt: time.Now()}).Error)
	require.Error(t, env.db.Create(&OIDCToken{ClientID: "c", UserID: 1, AccessTokenHash: "dup-access-hash", AccessTokenExpiresAt: time.Now()}).Error)
	require.NoError(t, env.db.Create(&OIDCSigningKey{Kid: "dup-kid", Alg: "RS256", PrivateKey: "pem", PublicJWK: "{}"}).Error)
	require.Error(t, env.db.Create(&OIDCSigningKey{Kid: "dup-kid", Alg: "RS256", PrivateKey: "pem", PublicJWK: "{}"}).Error)
	pub, pubSecret, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "pub", RedirectURIs: []string{"http://localhost:3000/cb"}, Scopes: []string{"openid"}, ClientType: "public"})
	require.NoError(t, err)
	assert.Equal(t, "", pubSecret)
	assert.Equal(t, "", pub.ClientSecretHash)
	assert.Equal(t, oidcClientTypePublic, pub.ClientType)
	for _, input := range []*CreateOIDCClientInput{
		{Name: "", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid"}},
		{Name: "x", Scopes: []string{"openid"}},
		{Name: "x", RedirectURIs: []string{"/relative"}, Scopes: []string{"openid"}},
		{Name: "x", RedirectURIs: []string{"https://client.example/cb#frag"}, Scopes: []string{"openid"}},
		{Name: "x", RedirectURIs: []string{"javascript://evil.example/cb"}, Scopes: []string{"openid"}},
		{Name: "x", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"bad scope"}},
		{Name: "x", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid"}, ClientType: "other"},
	} {
		_, _, createErr := CreateOIDCClient(input)
		require.Error(t, createErr)
	}
	require.Error(t, ValidateOIDCClientRedirectURI(client, "https://client.example/cb/"))
	require.NoError(t, ValidateOIDCClientRedirectURI(client, "https://client.example/cb"))
}
func TestOIDCClientLifecycleAndSecretRotation(t *testing.T) {
	setupOIDCEnv(t)
	client, secret, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "conf-client", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid", "profile"}})
	require.NoError(t, err)
	pub, _, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "pub", RedirectURIs: []string{"http://localhost:3000/cb"}, Scopes: []string{"openid"}, ClientType: "public"})
	require.NoError(t, err)
	clients, err := ListOIDCClients()
	require.NoError(t, err)
	assert.Len(t, clients, 2)
	fetched, err := GetOIDCClientByClientID(client.ClientID)
	require.NoError(t, err)
	validated, err := ValidateOIDCClientSecret(client.ClientID, secret)
	require.NoError(t, err)
	assert.Equal(t, client.Id, validated.Id)
	_, err = ValidateOIDCClientSecret(client.ClientID, "wrong")
	require.Error(t, err)
	_, err = ValidateOIDCClientSecret(client.ClientID, "")
	require.Error(t, err)
	_, err = ValidateOIDCClientSecret("missing", secret)
	require.Error(t, err)
	fetched.Name, fetched.RedirectURIs, fetched.Scopes = "renamed", `["https://client.example/new"]`, `["openid","email"]`
	fetched.ClientID, fetched.ClientSecretHash = "hijacked", "hijacked-hash"
	require.NoError(t, UpdateOIDCClient(fetched))
	reloaded, err := GetOIDCClientByClientID(client.ClientID)
	require.NoError(t, err)
	assert.Equal(t, "renamed", reloaded.Name)
	assert.Equal(t, client.ClientID, reloaded.ClientID)
	assert.Equal(t, hashOIDCValue(secret), reloaded.ClientSecretHash)
	assert.Equal(t, `["https://client.example/new"]`, reloaded.RedirectURIs)
	_, rotatedSecret, err := RotateOIDCClientSecret(client.ClientID)
	require.NoError(t, err)
	assert.NotEqual(t, secret, rotatedSecret)
	_, err = ValidateOIDCClientSecret(client.ClientID, secret)
	require.Error(t, err)
	_, err = ValidateOIDCClientSecret(client.ClientID, rotatedSecret)
	require.NoError(t, err)
	_, _, err = RotateOIDCClientSecret(pub.ClientID)
	require.Error(t, err)
	require.NoError(t, DisableOIDCClient(client.ClientID))
	_, err = ValidateOIDCClientSecret(client.ClientID, rotatedSecret)
	require.Error(t, err)
	require.NoError(t, EnableOIDCClient(client.ClientID))
	_, err = ValidateOIDCClientSecret(client.ClientID, rotatedSecret)
	require.NoError(t, err)
	require.NoError(t, DeleteOIDCClient(pub.ClientID))
	_, err = GetOIDCClientByClientID(pub.ClientID)
	require.Error(t, err)
}
func TestOIDCAuthorizationCodeLifecycle(t *testing.T) {
	env := setupOIDCEnv(t)
	client, _, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "c", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid", "profile"}})
	require.NoError(t, err)
	code, err := CreateAuthorizationCode(&CreateAuthorizationCodeInput{ClientID: client.ClientID, UserID: 42, RedirectURI: "https://client.example/cb", Scope: "openid profile", Nonce: "n1", CodeChallenge: "challenge", CodeChallengeMethod: "S256"})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(code, "oidc_code_"))
	var stored OIDCAuthorizationCode
	require.NoError(t, env.db.Where("client_id = ?", client.ClientID).First(&stored).Error)
	assert.Equal(t, hashOIDCValue(code), stored.CodeHash)
	assert.Nil(t, stored.ConsumedAt)
	assert.True(t, stored.ExpiresAt.After(time.Now().Add(4*time.Minute)))
	_, err = ConsumeAuthorizationCode(code, client.ClientID, "https://client.example/other")
	require.Error(t, err)
	_, err = ConsumeAuthorizationCode(code, "other-client", "https://client.example/cb")
	require.Error(t, err)
	require.NoError(t, env.db.Model(&OIDCAuthorizationCode{}).Where("id = ?", stored.Id).Update("expires_at", time.Now().Add(-time.Minute)).Error)
	_, err = ConsumeAuthorizationCode(code, client.ClientID, "https://client.example/cb")
	require.Error(t, err)
	require.NoError(t, env.db.Model(&OIDCAuthorizationCode{}).Where("id = ?", stored.Id).Update("expires_at", time.Now().Add(time.Minute)).Error)
	consumed, err := ConsumeAuthorizationCode(code, client.ClientID, "https://client.example/cb")
	require.NoError(t, err)
	require.NotNil(t, consumed.ConsumedAt)
	assert.Equal(t, 42, consumed.UserID)
	_, err = ConsumeAuthorizationCode(code, client.ClientID, "https://client.example/cb")
	require.Error(t, err)
	past := time.Now().Add(-time.Second)
	_, err = CreateAuthorizationCode(&CreateAuthorizationCodeInput{ClientID: client.ClientID, UserID: 42, RedirectURI: "https://client.example/cb", ExpiresAt: &past})
	require.Error(t, err)
	digest := sha256.Sum256([]byte("verifier"))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])
	for _, tc := range []struct {
		challenge, method, verifier string
		want                        bool
	}{{challenge, "S256", "verifier", true}, {challenge, "S256", "wrong", false}, {"plain-value", "PLAIN", "plain-value", true}, {"plain-value", "plain", "other", false}, {"x", "unknown", "x", false}} {
		assert.Equal(t, tc.want, verifyPKCE(tc.challenge, tc.method, tc.verifier))
	}
}
func TestOIDCTokenRotationReuseAndRevoke(t *testing.T) {
	env := setupOIDCEnv(t)
	client, _, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "c", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid", "profile", "email"}})
	require.NoError(t, err)
	token, access, refresh, err := CreateOIDCToken(&CreateOIDCTokenInput{ClientID: client.ClientID, UserID: 42, Subject: "42", Scope: "openid profile"})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(access, "oidc_at_"))
	assert.True(t, strings.HasPrefix(refresh, "oidc_rt_"))
	assert.Equal(t, hashOIDCValue(access), token.AccessTokenHash)
	assert.Equal(t, hashOIDCValue(refresh), token.RefreshTokenHash)
	fetched, err := GetOIDCTokenByAccessToken(access)
	require.NoError(t, err)
	assert.Equal(t, token.Id, fetched.Id)
	_, err = GetOIDCTokenByRefreshToken(refresh)
	require.NoError(t, err)
	hinted, kind := lookupOIDCTokenByHintFallback(access, "refresh_token")
	require.NotNil(t, hinted)
	assert.Equal(t, "Bearer", kind)
	hintedRefresh, kind := lookupOIDCTokenByHintFallback(refresh, "access_token")
	require.NotNil(t, hintedRefresh)
	assert.Equal(t, "refresh_token", kind)
	scope, err := resolveRefreshTokenScope("", `["openid","profile"]`, "openid profile email")
	require.NoError(t, err)
	assert.Equal(t, "openid profile", scope)
	_, err = resolveRefreshTokenScope("openid email", `["openid","profile"]`, "openid profile")
	require.Error(t, err)
	rotated, newAccess, newRefresh, err := RotateRefreshToken(refresh, &CreateOIDCTokenInput{ClientID: client.ClientID, UserID: 42, Scope: "openid profile", Subject: "42"})
	require.NoError(t, err)
	assert.Equal(t, hashOIDCValue(refresh), rotated.PreviousRefreshTokenHash)
	assert.NotEqual(t, refresh, newRefresh)
	_, err = GetOIDCTokenByRefreshToken(refresh)
	require.ErrorIs(t, err, ErrRefreshTokenReuse)
	_, err = GetOIDCTokenByAccessToken(newAccess)
	require.Error(t, err)
	_, err = GetOIDCTokenByRefreshToken(newRefresh)
	require.Error(t, err)
	var family OIDCToken
	require.NoError(t, env.db.First(&family, token.Id).Error)
	require.NotNil(t, family.RevokedAt)
	_, access2, _, err := CreateOIDCToken(&CreateOIDCTokenInput{ClientID: client.ClientID, UserID: 42, Scope: "openid"})
	require.NoError(t, err)
	require.NoError(t, RevokeOIDCToken(access2, "access_token"))
	_, err = GetOIDCTokenByAccessToken(access2)
	require.Error(t, err)
	_, access3, refresh3, err := CreateOIDCToken(&CreateOIDCTokenInput{ClientID: client.ClientID, UserID: 42, Scope: "openid"})
	require.NoError(t, err)
	require.NoError(t, RevokeOIDCToken(refresh3, "refresh_token"))
	_, err = GetOIDCTokenByRefreshToken(refresh3)
	require.Error(t, err)
	require.NoError(t, RevokeOIDCToken(access3, ""))
	require.NoError(t, RevokeOIDCToken("unknown-token", ""))
	require.Error(t, RevokeOIDCTokenByAccessToken(""))
	require.Error(t, RevokeOIDCTokenByRefreshToken(""))
	_, expiredAccess, _, err := CreateOIDCToken(&CreateOIDCTokenInput{ClientID: client.ClientID, UserID: 42, Scope: "openid"})
	require.NoError(t, err)
	require.NoError(t, env.db.Model(&OIDCToken{}).Where("access_token_hash = ?", hashOIDCValue(expiredAccess)).Update("access_token_expires_at", time.Now().Add(-time.Minute)).Error)
	_, err = GetOIDCTokenByAccessToken(expiredAccess)
	require.Error(t, err)
}
func TestOIDCSigningKeysLifecycle(t *testing.T) {
	env := setupOIDCEnv(t)
	require.NoError(t, EnsureDefaultOIDCSigningKey())
	require.NoError(t, EnsureDefaultOIDCSigningKey())
	var keys []OIDCSigningKey
	require.NoError(t, env.db.Find(&keys).Error)
	require.Len(t, keys, 1)
	active, err := GetActiveSigningKey()
	require.NoError(t, err)
	assert.True(t, active.Active)
	assert.Equal(t, "RS256", active.Alg)
	assert.Contains(t, active.PrivateKey, "BEGIN RSA PRIVATE KEY")
	marshaled, err := common.Marshal(active)
	require.NoError(t, err)
	assert.NotContains(t, string(marshaled), "PRIVATE KEY")
	jwks, err := GetOIDCJWKS()
	require.NoError(t, err)
	jwksKeys, ok := jwks["keys"].([]any)
	require.True(t, ok)
	require.Len(t, jwksKeys, 1)
	jwk, ok := jwksKeys[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "RSA", jwk["kty"])
	assert.Equal(t, "sig", jwk["use"])
	assert.Equal(t, "RS256", jwk["alg"])
	assert.Equal(t, active.Kid, jwk["kid"])
	assert.NotEmpty(t, jwk["n"])
	assert.NotEmpty(t, jwk["e"])
	assert.NotContains(t, jwk, "d")
	listed, err := ListOIDCSigningKeys()
	require.NoError(t, err)
	require.Len(t, listed, 1)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	oldIDToken, err := signOIDCIDToken(ctx, "client-1", &model.User{Id: 7, Username: "u", DisplayName: "U", Email: "u@example.com"}, "n")
	require.NoError(t, err)
	rotated, err := RotateOIDCSigningKey()
	require.NoError(t, err)
	assert.NotEqual(t, active.Kid, rotated.Kid)
	current, err := GetActiveSigningKey()
	require.NoError(t, err)
	assert.Equal(t, rotated.Kid, current.Kid)
	var oldKey OIDCSigningKey
	require.NoError(t, env.db.Where("kid = ?", active.Kid).First(&oldKey).Error)
	assert.False(t, oldKey.Active)
	assert.NotEmpty(t, oldKey.PrivateKey)
	var oldJWK map[string]any
	require.NoError(t, common.UnmarshalJsonStr(oldKey.PublicJWK, &oldJWK))
	assert.Equal(t, "7", verifyOIDCIDToken(t, oldIDToken, oldJWK)["sub"])
	activated, err := ActivateOIDCSigningKey(active.Kid)
	require.NoError(t, err)
	assert.True(t, activated.Active)
	current, err = GetActiveSigningKey()
	require.NoError(t, err)
	assert.Equal(t, active.Kid, current.Kid)
	_, err = ActivateOIDCSigningKey("missing-kid")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	jwks, err = GetOIDCJWKS()
	require.NoError(t, err)
	assert.Len(t, jwks["keys"], 1)
}
func TestOIDCCleanupAndScheduledTaskHandler(t *testing.T) {
	env := setupOIDCEnv(t)
	now := time.Now()
	consumedAt, validRefresh, expiredRefresh, revokedAt := now.Add(-time.Minute), now.Add(time.Hour), now.Add(-time.Minute), now.Add(-time.Minute)
	require.NoError(t, env.db.Create(&[]OIDCAuthorizationCode{
		{CodeHash: hashOIDCValue("stale"), ClientID: "c", UserID: 1, RedirectURI: "https://client.example/cb", ExpiresAt: now.Add(-time.Minute)},
		{CodeHash: hashOIDCValue("consumed"), ClientID: "c", UserID: 1, RedirectURI: "https://client.example/cb", ExpiresAt: now.Add(time.Minute), ConsumedAt: &consumedAt},
		{CodeHash: hashOIDCValue("valid"), ClientID: "c", UserID: 1, RedirectURI: "https://client.example/cb", ExpiresAt: now.Add(time.Hour)},
	}).Error)
	require.NoError(t, env.db.Create(&[]OIDCToken{
		{ClientID: "c", UserID: 1, AccessTokenHash: hashOIDCValue("t-revoked"), RefreshTokenHash: hashOIDCValue("r-revoked"), AccessTokenExpiresAt: now.Add(time.Hour), RefreshTokenExpiresAt: &validRefresh, RevokedAt: &revokedAt},
		{ClientID: "c", UserID: 1, AccessTokenHash: hashOIDCValue("t-expired"), RefreshTokenHash: hashOIDCValue("r-expired"), AccessTokenExpiresAt: now.Add(-time.Minute), RefreshTokenExpiresAt: &validRefresh},
		{ClientID: "c", UserID: 1, AccessTokenHash: hashOIDCValue("t-refresh-expired"), RefreshTokenHash: hashOIDCValue("r-refresh-expired"), AccessTokenExpiresAt: now.Add(time.Hour), RefreshTokenExpiresAt: &expiredRefresh},
		{ClientID: "c", UserID: 1, AccessTokenHash: hashOIDCValue("t-valid"), RefreshTokenHash: hashOIDCValue("r-valid"), AccessTokenExpiresAt: now.Add(time.Hour), RefreshTokenExpiresAt: &validRefresh},
	}).Error)
	result, err := CleanupExpiredOIDCProviderData(now)
	require.NoError(t, err)
	assert.Equal(t, int64(2), result.DeletedAuthorizationCodes)
	assert.Equal(t, int64(3), result.DeletedTokens)
	var remainingCodes []OIDCAuthorizationCode
	require.NoError(t, env.db.Find(&remainingCodes).Error)
	require.Len(t, remainingCodes, 1)
	assert.Equal(t, hashOIDCValue("valid"), remainingCodes[0].CodeHash)
	var remainingTokens []OIDCToken
	require.NoError(t, env.db.Find(&remainingTokens).Error)
	require.Len(t, remainingTokens, 1)
	assert.Equal(t, hashOIDCValue("t-valid"), remainingTokens[0].AccessTokenHash)
	handler := &cleanupHandler{}
	assert.Equal(t, CleanupTaskType, handler.Type())
	assert.Nil(t, handler.NewPayload())
	assert.True(t, handler.Enabled())
	assert.Equal(t, 10*time.Minute, handler.Interval())
	setOIDCSetting(Setting{Enabled: false, CleanupIntervalSeconds: 30})
	assert.False(t, handler.Enabled())
	assert.Equal(t, 30*time.Second, handler.Interval())
	setOIDCSetting(DefaultSetting())
	t.Setenv(envEnabled, "false")
	assert.False(t, handler.Enabled())
	t.Setenv(envEnabled, "")
	handler.Run(context.Background(), nil, "runner")
	require.NoError(t, env.db.Create(&OIDCAuthorizationCode{CodeHash: hashOIDCValue("job-stale"), ClientID: "c", UserID: 1, RedirectURI: "https://client.example/cb", ExpiresAt: now.Add(-time.Minute)}).Error)
	task, err := model.CreateSystemTask(CleanupTaskType, nil, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, CleanupTaskType, "runner-a", common.GetTimestamp()+3600)
	require.NoError(t, err)
	require.True(t, ok)
	handler.Run(context.Background(), claimed, "runner-a")
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	var jobResult OIDCCleanupResult
	require.NoError(t, common.UnmarshalJsonStr(finished.Result, &jobResult))
	assert.Equal(t, int64(1), jobResult.DeletedAuthorizationCodes)
	assert.Equal(t, int64(0), jobResult.DeletedTokens)
	stop, err := New().StartJobs(context.Background())
	require.NoError(t, err)
	assert.Nil(t, stop)
}
func TestOIDCAdminAuthBoundaries(t *testing.T) {
	env := setupOIDCEnv(t)
	admin := createOIDCTestUser(t, env.db, "oidcadmin", common.RoleAdminUser, "admin-token-123")
	createOIDCTestUser(t, env.db, "oidcuser", common.RoleCommonUser, "user-token-123")
	createOIDCTestUser(t, env.db, "oidcdisabled", common.RoleAdminUser, "disabled-token-123")
	require.NoError(t, env.db.Model(&model.User{}).Where("username = ?", "oidcdisabled").Update("status", 2).Error)
	path := "/api/oidc/clients/"
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, "", "", nil).Code)
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, path, "", "", map[string]string{"X-Admin-Token": "bad"}).Code)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, "", "", map[string]string{"X-Admin-Token": "user-token-123"}).Code)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, "", "", map[string]string{"X-Admin-Token": "disabled-token-123"}).Code)
	rec := env.do(http.MethodGet, path, "", "", map[string]string{"X-Admin-Token": "admin-token-123"})
	require.Equal(t, http.StatusOK, rec.Code)
	resp := decodeEnvelope[[]oidcClientResponse](t, rec)
	assert.True(t, resp.Success)
	assert.Empty(t, resp.Data)
	sessionToken := issueOIDCDashboardToken(t, env.db, admin)
	assert.Equal(t, http.StatusOK, env.do(http.MethodGet, path, "", "", map[string]string{"Authorization": "Bearer " + sessionToken}).Code)
	patPlain := model.AccessTokenPrefix + "adminpat1234567890"
	pat := &model.UserAccessToken{UserId: admin.Id, Name: "pat", TokenHash: model.AccessTokenFingerprint(patPlain), TokenHint: model.AccessTokenHint(patPlain), ExpiresAt: time.Now().Add(time.Hour).Unix(), CreatedAt: time.Now().Unix()}
	require.NoError(t, pat.SetScopes([]string{"option:write"}))
	require.NoError(t, env.db.Create(pat).Error)
	assert.Equal(t, http.StatusOK, env.do(http.MethodGet, path, "", "", map[string]string{"X-Admin-Token": patPlain}).Code)
	var auditCount int64
	require.NoError(t, env.db.Model(&model.AuditLog{}).
		Where("category = ? AND token_ref = ? AND route = ?", model.AuditCategoryAccessToken, model.AccessTokenFingerprint(patPlain), "/api/oidc/clients/").
		Count(&auditCount).Error)
	assert.GreaterOrEqual(t, auditCount, int64(1))
	userScopePlain := model.AccessTokenPrefix + "userscope1234567890"
	userScopePat := &model.UserAccessToken{UserId: admin.Id, Name: "userscope", TokenHash: model.AccessTokenFingerprint(userScopePlain), TokenHint: model.AccessTokenHint(userScopePlain), ExpiresAt: time.Now().Add(time.Hour).Unix(), CreatedAt: time.Now().Unix()}
	require.NoError(t, userScopePat.SetScopes([]string{"user:write"}))
	require.NoError(t, env.db.Create(userScopePat).Error)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, "", "", map[string]string{"X-Admin-Token": userScopePlain}).Code)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, "", "", map[string]string{"Authorization": "Bearer " + userScopePlain}).Code)
	assert.Equal(t, http.StatusOK, env.do(http.MethodGet, path, "", "", map[string]string{"Authorization": "Bearer " + patPlain}).Code)
	lowPlain := model.AccessTokenPrefix + "lowpat1234567890"
	lowPat := &model.UserAccessToken{UserId: admin.Id, Name: "low", TokenHash: model.AccessTokenFingerprint(lowPlain), TokenHint: model.AccessTokenHint(lowPlain), ExpiresAt: time.Now().Add(time.Hour).Unix(), CreatedAt: time.Now().Unix()}
	require.NoError(t, lowPat.SetScopes([]string{"profile:read"}))
	require.NoError(t, env.db.Create(lowPat).Error)
	assert.Equal(t, http.StatusForbidden, env.do(http.MethodGet, path, "", "", map[string]string{"X-Admin-Token": lowPlain}).Code)
}
func TestOIDCAdminClientAndSigningKeyRoutes(t *testing.T) {
	env := setupOIDCEnv(t)
	adminHeader := map[string]string{"X-Admin-Token": "admin-token-123"}
	createOIDCTestUser(t, env.db, "oidcadmin", common.RoleAdminUser, "admin-token-123")
	createBody := `{"name":"web","redirect_uris":["https://web.example/cb"],"scopes":["profile"],"client_type":"confidential"}`
	rec := env.do(http.MethodPost, "/api/oidc/clients/", createBody, "application/json", adminHeader)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "client_secret_hash")
	createResp := decodeEnvelope[clientSecretData](t, rec)
	require.True(t, createResp.Success)
	created := createResp.Data.Client
	assert.True(t, strings.HasPrefix(created.ClientID, "oidc_"))
	assert.True(t, strings.HasPrefix(createResp.Data.ClientSecret, "oidc_sec_"))
	assert.Equal(t, []string{"openid", "profile"}, created.Scopes)
	rec = env.do(http.MethodGet, "/api/oidc/clients/", "", "", adminHeader)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "client_secret_hash")
	assert.NotContains(t, rec.Body.String(), createResp.Data.ClientSecret)
	updateBody := `{"name":"web2","redirect_uris":["https://web.example/new"],"scopes":["email"],"enabled":true}`
	rec = env.do(http.MethodPut, "/api/oidc/clients/"+created.ClientID, updateBody, "application/json", adminHeader)
	require.Equal(t, http.StatusOK, rec.Code)
	updateResp := decodeEnvelope[oidcClientResponse](t, rec)
	assert.Equal(t, "web2", updateResp.Data.Name)
	assert.True(t, updateResp.Data.Enabled)
	assert.Equal(t, []string{"openid", "email"}, updateResp.Data.Scopes)
	rec = env.do(http.MethodPost, "/api/oidc/clients/"+created.ClientID+"/rotate_secret", "", "", adminHeader)
	require.Equal(t, http.StatusOK, rec.Code)
	rotateResp := decodeEnvelope[clientSecretData](t, rec)
	require.True(t, rotateResp.Success)
	assert.NotEqual(t, createResp.Data.ClientSecret, rotateResp.Data.ClientSecret)
	_, err := ValidateOIDCClientSecret(created.ClientID, createResp.Data.ClientSecret)
	require.Error(t, err)
	_, err = ValidateOIDCClientSecret(created.ClientID, rotateResp.Data.ClientSecret)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, env.do(http.MethodDelete, "/api/oidc/clients/"+created.ClientID, "", "", adminHeader).Code)
	rec = env.do(http.MethodGet, "/api/oidc/signing-keys/", "", "", adminHeader)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "private_key")
	keyList := decodeEnvelope[[]oidcSigningKeyResponse](t, rec)
	require.True(t, keyList.Success)
	require.Len(t, keyList.Data, 1)
	rec = env.do(http.MethodPost, "/api/oidc/signing-keys/rotate", "", "", adminHeader)
	require.Equal(t, http.StatusOK, rec.Code)
	keyResp := decodeEnvelope[oidcSigningKeyResponse](t, rec)
	require.True(t, keyResp.Success)
	assert.NotEqual(t, keyList.Data[0].Kid, keyResp.Data.Kid)
	assert.True(t, keyResp.Data.Active)
	assert.Equal(t, http.StatusOK, env.do(http.MethodPost, "/api/oidc/signing-keys/"+keyList.Data[0].Kid+"/activate", "", "", adminHeader).Code)
}
func TestOIDCDiscoveryAndAuthorizeTokenFlow(t *testing.T) {
	env := setupOIDCEnv(t)
	user := createOIDCTestUser(t, env.db, "oidcsubject", common.RoleCommonUser, "")
	client, secret, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "web", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid", "profile", "email"}})
	require.NoError(t, err)
	sessionToken := issueOIDCDashboardToken(t, env.db, user)
	authHeaders := map[string]string{"Authorization": "Bearer " + sessionToken}
	rec := env.do(http.MethodGet, "/.well-known/openid-configuration", "", "", map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "idp.example"})
	require.Equal(t, http.StatusOK, rec.Code)
	var discovery map[string]any
	decodeJSON(t, rec, &discovery)
	assert.Equal(t, "https://idp.example", discovery["issuer"])
	assert.Equal(t, "https://idp.example/oauth/token", discovery["token_endpoint"])
	assert.Equal(t, "https://idp.example/.well-known/jwks.json", discovery["jwks_uri"])
	assert.Equal(t, []any{"S256", "plain"}, discovery["code_challenge_methods_supported"])
	rec = env.do(http.MethodGet, "/.well-known/jwks.json", "", "", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var jwksDoc struct {
		Keys []map[string]any `json:"keys"`
	}
	decodeJSON(t, rec, &jwksDoc)
	require.Len(t, jwksDoc.Keys, 1)
	jwk := jwksDoc.Keys[0]
	assert.NotContains(t, jwk, "d")
	verifier := "verifier-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])
	params := url.Values{"response_type": {"code"}, "client_id": {client.ClientID}, "redirect_uri": {"https://client.example/cb"}, "scope": {"openid profile"}, "state": {"st1"}, "nonce": {"n1"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, "/oauth/authorize?"+params.Encode(), "", "", nil).Code)
	browserRec := env.do(http.MethodGet, "/oauth/authorize?"+params.Encode(), "", "", map[string]string{"Accept": "text/html,application/xhtml+xml"})
	require.Equal(t, http.StatusFound, browserRec.Code)
	loginLocation, err := url.Parse(browserRec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/sign-in", loginLocation.Path)
	loginRedirect := loginLocation.Query().Get("redirect")
	assert.True(t, strings.HasPrefix(loginRedirect, "/oauth/authorize?"))
	assert.NotContains(t, loginLocation.String(), "//evil.example")
	evilParams := url.Values{}
	for key, values := range params {
		evilParams[key] = values
	}
	evilParams.Set("redirect", "https://evil.example/steal")
	evilRec := env.do(http.MethodGet, "/oauth/authorize?"+evilParams.Encode(), "", "", map[string]string{"Accept": "text/html"})
	require.Equal(t, http.StatusFound, evilRec.Code)
	evilLocation, err := url.Parse(evilRec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/sign-in", evilLocation.Path)
	assert.True(t, strings.HasPrefix(evilLocation.Query().Get("redirect"), "/oauth/authorize?"))
	assert.NotEqual(t, "https://evil.example/steal", evilLocation.Query().Get("redirect"))
	bad := url.Values{"response_type": {"code"}, "client_id": {client.ClientID}, "redirect_uri": {"https://evil.example/cb"}, "scope": {"openid"}, "state": {"st1"}}
	assert.Equal(t, http.StatusBadRequest, env.do(http.MethodGet, "/oauth/authorize?"+bad.Encode(), "", "", authHeaders).Code)
	code, state := authorizeTestCode(t, env, authHeaders, params)
	assert.Equal(t, "st1", state)
	tokenHeaders := map[string]string{"Authorization": basic(client.ClientID, secret), "X-Forwarded-Proto": "https", "X-Forwarded-Host": "idp.example"}
	rec = env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"https://client.example/cb"}, "code_verifier": {verifier}}, tokenHeaders)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	var tokenResp testTokenResponse
	decodeJSON(t, rec, &tokenResp)
	assert.True(t, strings.HasPrefix(tokenResp.AccessToken, "oidc_at_"))
	assert.True(t, strings.HasPrefix(tokenResp.RefreshToken, "oidc_rt_"))
	assert.Equal(t, "Bearer", tokenResp.TokenType)
	assert.Positive(t, tokenResp.ExpiresIn)
	assert.Equal(t, "openid profile", tokenResp.Scope)
	claims := verifyOIDCIDToken(t, tokenResp.IDToken, jwk)
	assert.Equal(t, "https://idp.example", claims["iss"])
	assert.Equal(t, strconv.Itoa(user.Id), claims["sub"])
	assert.Equal(t, client.ClientID, claims["aud"])
	assert.Equal(t, "n1", claims["nonce"])
	assert.Equal(t, "oidcsubject", claims["preferred_username"])
	assert.Equal(t, "oidcsubject-display", claims["name"])
	assert.Equal(t, "oidcsubject@example.com", claims["email"])
	rec = env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"https://client.example/cb"}, "code_verifier": {verifier}}, tokenHeaders)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var errResp testTokenResponse
	decodeJSON(t, rec, &errResp)
	assert.Equal(t, "invalid_grant", errResp.Error)
}
func TestOIDCUserinfoIntrospectAndRefreshFlow(t *testing.T) {
	env := setupOIDCEnv(t)
	user := createOIDCTestUser(t, env.db, "oidcsubject", common.RoleCommonUser, "")
	client, secret, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "web", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid", "profile", "email"}})
	require.NoError(t, err)
	sessionToken := issueOIDCDashboardToken(t, env.db, user)
	authHeaders := map[string]string{"Authorization": "Bearer " + sessionToken}
	verifier := "verifier-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	digest := sha256.Sum256([]byte(verifier))
	params := url.Values{"response_type": {"code"}, "client_id": {client.ClientID}, "redirect_uri": {"https://client.example/cb"}, "scope": {"openid profile"}, "state": {"s"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"}}
	code, _ := authorizeTestCode(t, env, authHeaders, params)
	clientAuth := map[string]string{"Authorization": basic(client.ClientID, secret)}
	rec := env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {"https://client.example/cb"}, "code_verifier": {verifier}}, clientAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	var tokenResp testTokenResponse
	decodeJSON(t, rec, &tokenResp)
	rec = env.do(http.MethodGet, "/oauth/userinfo", "", "", map[string]string{"Authorization": "Bearer " + tokenResp.AccessToken})
	require.Equal(t, http.StatusOK, rec.Code)
	var userInfo map[string]any
	decodeJSON(t, rec, &userInfo)
	assert.Equal(t, "oidcsubject", userInfo["username"])
	assert.Equal(t, "oidcsubject-display", userInfo["name"])
	assert.Equal(t, "oidcsubject@example.com", userInfo["email"])
	assert.Equal(t, float64(100), userInfo["quota"])
	assert.Equal(t, float64(100), userInfo["remain_quota"])
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, "/oauth/userinfo", "", "", nil).Code)
	rec = env.form("/oauth/introspect", url.Values{"token": {tokenResp.AccessToken}}, clientAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	var introspectResp testIntrospectResponse
	decodeJSON(t, rec, &introspectResp)
	assert.True(t, introspectResp.Active)
	assert.Equal(t, client.ClientID, introspectResp.ClientID)
	assert.Equal(t, "Bearer", introspectResp.TokenType)
	assert.Equal(t, "openid profile", introspectResp.Scope)
	assert.Positive(t, introspectResp.Exp)
	rec = env.form("/oauth/introspect", url.Values{"token": {tokenResp.RefreshToken}, "token_type_hint": {"refresh_token"}}, clientAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	decodeJSON(t, rec, &introspectResp)
	assert.True(t, introspectResp.Active)
	assert.Equal(t, "refresh_token", introspectResp.TokenType)
	rec = env.form("/oauth/introspect", url.Values{"token": {"unknown"}}, clientAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	decodeJSON(t, rec, &introspectResp)
	assert.False(t, introspectResp.Active)
	assert.Equal(t, http.StatusUnauthorized, env.form("/oauth/introspect", url.Values{"token": {tokenResp.AccessToken}}, map[string]string{"Authorization": basic(client.ClientID, "wrong")}).Code)
	rec = env.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokenResp.RefreshToken}, "scope": {"openid email"}}, clientAuth)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var errResp testTokenResponse
	decodeJSON(t, rec, &errResp)
	assert.Equal(t, "invalid_scope", errResp.Error)
	rec = env.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokenResp.RefreshToken}, "scope": {"openid"}}, clientAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	var refreshResp testTokenResponse
	decodeJSON(t, rec, &refreshResp)
	require.NotEqual(t, tokenResp.RefreshToken, refreshResp.RefreshToken)
	require.NotEmpty(t, refreshResp.AccessToken)
	rec = env.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokenResp.RefreshToken}}, clientAuth)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	decodeJSON(t, rec, &errResp)
	assert.Equal(t, "invalid_grant", errResp.Error)
	assert.Equal(t, http.StatusUnauthorized, env.do(http.MethodGet, "/oauth/userinfo", "", "", map[string]string{"Authorization": "Bearer " + refreshResp.AccessToken}).Code)
}
func TestOIDCRevokePublicClientAndErrorPaths(t *testing.T) {
	env := setupOIDCEnv(t)
	user := createOIDCTestUser(t, env.db, "oidcsubject", common.RoleCommonUser, "")
	client, secret, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "web", RedirectURIs: []string{"https://client.example/cb"}, Scopes: []string{"openid", "profile", "email"}})
	require.NoError(t, err)
	publicClient, _, err := CreateOIDCClient(&CreateOIDCClientInput{Name: "public", RedirectURIs: []string{"http://localhost:3000/cb"}, Scopes: []string{"openid", "profile"}, ClientType: "public"})
	require.NoError(t, err)
	sessionToken := issueOIDCDashboardToken(t, env.db, user)
	authHeaders := map[string]string{"Authorization": "Bearer " + sessionToken}
	clientAuth := map[string]string{"Authorization": basic(client.ClientID, secret)}
	verifier := "verifier-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])
	_, revokeAccess, _, err := CreateOIDCToken(&CreateOIDCTokenInput{ClientID: client.ClientID, UserID: user.Id, Subject: strconv.Itoa(user.Id), Scope: "openid profile"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, env.form("/oauth/revoke", url.Values{"token": {revokeAccess}, "token_type_hint": {"access_token"}}, clientAuth).Code)
	rec := env.form("/oauth/introspect", url.Values{"token": {revokeAccess}}, clientAuth)
	var introspectResp testIntrospectResponse
	decodeJSON(t, rec, &introspectResp)
	assert.False(t, introspectResp.Active)
	assert.Equal(t, http.StatusOK, env.form("/oauth/revoke", url.Values{"token": {"unknown"}}, clientAuth).Code)
	assert.Equal(t, http.StatusUnauthorized, env.form("/oauth/revoke", url.Values{"token": {"x"}}, nil).Code)
	plainCode, _ := authorizeTestCode(t, env, authHeaders, url.Values{"response_type": {"code"}, "client_id": {client.ClientID}, "redirect_uri": {"https://client.example/cb"}, "scope": {"openid"}, "state": {"plain"}, "code_challenge": {"plain-verifier"}, "code_challenge_method": {"PLAIN"}})
	rec = env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {plainCode}, "redirect_uri": {"https://client.example/cb"}, "code_verifier": {"plain-verifier"}}, clientAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	publicCode, _ := authorizeTestCode(t, env, authHeaders, url.Values{"response_type": {"code"}, "client_id": {publicClient.ClientID}, "redirect_uri": {"http://localhost:3000/cb"}, "scope": {"openid"}, "state": {"pub"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}})
	rec = env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {publicClient.ClientID}, "code": {publicCode}, "redirect_uri": {"http://localhost:3000/cb"}, "code_verifier": {verifier}}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	rec = env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {"x"}, "redirect_uri": {"http://localhost:3000/cb"}}, map[string]string{"Authorization": basic(publicClient.ClientID, "secret")})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	mismatchCode, err := CreateAuthorizationCode(&CreateAuthorizationCodeInput{ClientID: client.ClientID, UserID: user.Id, RedirectURI: "https://client.example/cb", Scope: "openid"})
	require.NoError(t, err)
	rec = env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {mismatchCode}, "redirect_uri": {"https://client.example/other"}}, clientAuth)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	wrongPKCECode, err := CreateAuthorizationCode(&CreateAuthorizationCodeInput{ClientID: client.ClientID, UserID: user.Id, RedirectURI: "https://client.example/cb", Scope: "openid", CodeChallenge: challenge, CodeChallengeMethod: "S256"})
	require.NoError(t, err)
	rec = env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {wrongPKCECode}, "redirect_uri": {"https://client.example/cb"}, "code_verifier": {"wrong"}}, clientAuth)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, http.StatusBadRequest, env.form("/oauth/token", url.Values{"grant_type": {"password"}}, clientAuth).Code)
	assert.Equal(t, http.StatusUnauthorized, env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {"x"}, "redirect_uri": {"https://client.example/cb"}}, map[string]string{"Authorization": basic(client.ClientID, "wrong")}).Code)
	assert.Equal(t, http.StatusBadRequest, env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}}, clientAuth).Code)
	assert.Equal(t, http.StatusUnauthorized, env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {"x"}, "redirect_uri": {"https://client.example/cb"}}, nil).Code)
	require.NoError(t, DisableOIDCClient(client.ClientID))
	assert.Equal(t, http.StatusUnauthorized, env.form("/oauth/token", url.Values{"grant_type": {"authorization_code"}}, clientAuth).Code)
}
