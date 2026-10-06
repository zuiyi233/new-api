// LOCAL-ONLY: authhub 本地二开的产品权益套餐数据模型 (2026-09-10)
package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const (
	ProductPlanFree    = "free"
	ProductPlanCreator = "creator"
	ProductPlanPro     = "pro"
	ProductPlanStudio  = "studio"
)

type ProductEntitlements map[string]interface{}

type ResolvedProductEntitlement struct {
	ProductKey   string              `json:"product_key"`
	PlanKey      string              `json:"plan_key"`
	Status       string              `json:"status"`
	ExpiresAt    int64               `json:"expires_at"`
	SourceType   string              `json:"source_type"`
	SourceId     int                 `json:"source_id"`
	Entitlements ProductEntitlements `json:"entitlements"`
}

func NormalizeProductPlanKey(productKey string, planKey string) string {
	planKey = strings.ToLower(strings.TrimSpace(planKey))
	if strings.TrimSpace(productKey) != common.ProductKeyNovel {
		return planKey
	}
	switch planKey {
	case ProductPlanCreator, ProductPlanPro, ProductPlanStudio:
		return planKey
	default:
		return ProductPlanFree
	}
}

func DefaultProductEntitlements(productKey string, planKey string) ProductEntitlements {
	if strings.TrimSpace(productKey) != common.ProductKeyNovel {
		return ProductEntitlements{}
	}
	switch NormalizeProductPlanKey(productKey, planKey) {
	case ProductPlanStudio:
		return ProductEntitlements{
			"backend_storage_quota_bytes": int64(107374182400),
			"max_projects":                10000,
			"monthly_agent_runs":          10000,
			"max_concurrent_runs":         10,
			"chapter_history_limit":       1000,
			"priority_queue":              true,
			"features": []string{
				"basic_editor",
				"reader",
				"import",
				"basic_export",
				"basic_worldbook",
				"character_info",
				"chapter_history",
				"import_export",
				"relationships",
				"chapter_planning",
				"basic_consistency_check",
				"advanced_memory",
				"batch_export",
				"batch_import_export",
				"advanced_planning",
				"consistency_check",
				"character_arc_tracking",
				"priority_queue",
				"long_context_planning",
				"team_workspace",
				"shared_project_pool",
				"team_audit_log",
			},
		}
	case ProductPlanCreator:
		return ProductEntitlements{
			"backend_storage_quota_bytes": int64(2147483648),
			"max_projects":                20,
			"monthly_agent_runs":          300,
			"max_concurrent_runs":         2,
			"chapter_history_limit":       100,
			"priority_queue":              false,
			"features": []string{
				"basic_editor",
				"reader",
				"import",
				"basic_export",
				"basic_worldbook",
				"character_info",
				"chapter_history",
				"import_export",
				"relationships",
				"chapter_planning",
				"basic_consistency_check",
			},
		}
	case ProductPlanPro:
		return ProductEntitlements{
			"backend_storage_quota_bytes": int64(21474836480),
			"max_projects":                1000,
			"monthly_agent_runs":          3000,
			"max_concurrent_runs":         5,
			"chapter_history_limit":       500,
			"priority_queue":              true,
			"features": []string{
				"basic_editor",
				"reader",
				"import",
				"basic_export",
				"basic_worldbook",
				"character_info",
				"chapter_history",
				"import_export",
				"relationships",
				"chapter_planning",
				"basic_consistency_check",
				"advanced_memory",
				"batch_export",
				"batch_import_export",
				"advanced_planning",
				"consistency_check",
				"character_arc_tracking",
				"priority_queue",
				"long_context_planning",
			},
		}
	default:
		return ProductEntitlements{
			"backend_storage_quota_bytes": int64(104857600),
			"max_projects":                2,
			"monthly_agent_runs":          30,
			"max_concurrent_runs":         1,
			"chapter_history_limit":       10,
			"priority_queue":              false,
			"features": []string{
				"basic_editor",
				"reader",
				"import",
				"basic_export",
				"basic_worldbook",
				"character_info",
			},
		}
	}
}

func MergeProductEntitlements(productKey string, planKey string, overrides ProductEntitlements) ProductEntitlements {
	merged := DefaultProductEntitlements(productKey, planKey)
	for key, value := range overrides {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		merged[key] = value
	}
	return merged
}

func ProductEntitlementsFromJSON(productKey string, planKey string, raw string) (ProductEntitlements, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultProductEntitlements(productKey, planKey), nil
	}
	values := ProductEntitlements{}
	if err := common.UnmarshalJsonStr(raw, &values); err != nil {
		return nil, err
	}
	return MergeProductEntitlements(productKey, planKey, values), nil
}

func ProductEntitlementsToJSON(entitlements ProductEntitlements) (string, error) {
	if entitlements == nil {
		entitlements = ProductEntitlements{}
	}
	data, err := common.Marshal(entitlements)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func NormalizeProductEntitlementFields(productKey string, planKey string, entitlementsJSON string) (string, string, error) {
	productKey = strings.TrimSpace(productKey)
	if productKey == "" {
		productKey = common.ProductKeyNovel
	}
	planKey = NormalizeProductPlanKey(productKey, planKey)
	entitlements, err := ProductEntitlementsFromJSON(productKey, planKey, entitlementsJSON)
	if err != nil {
		return "", "", err
	}
	normalizedJSON, err := ProductEntitlementsToJSON(entitlements)
	if err != nil {
		return "", "", err
	}
	return planKey, normalizedJSON, nil
}

func ResolveUserProductEntitlement(userId int, productKey string) (*ResolvedProductEntitlement, bool, error) {
	entitlements, err := GetUserProductEntitlements(userId)
	if err != nil {
		return nil, false, err
	}
	for _, entitlement := range entitlements {
		if entitlement == nil || entitlement.ProductKey != productKey || !entitlement.IsActive() {
			continue
		}
		resolved, err := entitlement.Resolve()
		if err != nil {
			return nil, false, err
		}
		return resolved, true, nil
	}
	return nil, false, nil
}

func (entitlement *UserProductEntitlement) Resolve() (*ResolvedProductEntitlement, error) {
	if entitlement == nil {
		return nil, errors.New("产品资格不能为空")
	}
	planKey := NormalizeProductPlanKey(entitlement.ProductKey, entitlement.PlanKey)
	entitlements, err := ProductEntitlementsFromJSON(entitlement.ProductKey, planKey, entitlement.EntitlementsJSON)
	if err != nil {
		return nil, err
	}
	status := "inactive"
	if entitlement.IsActive() {
		status = "active"
	}
	return &ResolvedProductEntitlement{
		ProductKey:   entitlement.ProductKey,
		PlanKey:      planKey,
		Status:       status,
		ExpiresAt:    entitlement.ExpiresAt,
		SourceType:   entitlement.SourceType,
		SourceId:     entitlement.SourceId,
		Entitlements: entitlements,
	}, nil
}
