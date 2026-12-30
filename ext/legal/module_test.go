package legal

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
