package checkin

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func GetCheckinStatus(c *gin.Context) {
	setting := GetNormalizedCheckinSetting()
	if !setting.Enabled {
		common.ApiErrorT(c, "Check-in feature is not enabled")
		return
	}
	userId := c.GetInt("id")
	now := checkinNow()
	month := c.DefaultQuery("month", now.Format("2006-01"))
	if _, err := time.ParseInLocation("2006-01", month, now.Location()); err != nil {
		common.ApiErrorT(c, "Invalid month format, expected YYYY-MM")
		return
	}
	stats, err := GetUserCheckinStats(userId, month)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	currentQuota, err := model.GetUserQuota(userId, true)
	if err != nil {
		common.ApiErrorT(c, "Failed to get user quota")
		return
	}
	tierPolicies, eligibility, err := BuildUserCheckinEligibilityWithCap(userId, currentQuota)
	if err != nil {
		common.ApiErrorT(c, "Failed to get check-in eligibility")
		return
	}
	progress, err := GetUserCheckinProgress(userId)
	if err != nil {
		common.ApiErrorT(c, "Failed to get check-in progress")
		return
	}
	makeupStatus, err := GetUserCheckinMakeupStatus(userId)
	if err != nil {
		common.ApiErrorT(c, "Failed to get makeup status")
		return
	}
	remainingCooldownSeconds, nextCheckinAt, cooldownErr := GetUserCheckinCooldown(userId, setting.MinIntervalHours)
	if cooldownErr != nil {
		remainingCooldownSeconds = 0
		nextCheckinAt = 0
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": buildCheckinStatusData(setting, checkinStatusPayload{
			stats: stats, tiers: tierPolicies, eligibility: eligibility, progress: progress,
			makeup: makeupStatus, remainingCooldownSeconds: remainingCooldownSeconds, nextCheckinAt: nextCheckinAt,
		}),
	})
}

type checkinStatusPayload struct {
	stats                    map[string]any
	tiers                    []CheckinTierPolicy
	eligibility              CheckinEligibility
	progress                 CheckinProgress
	makeup                   CheckinMakeupStatus
	remainingCooldownSeconds int
	nextCheckinAt            int64
}

func buildCheckinStatusData(setting CheckinSetting, payload checkinStatusPayload) gin.H {
	return gin.H{
		"enabled":                    setting.Enabled,
		"entry_min_balance_quota":    setting.EntryMinBalanceQuota,
		"entry_max_balance_quota":    setting.EntryMaxBalanceQuota,
		"entry_min_consume_quota":    setting.EntryMinConsumeQuota,
		"entry_max_consume_quota":    setting.EntryMaxConsumeQuota,
		"entry_min_quota":            setting.EntryMinQuota,
		"entry_max_quota":            setting.EntryMaxQuota,
		"entry_reward_bands":         setting.EntryRewardBands,
		"medium_min_balance_quota":   setting.BasicMinBalanceQuota,
		"medium_max_balance_quota":   setting.BasicMaxBalanceQuota,
		"medium_min_consume_quota":   setting.BasicMinConsumeQuota,
		"medium_max_consume_quota":   setting.BasicMaxConsumeQuota,
		"medium_min_quota":           setting.MinQuota,
		"medium_max_quota":           setting.MaxQuota,
		"medium_reward_bands":        setting.BasicRewardBands,
		"min_quota":                  setting.MinQuota,
		"max_quota":                  setting.MaxQuota,
		"basic_min_balance_quota":    setting.BasicMinBalanceQuota,
		"basic_max_balance_quota":    setting.BasicMaxBalanceQuota,
		"basic_min_consume_quota":    setting.BasicMinConsumeQuota,
		"basic_max_consume_quota":    setting.BasicMaxConsumeQuota,
		"basic_reward_bands":         setting.BasicRewardBands,
		"advanced_enabled":           setting.AdvancedEnabled,
		"advanced_min_balance_quota": setting.AdvancedMinBalanceQuota,
		"advanced_max_balance_quota": setting.AdvancedMaxBalanceQuota,
		"advanced_min_consume_quota": setting.AdvancedMinConsumeQuota,
		"advanced_max_consume_quota": setting.AdvancedMaxConsumeQuota,
		"advanced_min_quota":         setting.AdvancedMinQuota,
		"advanced_max_quota":         setting.AdvancedMaxQuota,
		"advanced_reward_bands":      setting.AdvancedRewardBands,
		"configured_tiers":           setting.Tiers,
		"min_interval_hours":         setting.MinIntervalHours,
		"weekly_reward_cap_quota":    setting.WeeklyRewardCapQuota,
		"daily_reward_budget_ratio":  setting.DailyRewardBudgetRatio,
		"reward_rule":                setting.RewardRule,
		"makeup_enabled":             setting.MakeupEnabled,
		"makeup_grant_interval_day":  setting.MakeupGrantIntervalDay,
		"makeup_grant_count":         setting.MakeupGrantCount,
		"makeup_grant_rules":         setting.MakeupGrantRules,
		"makeup_max_backfill_days":   setting.MakeupMaxBackfillDays,
		"makeup":                     payload.makeup,
		"stats":                      payload.stats,
		"tiers":                      payload.tiers,
		"eligibility":                payload.eligibility,
		"progress":                   payload.progress,
		"remaining_cooldown_seconds": payload.remainingCooldownSeconds,
		"next_checkin_at":            payload.nextCheckinAt,
	}
}

type makeupCheckinRequest struct {
	Date string `json:"date"`
}

func DoMakeupCheckin(c *gin.Context) {
	var req makeupCheckinRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	userId := c.GetInt("id")
	outcome, err := UserMakeupCheckin(userId, req.Date)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	currentQuota, quotaErr := model.GetUserQuota(userId, true)
	if quotaErr != nil {
		common.SysError(common.LogText("checkin: failed to get user quota after makeup: userId=%d err=%s", userId, quotaErr.Error()))
		currentQuota = 0
	}
	recordSystemLog(userId, common.NewMessage(
		"User made up check-in for {{date}}",
		map[string]any{"date": outcome.Checkin.CheckinDate},
	))
	ext := outcome.Ext
	if ext == nil {
		ext = &CheckinExt{}
	}
	common.ApiSuccessT(c, "Makeup check-in successful", gin.H{
		"quota_awarded":              outcome.Checkin.QuotaAwarded,
		"checkin_date":               outcome.Checkin.CheckinDate,
		"checkin_tier":               ext.CheckinTier,
		"is_makeup":                  ext.IsMakeup,
		"soft_pity_hit":              ext.SoftPityHit,
		"current_streak_days":        outcome.CurrentStreakDays,
		"wheel_unlocked":             outcome.WheelUnlocked,
		"wheel_unlocked_just_now":    outcome.WheelUnlockedJustNow,
		"soft_pity_miss_count":       outcome.SoftPityMissCount,
		"soft_pity_next_probability": outcome.SoftPityNextProbability,
		"milestone_reward":           outcome.MilestoneReward,
		"current_quota":              currentQuota,
	})
}

func RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	userRoute := api.Group("/user")
	userRoute.GET("/checkin/status", middleware.UserAuth(), GetCheckinStatus)
	userRoute.POST("/checkin/makeup", middleware.UserAuth(), middleware.TurnstileCheck(), DoMakeupCheckin)
}
