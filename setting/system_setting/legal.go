package system_setting

import "github.com/QuantumNous/new-api/setting/config"

type LegalSettings struct {
	UserAgreement        string `json:"user_agreement"`
	PrivacyPolicy        string `json:"privacy_policy"`
	RefundPolicy         string `json:"refund_policy"`
	UsagePolicy          string `json:"usage_policy"`
	ServiceSpecificTerms string `json:"service_specific_terms"`
}

var defaultLegalSettings = LegalSettings{
	UserAgreement:        "",
	PrivacyPolicy:        "",
	RefundPolicy:         "",
	UsagePolicy:          "",
	ServiceSpecificTerms: "",
}

func init() {
	config.GlobalConfig.Register("legal", &defaultLegalSettings)
}

func GetLegalSettings() *LegalSettings {
	return &defaultLegalSettings
}
