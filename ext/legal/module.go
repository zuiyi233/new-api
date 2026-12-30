package legal

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"

	"github.com/gin-gonic/gin"
)

const (
	RefundPolicyOption         = "legal.refund_policy"
	UsagePolicyOption          = "legal.usage_policy"
	ServiceSpecificTermsOption = "legal.service_specific_terms"
)

type publicContentResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "legal"
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	api.GET("/refund-policy", handlePolicy(RefundPolicyOption))
	api.GET("/usage-policy", handlePolicy(UsagePolicyOption))
	api.GET("/service-specific-terms", handlePolicy(ServiceSpecificTermsOption))
}

func handlePolicy(optionKey string) gin.HandlerFunc {
	return func(c *gin.Context) {
		common.OptionMapRWMutex.RLock()
		content := common.OptionMap[optionKey]
		common.OptionMapRWMutex.RUnlock()
		serveRevalidatedJSON(c, content)
	}
}

func serveRevalidatedJSON(c *gin.Context, content string) {
	body, err := common.Marshal(publicContentResponse{Success: true, Data: content})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	etag := common.ETagFor("public-content", content)
	c.Header("ETag", etag)
	c.Header("Cache-Control", "no-cache")
	c.Header("Vary", "Accept-Encoding")
	if common.ETagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}
