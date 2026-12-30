package legal

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

const (
	UserAgreementOption        = "legal.user_agreement"
	PrivacyPolicyOption        = "legal.privacy_policy"
	RefundPolicyOption         = "legal.refund_policy"
	UsagePolicyOption          = "legal.usage_policy"
	ServiceSpecificTermsOption = "legal.service_specific_terms"
)

type publicContentResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

type enabledLegalDocuments struct {
	UserAgreement        bool `json:"user_agreement"`
	PrivacyPolicy        bool `json:"privacy_policy"`
	RefundPolicy         bool `json:"refund_policy"`
	UsagePolicy          bool `json:"usage_policy"`
	ServiceSpecificTerms bool `json:"service_specific_terms"`
}

type legalDocuments struct {
	UserAgreement        string `json:"user_agreement"`
	PrivacyPolicy        string `json:"privacy_policy"`
	RefundPolicy         string `json:"refund_policy"`
	UsagePolicy          string `json:"usage_policy"`
	ServiceSpecificTerms string `json:"service_specific_terms"`
}

type updateLegalDocumentsRequest struct {
	RefundPolicy         *string `json:"refund_policy"`
	UsagePolicy          *string `json:"usage_policy"`
	ServiceSpecificTerms *string `json:"service_specific_terms"`
}

type legalDocumentUpdate struct {
	key   string
	value string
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
	api.GET("/ext/legal/enabled", handleEnabledDocuments)

	admin := api.Group("/ext/legal")
	admin.Use(middleware.AdminAuth())
	admin.GET("/documents", handleGetDocuments)
	admin.PUT("/documents", middleware.RootAuth(), handleUpdateDocuments)
}

const internalLegalHintMarker = "后台配置时应作为"

func publicLegalContent(content string) string {
	lines := strings.Split(content, "\n")
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.Contains(line, internalLegalHintMarker) {
			continue
		}
		filtered = append(filtered, line)
	}
	return strings.TrimSpace(strings.Join(filtered, "\n"))
}

func handlePolicy(optionKey string) gin.HandlerFunc {
	return func(c *gin.Context) {
		common.OptionMapRWMutex.RLock()
		content := common.OptionMap[optionKey]
		common.OptionMapRWMutex.RUnlock()
		serveRevalidatedJSON(c, publicLegalContent(content))
	}
}

func readLegalDocuments() legalDocuments {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return legalDocuments{
		UserAgreement:        common.OptionMap[UserAgreementOption],
		PrivacyPolicy:        common.OptionMap[PrivacyPolicyOption],
		RefundPolicy:         common.OptionMap[RefundPolicyOption],
		UsagePolicy:          common.OptionMap[UsagePolicyOption],
		ServiceSpecificTerms: common.OptionMap[ServiceSpecificTermsOption],
	}
}

func handleEnabledDocuments(c *gin.Context) {
	documents := readLegalDocuments()
	common.ApiSuccess(c, enabledLegalDocuments{
		UserAgreement:        strings.TrimSpace(documents.UserAgreement) != "",
		PrivacyPolicy:        strings.TrimSpace(documents.PrivacyPolicy) != "",
		RefundPolicy:         strings.TrimSpace(documents.RefundPolicy) != "",
		UsagePolicy:          strings.TrimSpace(documents.UsagePolicy) != "",
		ServiceSpecificTerms: strings.TrimSpace(documents.ServiceSpecificTerms) != "",
	})
}

func handleGetDocuments(c *gin.Context) {
	common.ApiSuccess(c, readLegalDocuments())
}

func handleUpdateDocuments(c *gin.Context) {
	var request updateLegalDocumentsRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	updates := make([]legalDocumentUpdate, 0, 3)
	if request.RefundPolicy != nil {
		updates = append(updates, legalDocumentUpdate{key: RefundPolicyOption, value: *request.RefundPolicy})
	}
	if request.UsagePolicy != nil {
		updates = append(updates, legalDocumentUpdate{key: UsagePolicyOption, value: *request.UsagePolicy})
	}
	if request.ServiceSpecificTerms != nil {
		updates = append(updates, legalDocumentUpdate{key: ServiceSpecificTermsOption, value: *request.ServiceSpecificTerms})
	}
	if len(updates) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if model.DB == nil {
		common.ApiErrorT(c, "Database is not initialized")
		return
	}
	for _, update := range updates {
		if err := model.UpdateOption(update.key, update.value); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	common.ApiSuccess(c, readLegalDocuments())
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
