package peak_setting_test

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/peak_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// applyPeakSetting writes a configuration through the same reflection path the
// option controller uses, then republishes the hot-path snapshot.
func applyPeakSetting(t *testing.T, values map[string]string) {
	t.Helper()
	instance := config.GlobalConfig.Get("peak_setting")
	require.NotNil(t, instance, "peak_setting must be registered with the config manager")
	require.NoError(t, config.UpdateConfigFromMap(instance, values))
	peak_setting.Reload()
}

func restorePeakSetting(t *testing.T) {
	t.Helper()
	previous := peak_setting.Get()
	windows, err := common.Marshal(previous.Windows)
	require.NoError(t, err)
	t.Cleanup(func() {
		applyPeakSetting(t, map[string]string{
			"enabled":  common.Interface2String(previous.Enabled),
			"timezone": previous.Timezone,
			"windows":  string(windows),
		})
	})
}

func tokenUsageExpr(t *testing.T, model string) string {
	t.Helper()
	expression, ok := billing_setting.GetBuiltinBillingExpr(model)
	require.True(t, ok, "model %s must have a built-in expression", model)
	return expression
}

// TestBuiltinDeepSeekExprFollowsSharedPeakWindow proves the built-in DeepSeek
// expressions read the shared window instead of restating it: the test moves
// the window to a slot the original hardcoded expression never treated as peak,
// and checks billing follows. Without the shared peak() the first assertion
// would bill off-peak and the second would bill peak, i.e. exactly the drift
// this feature exists to prevent.
func TestBuiltinDeepSeekExprFollowsSharedPeakWindow(t *testing.T) {
	restorePeakSetting(t)
	applyPeakSetting(t, map[string]string{
		"enabled":  "true",
		"timezone": "Asia/Shanghai",
		"windows":  `[{"days":[3],"start":"03:00","end":"04:00"}]`,
	})

	expression := tokenUsageExpr(t, "deepseek-v4-flash")
	cst := time.FixedZone("CST", 8*3600)

	inWindow := time.Date(2026, 11, 4, 3, 30, 0, 0, cst) // Wednesday
	_, trace, err := billingexpr.RunExprAt(expression, billingexpr.TokenParams{P: 1000}, billingexpr.RequestInput{}, inWindow)
	require.NoError(t, err)
	assert.Equal(t, "peak", trace.MatchedTier, "inside the configured window bills peak")

	// 09:30 Wednesday is inside the original hardcoded window and outside the
	// one configured here.
	outsideWindow := time.Date(2026, 11, 4, 9, 30, 0, 0, cst)
	_, trace, err = billingexpr.RunExprAt(expression, billingexpr.TokenParams{P: 1000}, billingexpr.RequestInput{}, outsideWindow)
	require.NoError(t, err)
	assert.Equal(t, "off_peak", trace.MatchedTier, "outside the configured window bills off-peak")
}

// TestBuiltinDeepSeekTierMatchesRouterForWholeWeek walks a full week hour by
// hour and asserts the billed tier and the router's peak verdict agree at every
// point. This is the 168-point reconciliation the design requires before the
// window can be trusted for both routing and billing.
func TestBuiltinDeepSeekTierMatchesRouterForWholeWeek(t *testing.T) {
	restorePeakSetting(t)
	applyPeakSetting(t, map[string]string{
		"enabled":  "true",
		"timezone": "Asia/Shanghai",
		"windows":  `[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"},{"days":[1,2,3,4,5],"start":"14:00","end":"18:00"}]`,
	})

	cst := time.FixedZone("CST", 8*3600)
	// 2026-11-02 is a Monday; the week covers every weekday position.
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, cst)
	for hour := range 168 {
		at := start.Add(time.Duration(hour) * time.Hour)
		for _, model := range []string{"deepseek-v4-flash", "deepseek-v4-pro"} {
			_, trace, err := billingexpr.RunExprAt(tokenUsageExpr(t, model), billingexpr.TokenParams{P: 1000}, billingexpr.RequestInput{}, at)
			require.NoError(t, err)
			want := "off_peak"
			if peak_setting.IsPeakAt(at) {
				want = "peak"
			}
			require.Equal(t, want, trace.MatchedTier, "%s at %s", model, at.Format(time.RFC3339))
		}
	}
}

// TestPeakSettingRejectsBrokenWindows guards the save path: an invalid window
// would otherwise silently stop the router from ever matching peak.
func TestPeakSettingRejectsBrokenWindows(t *testing.T) {
	assert.Error(t, peak_setting.ValidateTimezone(""))
	assert.Error(t, peak_setting.ValidateTimezone("Mars/Olympus"))
	assert.NoError(t, peak_setting.ValidateTimezone(" Asia/Shanghai "))

	assert.Error(t, peak_setting.ValidateWindowsJSON(`not json`))
	assert.Error(t, peak_setting.ValidateWindowsJSON(`[{"start":"9","end":"18:00"}]`))
	assert.Error(t, peak_setting.ValidateWindowsJSON(`[{"start":"09:00","end":"18:00","days":[7]}]`))
	assert.NoError(t, peak_setting.ValidateWindowsJSON(`[{"start":"09:00","end":"12:00","days":[1,2,3,4,5]}]`))
	assert.NoError(t, peak_setting.ValidateWindowsJSON(`[]`))
}

// TestPeakWindowBoundaries pins the exact minute semantics the router and the
// expression share: start is inclusive, end is exclusive, and an overnight
// window belongs to its start day.
func TestPeakWindowBoundaries(t *testing.T) {
	restorePeakSetting(t)
	type testCase struct {
		name    string
		now     time.Time
		windows string
		peak    bool
	}
	cst := time.FixedZone("CST", 8*3600)
	window := `[{"days":[1],"start":"09:00","end":"12:00"}]`

	cases := []testCase{
		{name: "start is inclusive", now: time.Date(2026, 11, 2, 9, 0, 0, 0, cst), windows: window, peak: true},
		{name: "end is exclusive", now: time.Date(2026, 11, 2, 12, 0, 0, 0, cst), windows: window, peak: false},
		{name: "last minute inside", now: time.Date(2026, 11, 2, 11, 59, 0, 0, cst), windows: window, peak: true},
		{name: "wrong weekday", now: time.Date(2026, 11, 3, 10, 0, 0, 0, cst), windows: window, peak: false},
		{name: "empty window list is never peak", now: time.Date(2026, 11, 2, 10, 0, 0, 0, cst), windows: `[]`, peak: false},
		{
			name:    "overnight window covers the next morning",
			now:     time.Date(2026, 11, 3, 1, 0, 0, 0, cst),
			windows: `[{"days":[1],"start":"22:00","end":"02:00"}]`,
			peak:    true,
		},
		{
			name:    "overnight window does not cover the following evening",
			now:     time.Date(2026, 11, 3, 23, 0, 0, 0, cst),
			windows: `[{"days":[1],"start":"22:00","end":"02:00"}]`,
			peak:    false,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			applyPeakSetting(t, map[string]string{
				"enabled":  "true",
				"timezone": "Asia/Shanghai",
				"windows":  testCase.windows,
			})
			assert.Equal(t, testCase.peak, peak_setting.IsPeakAt(testCase.now))
		})
	}
}
