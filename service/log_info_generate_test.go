package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// otherValue 取 LogOther 的顶层视图值;本文件用例只断言 public 域字段。
func otherValue(other *model.LogOther, key string) any {
	return other.Snapshot()[key]
}

func TestInjectTieredBillingInfoIncludesRequestRules(t *testing.T) {
	relayInfo := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode: "tiered_expr",
			ExprString:  `(tier("base", p * 2)) * (param("service_tier") == "fast" ? 2 : 1)`,
		},
	}
	requestRules := []billingexpr.RequestRuleTrace{{
		Cond:       `param("service_tier") == "fast"`,
		Multiplier: 2,
		Matched:    true,
	}}

	other := model.NewLogOther()
	InjectTieredBillingInfo(other, relayInfo, &billingexpr.TieredResult{
		MatchedTier:  "base",
		RequestRules: requestRules,
	})

	require.Equal(t, "tiered_expr", otherValue(other, "billing_mode"))
	require.Equal(t, "base", otherValue(other, "matched_tier"))
	require.Equal(t, requestRules, otherValue(other, "request_rules"))
	require.NotEmpty(t, otherValue(other, "expr_b64"))
}

func TestInjectTieredBillingInfoOmitsRequestRulesWhenEmpty(t *testing.T) {
	relayInfo := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode: "tiered_expr",
			ExprString:  `tier("base", p * 2)`,
		},
	}

	other := model.NewLogOther()
	InjectTieredBillingInfo(other, relayInfo, &billingexpr.TieredResult{
		MatchedTier: "base",
	})

	require.Equal(t, "tiered_expr", otherValue(other, "billing_mode"))
	require.Equal(t, "base", otherValue(other, "matched_tier"))
	_, present := other.Snapshot()["request_rules"]
	assert.False(t, present, "request_rules must be absent when no rules matched")
}

func TestInjectTieredBillingInfoNoOpWithoutSnapshot(t *testing.T) {
	other := model.NewLogOther()
	InjectTieredBillingInfo(other, &relaycommon.RelayInfo{}, &billingexpr.TieredResult{MatchedTier: "base"})

	assert.Empty(t, other.Snapshot())
}

func TestInjectTieredBillingInfoIncludesBillingUnit(t *testing.T) {
	fixedPrice := 0.01
	relayInfo := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:          "tiered_expr",
			ExprString:           `tier("request", fixed(0.01))`,
			EstimatedBillingUnit: billingexpr.BillingUnitRequest,
			EstimatedFixedPrice:  &fixedPrice,
			EstimatedTier:        "request",
		},
	}

	other := model.NewLogOther()
	InjectTieredBillingInfo(other, relayInfo, &billingexpr.TieredResult{
		BillingUnit: billingexpr.BillingUnitRequest,
		FixedPrice:  &fixedPrice,
		MatchedTier: "request",
	})

	assert.Equal(t, billingexpr.BillingUnitRequest, otherValue(other, "billing_unit"))
	assert.Equal(t, fixedPrice, otherValue(other, "fixed_price"))
	assert.Equal(t, "request", otherValue(other, "matched_tier"))
}

func TestInjectTieredBillingInfoFallsBackToEstimatedUnitOnError(t *testing.T) {
	fixedPrice := 0.01
	relayInfo := &relaycommon.RelayInfo{
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:          "tiered_expr",
			ExprString:           `tier("request", fixed(0.01))`,
			EstimatedBillingUnit: billingexpr.BillingUnitRequest,
			EstimatedFixedPrice:  &fixedPrice,
			EstimatedTier:        "request",
		},
	}

	other := model.NewLogOther()
	InjectTieredBillingInfo(other, relayInfo, nil)

	assert.Equal(t, billingexpr.BillingUnitRequest, otherValue(other, "billing_unit"))
	assert.Equal(t, fixedPrice, otherValue(other, "fixed_price"))
	assert.Equal(t, "request", otherValue(other, "matched_tier"))
}
