package legal

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestLegalPolicyRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	common.OptionMapRWMutex.Lock()
	prev := common.OptionMap
	common.OptionMap = map[string]string{
		RefundPolicyOption:         "# Refund",
		UsagePolicyOption:          "# Usage",
		ServiceSpecificTermsOption: "# Terms",
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = prev
		common.OptionMapRWMutex.Unlock()
	})

	router := gin.New()
	New().RegisterAPIRoutes(router.Group("/api"))
	for path, want := range map[string]string{
		"/api/refund-policy":          "# Refund",
		"/api/usage-policy":           "# Usage",
		"/api/service-specific-terms": "# Terms",
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Success bool   `json:"success"`
			Data    string `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		assert.True(t, body.Success)
		assert.Equal(t, want, body.Data)
		etag := w.Header().Get("ETag")
		require.NotEmpty(t, etag)
		req2 := httptest.NewRequest(http.MethodGet, path, nil)
		req2.Header.Set("If-None-Match", etag)
		w2 := httptest.NewRecorder()
		router.ServeHTTP(w2, req2)
		assert.Equal(t, http.StatusNotModified, w2.Code)
	}
}

func TestLegalPublicContentFiltersInternalHints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	preserveLegalOptionMap(t)
	rawRefund := "  # Refund\n\nPublic line\n后台配置时应作为内部运营提示\nTail line  \n"
	replaceLegalOptionMap(map[string]string{
		RefundPolicyOption:         rawRefund,
		UsagePolicyOption:          "后台配置时应作为",
		ServiceSpecificTermsOption: " \n\t ",
	})
	router := gin.New()
	New().RegisterAPIRoutes(router.Group("/api"))
	fetchPolicy := func(path string) (string, string) {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code)
		var body publicContentResponse
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		require.True(t, body.Success)
		etag := w.Header().Get("ETag")
		require.NotEmpty(t, etag)
		return body.Data, etag
	}

	const wantRefund = "# Refund\n\nPublic line\nTail line"
	refund, refundETag := fetchPolicy("/api/refund-policy")
	assert.Equal(t, wantRefund, refund)
	assert.Equal(t, common.ETagFor("public-content", wantRefund), refundETag)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/refund-policy", nil)
	req.Header.Set("If-None-Match", refundETag)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotModified, w.Code)

	replaceLegalOptionMap(map[string]string{
		RefundPolicyOption: "  # Refund\n\nPublic line\n后台配置时应作为另一条内部提示\nTail line  \n",
	})
	sameRefund, sameETag := fetchPolicy("/api/refund-policy")
	assert.Equal(t, wantRefund, sameRefund)
	assert.Equal(t, refundETag, sameETag)

	replaceLegalOptionMap(map[string]string{
		RefundPolicyOption:         "# Refund\n\nChanged public line",
		UsagePolicyOption:          "后台配置时应作为",
		ServiceSpecificTermsOption: " \n\t ",
	})
	changedRefund, changedETag := fetchPolicy("/api/refund-policy")
	assert.Equal(t, "# Refund\n\nChanged public line", changedRefund)
	assert.NotEqual(t, refundETag, changedETag)

	usage, _ := fetchPolicy("/api/usage-policy")
	assert.Equal(t, "", usage)
	terms, _ := fetchPolicy("/api/service-specific-terms")
	assert.Equal(t, "", terms)

	enabledRecorder := httptest.NewRecorder()
	router.ServeHTTP(enabledRecorder, httptest.NewRequest(http.MethodGet, "/api/ext/legal/enabled", nil))
	require.Equal(t, http.StatusOK, enabledRecorder.Code)
	var enabledBody struct {
		Success bool            `json:"success"`
		Data    map[string]bool `json:"data"`
	}
	require.NoError(t, common.Unmarshal(enabledRecorder.Body.Bytes(), &enabledBody))
	require.True(t, enabledBody.Success)
	assert.True(t, enabledBody.Data["usage_policy"])
	assert.False(t, enabledBody.Data["service_specific_terms"])
}

func TestLegalAdminWriteRequiresRootAuth(t *testing.T) {
	db := setupLegalTestDB(t)
	preserveLegalOptionMap(t)
	rawRefund := "# Refund\n\nPublic line\n后台配置时应作为内部运营提示\n"
	replaceLegalOptionMap(map[string]string{
		RefundPolicyOption:         rawRefund,
		UsagePolicyOption:          "usage",
		ServiceSpecificTermsOption: "terms",
	})
	require.NoError(t, i18n.Init())
	previousSecret := common.SessionSecret
	common.SessionSecret = "legal-root-auth-test-secret"
	t.Cleanup(func() { common.SessionSecret = previousSecret })

	createUser := func(username string, role int) model.User {
		user := model.User{
			Username:    username,
			Password:    "password123",
			Role:        role,
			Status:      common.UserStatusEnabled,
			Group:       "default",
			AuthVersion: 1,
			AffCode:     "AFF" + username,
		}
		require.NoError(t, db.Create(&user).Error)
		return user
	}
	admin := createUser("legal-admin", common.RoleAdminUser)
	root := createUser("legal-root", common.RoleRootUser)
	adminBundle, err := service.CreateLoginSession(admin.Id, "password", "127.0.0.1", "legal-test")
	require.NoError(t, err)
	rootBundle, err := service.CreateLoginSession(root.Id, "password", "127.0.0.1", "legal-test")
	require.NoError(t, err)

	router := gin.New()
	New().RegisterAPIRoutes(router.Group("/api"))
	request := func(method, target, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	adminGet := request(http.MethodGet, "/api/ext/legal/documents", adminBundle.AccessToken, "")
	assert.Equal(t, http.StatusForbidden, adminGet.Code)

	rootGet := request(http.MethodGet, "/api/ext/legal/documents", rootBundle.AccessToken, "")
	require.Equal(t, http.StatusOK, rootGet.Code, rootGet.Body.String())
	var getBody struct {
		Success bool              `json:"success"`
		Data    map[string]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rootGet.Body.Bytes(), &getBody))
	require.True(t, getBody.Success)
	assert.Equal(t, rawRefund, getBody.Data["refund_policy"])

	adminWrite := request(http.MethodPut, "/api/ext/legal/documents", adminBundle.AccessToken, `{"refund_policy":"admin change"}`)
	assert.Equal(t, http.StatusForbidden, adminWrite.Code)
	assert.Equal(t, rawRefund, readLegalDocuments().RefundPolicy)

	rootWrite := request(http.MethodPut, "/api/ext/legal/documents", rootBundle.AccessToken, `{"refund_policy":"root updated"}`)
	require.Equal(t, http.StatusOK, rootWrite.Code, rootWrite.Body.String())
	var rootBody struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rootWrite.Body.Bytes(), &rootBody))
	require.True(t, rootBody.Success, rootBody.Message)
	assert.Equal(t, "root updated", rootBody.Data["refund_policy"])
	assert.Equal(t, "root updated", readLegalDocuments().RefundPolicy)
	var stored model.Option
	require.NoError(t, db.First(&stored, "key = ?", RefundPolicyOption).Error)
	assert.Equal(t, "root updated", stored.Value)
}

func TestLegalEnabledRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	preserveLegalOptionMap(t)
	router := gin.New()
	New().RegisterAPIRoutes(router.Group("/api"))

	replaceLegalOptionMap(map[string]string{
		UserAgreementOption:        "agreement",
		PrivacyPolicyOption:        "privacy",
		RefundPolicyOption:         "refund",
		UsagePolicyOption:          "usage",
		ServiceSpecificTermsOption: " \n ",
	})
	readEnabled := func() map[string]bool {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/ext/legal/enabled", nil))
		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Success bool            `json:"success"`
			Data    map[string]bool `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		require.True(t, body.Success)
		return body.Data
	}

	assert.Equal(t, map[string]bool{
		"user_agreement":         true,
		"privacy_policy":         true,
		"refund_policy":          true,
		"usage_policy":           true,
		"service_specific_terms": false,
	}, readEnabled())

	replaceLegalOptionMap(map[string]string{})
	assert.Equal(t, map[string]bool{
		"user_agreement":         false,
		"privacy_policy":         false,
		"refund_policy":          false,
		"usage_policy":           false,
		"service_specific_terms": false,
	}, readEnabled())
}

func TestLegalAdminRoutesRequireAdminAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	preserveLegalOptionMap(t)
	replaceLegalOptionMap(map[string]string{
		RefundPolicyOption: "unchanged refund",
	})
	router := gin.New()
	New().RegisterAPIRoutes(router.Group("/api"))
	New().RegisterAPIRoutes(nil)

	routes := make(map[string]bool)
	for _, route := range router.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	for _, want := range []string{
		"GET /api/refund-policy",
		"GET /api/usage-policy",
		"GET /api/service-specific-terms",
		"GET /api/ext/legal/enabled",
		"GET /api/ext/legal/documents",
		"PUT /api/ext/legal/documents",
	} {
		assert.True(t, routes[want], want)
	}

	for _, method := range []string{http.MethodGet, http.MethodPut} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/ext/legal/documents", strings.NewReader(`{"refund_policy":"unauthorized"}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		assert.Contains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, w.Code)
	}
	assert.Equal(t, "unchanged refund", readLegalDocuments().RefundPolicy)
}

func TestLegalDocumentsUpdatePersistsAndReloadsFromDatabase(t *testing.T) {
	db := setupLegalTestDB(t)
	preserveLegalOptionMap(t)
	initial := map[string]string{
		UserAgreementOption:        "old agreement",
		PrivacyPolicyOption:        "old privacy",
		RefundPolicyOption:         "old refund",
		UsagePolicyOption:          "old usage",
		ServiceSpecificTermsOption: "old terms",
	}
	replaceLegalOptionMap(initial)

	router := gin.New()
	New().RegisterAPIRoutes(router.Group("/api"))
	fetchPolicy := func(path string) (string, string) {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code)
		var body publicContentResponse
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		require.True(t, body.Success)
		etag := w.Header().Get("ETag")
		require.NotEmpty(t, etag)
		return body.Data, etag
	}

	oldRefund, oldETag := fetchPolicy("/api/refund-policy")
	require.Equal(t, "old refund", oldRefund)

	getResp := callLegalHandler(t, http.MethodGet, "/api/ext/legal/documents", "", handleGetDocuments)
	var documentsBody struct {
		Success bool              `json:"success"`
		Data    map[string]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(getResp.Body.Bytes(), &documentsBody))
	require.True(t, documentsBody.Success)
	assert.Equal(t, map[string]string{
		"user_agreement":         "old agreement",
		"privacy_policy":         "old privacy",
		"refund_policy":          "old refund",
		"usage_policy":           "old usage",
		"service_specific_terms": "old terms",
	}, documentsBody.Data)

	emptyResp := callLegalHandler(t, http.MethodPut, "/api/ext/legal/documents", `{}`, handleUpdateDocuments)
	var errorBody struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(emptyResp.Body.Bytes(), &errorBody))
	assert.False(t, errorBody.Success)
	assert.NotEmpty(t, errorBody.Message)

	newRefund := "# Refund\n\nUpdated refund content"
	newUsage := "# Usage\n\nUpdated usage content"
	newTerms := "# Terms\n\nUpdated terms content"
	payload, err := common.Marshal(map[string]string{
		"refund_policy":          newRefund,
		"usage_policy":           newUsage,
		"service_specific_terms": newTerms,
	})
	require.NoError(t, err)
	updateResp := callLegalHandler(t, http.MethodPut, "/api/ext/legal/documents", string(payload), handleUpdateDocuments)
	var updateBody struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(updateResp.Body.Bytes(), &updateBody))
	require.True(t, updateBody.Success, updateBody.Message)
	assert.Equal(t, map[string]string{
		"user_agreement":         "old agreement",
		"privacy_policy":         "old privacy",
		"refund_policy":          newRefund,
		"usage_policy":           newUsage,
		"service_specific_terms": newTerms,
	}, updateBody.Data)

	for key, want := range map[string]string{
		RefundPolicyOption:         newRefund,
		UsagePolicyOption:          newUsage,
		ServiceSpecificTermsOption: newTerms,
	} {
		var stored model.Option
		require.NoError(t, db.First(&stored, "key = ?", key).Error)
		assert.Equal(t, want, stored.Value)
	}

	var syncTasks int64
	require.NoError(t, db.Model(&model.SystemTask{}).Where("type = ?", model.SyncTaskType(model.SyncTopicOptions)).Count(&syncTasks).Error)
	assert.Equal(t, int64(3), syncTasks)

	currentRefund, currentETag := fetchPolicy("/api/refund-policy")
	assert.Equal(t, newRefund, currentRefund)
	assert.NotEqual(t, oldETag, currentETag)

	replaceLegalOptionMap(initial)
	staleRefund, staleETag := fetchPolicy("/api/refund-policy")
	assert.Equal(t, "old refund", staleRefund)
	assert.Equal(t, oldETag, staleETag)

	require.NoError(t, model.LoadOptionsFromDatabase())
	reloadedRefund, reloadedETag := fetchPolicy("/api/refund-policy")
	assert.Equal(t, newRefund, reloadedRefund)
	assert.Equal(t, currentETag, reloadedETag)
	assert.NotEqual(t, oldETag, reloadedETag)
	reloadedUsage, _ := fetchPolicy("/api/usage-policy")
	assert.Equal(t, newUsage, reloadedUsage)
	reloadedTerms, _ := fetchPolicy("/api/service-specific-terms")
	assert.Equal(t, newTerms, reloadedTerms)

	clearResp := callLegalHandler(t, http.MethodPut, "/api/ext/legal/documents", `{"service_specific_terms":""}`, handleUpdateDocuments)
	var clearBody struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(clearResp.Body.Bytes(), &clearBody))
	require.True(t, clearBody.Success, clearBody.Message)
	assert.Equal(t, "", clearBody.Data["service_specific_terms"])
	assert.Equal(t, newRefund, clearBody.Data["refund_policy"])
	assert.Equal(t, newUsage, clearBody.Data["usage_policy"])
	assert.Equal(t, "old agreement", clearBody.Data["user_agreement"])
	assert.Equal(t, "old privacy", clearBody.Data["privacy_policy"])
	var cleared model.Option
	require.NoError(t, db.First(&cleared, "key = ?", ServiceSpecificTermsOption).Error)
	assert.Equal(t, "", cleared.Value)
	clearedContent, _ := fetchPolicy("/api/service-specific-terms")
	assert.Equal(t, "", clearedContent)
}

func preserveLegalOptionMap(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previous
		common.OptionMapRWMutex.Unlock()
	})
}

func replaceLegalOptionMap(values map[string]string) {
	common.OptionMapRWMutex.Lock()
	common.OptionMap = maps.Clone(values)
	common.OptionMapRWMutex.Unlock()
}

func callLegalHandler(t *testing.T, method string, target string, body string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	c.Request = httptest.NewRequest(method, target, reader)
	if body != "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	handler(c)
	return w
}

func setupLegalTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "legal.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.Option{},
		&model.SystemTask{},
		&model.User{},
		&model.UserSession{},
		&model.AuditLog{},
	))

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedisEnabled := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled = previousRedisEnabled
		_ = sqlDB.Close()
	})
	return db
}
