package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func performOIDCAdminRequest(t *testing.T, router *gin.Engine, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

// LOCAL-ADAPT: 上游 rc.41 会话基座为无状态 dashboard JWT/PAT，不再有 gin cookie
// session。会话分支改用 Authorization 头内的 dashboard 身份（与 auth_test.go 同款
// 夹具），X-Admin-Token 回退单独覆盖。
func setupOIDCAdminMiddlewareTest(t *testing.T) {
	t.Helper()
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousType := common.MainDatabaseType()
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.UserAccessToken{}, &model.Option{}))
	model.DB = db
	model.LOG_DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "oidc-admin-middleware-test-secret"
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Add(time.Hour).Unix()))
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetMainDatabaseType(previousType)
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})
}

func createOIDCAdminUser(t *testing.T, username string, role int, token string) *model.User {
	t.Helper()
	user := &model.User{
		Username: username, Password: "password-placeholder", Role: role,
		Status: common.UserStatusEnabled, Group: "default", AccessToken: &token, AuthVersion: 1,
		AffCode: "oidc-admin-aff-" + username,
	}
	require.NoError(t, model.DB.Create(user).Error)
	return user
}

func TestOIDCAdminTokenAuthAllowsDashboardAdminSession(t *testing.T) {
	setupOIDCAdminMiddlewareTest(t)
	user := createOIDCAdminUser(t, "oidc-root", common.RoleRootUser, "")
	identity := service.AuthIdentity{UserID: user.Id, SessionID: "oidc-session-1", UserAuthVersion: user.AuthVersion, SessionVersion: 1}
	accessToken, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.UserSession{
		SID: identity.SessionID, UserID: user.Id, Version: 1,
		UserAuthVersion: user.AuthVersion, Status: model.UserSessionStatusActive,
		RefreshHash: "r", LoginMethod: "password", ExpiresAt: time.Now().Add(time.Hour).Unix(),
		CreatedAt: time.Now().Unix(), LastActiveAt: time.Now().Unix(),
	}).Error)

	router := gin.New()
	router.GET("/oidc", OIDCAdminTokenAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"user_id": c.GetInt("oidc_admin_user_id"),
		})
	})
	request := httptest.NewRequest(http.MethodGet, "/oidc", nil)
	request.Header.Set("Authorization", "Bearer "+accessToken)
	recorder := performOIDCAdminRequest(t, router, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Success bool `json:"success"`
		UserID  int  `json:"user_id"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	if !response.Success {
		t.Fatalf("expected success=true, got false")
	}
	if response.UserID != user.Id {
		t.Fatalf("expected user_id=%d, got %d", user.Id, response.UserID)
	}
}

func TestOIDCAdminTokenAuthAllowsXAdminTokenFallback(t *testing.T) {
	setupOIDCAdminMiddlewareTest(t)
	createOIDCAdminUser(t, "oidc-xadmin", common.RoleAdminUser, "opaque.x-admin-token")

	router := gin.New()
	router.GET("/oidc", OIDCAdminTokenAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"user_id": c.GetInt("oidc_admin_user_id"),
		})
	})
	request := httptest.NewRequest(http.MethodGet, "/oidc", nil)
	request.Header.Set("X-Admin-Token", "opaque.x-admin-token")
	recorder := performOIDCAdminRequest(t, router, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Success bool `json:"success"`
		UserID  int  `json:"user_id"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	if !response.Success {
		t.Fatalf("expected success=true, got false")
	}
	if response.UserID <= 0 {
		t.Fatalf("expected a valid user_id, got %d", response.UserID)
	}
}

func TestOIDCAdminTokenAuthRejectsXAdminTokenForNonAdmin(t *testing.T) {
	setupOIDCAdminMiddlewareTest(t)
	createOIDCAdminUser(t, "oidc-user", common.RoleCommonUser, "opaque.user-token")

	router := gin.New()
	router.GET("/oidc", OIDCAdminTokenAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	request := httptest.NewRequest(http.MethodGet, "/oidc", nil)
	request.Header.Set("X-Admin-Token", "opaque.user-token")
	recorder := performOIDCAdminRequest(t, router, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestOIDCAdminTokenAuthRejectsMissingCredential(t *testing.T) {
	setupOIDCAdminMiddlewareTest(t)
	router := gin.New()
	router.GET("/oidc", OIDCAdminTokenAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	recorder := performOIDCAdminRequest(t, router, httptest.NewRequest(http.MethodGet, "/oidc", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d body=%s", recorder.Code, recorder.Body.String())
	}
}
