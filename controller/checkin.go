// LOCAL-ONLY: checkin 签到功能控制器（2026-09-10)
package controller

import (
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// GetCheckinStatus 获取用户签到状态和历史记录
func GetCheckinStatus(c *gin.Context) {
	setting := operation_setting.GetNormalizedCheckinSetting()
	if !setting.Enabled {
		common.ApiErrorMsg(c, "签到功能未启用")
		return
	}
	userId := c.GetInt("id")
	// 获取月份参数，默认为当前月份
	month := c.DefaultQuery("month", time.Now().Format("2006-01"))
	if _, err := time.ParseInLocation("2006-01", month, time.Now().Location()); err != nil {
		common.ApiErrorMsg(c, "月份参数格式错误，应为 YYYY-MM")
		return
	}

	stats, err := model.GetUserCheckinStats(userId, month)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	currentQuota, err := model.GetUserQuota(userId, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "获取用户额度失败",
		})
		return
	}
	tierPolicies, eligibility, eligibilityErr := model.BuildUserCheckinEligibilityWithCap(userId, currentQuota)
	if eligibilityErr != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "获取签到资格失败",
		})
		return
	}
	progress, progressErr := model.GetUserCheckinProgress(userId)
	if progressErr != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "获取签到进度失败",
		})
		return
	}
	makeupStatus, makeupErr := model.GetUserCheckinMakeupStatus(userId)
	if makeupErr != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "获取补签状态失败",
		})
		return
	}
	remainingCooldownSeconds, nextCheckinAt, cooldownErr := model.GetUserCheckinCooldown(userId, setting.MinIntervalHours)
	if cooldownErr != nil {
		remainingCooldownSeconds = 0
		nextCheckinAt = 0
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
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
			"makeup":                     makeupStatus,
			"stats":                      stats,
			"tiers":                      tierPolicies,
			"eligibility":                eligibility,
			"progress":                   progress,
			"remaining_cooldown_seconds": remainingCooldownSeconds,
			"next_checkin_at":            nextCheckinAt,
		},
	})
}

type makeupCheckinRequest struct {
	Date string `json:"date"`
}

func DoMakeupCheckin(c *gin.Context) {
	var req makeupCheckinRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "无效的参数")
		return
	}
	userId := c.GetInt("id")
	outcome, err := model.UserMakeupCheckin(userId, req.Date)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	currentQuota, quotaErr := model.GetUserQuota(userId, true)
	if quotaErr != nil {
		logger.LogWarn(c, fmt.Sprintf("补签成功后获取用户额度失败 userId=%d: %s", userId, quotaErr.Error()))
		currentQuota = 0
	}
	model.RecordLog(userId, model.LogTypeSystem, fmt.Sprintf("用户补签[%s]", outcome.Checkin.CheckinDate))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "补签成功",
		"data": gin.H{
			"quota_awarded":              outcome.Checkin.QuotaAwarded,
			"checkin_date":               outcome.Checkin.CheckinDate,
			"checkin_tier":               outcome.Checkin.CheckinTier,
			"is_makeup":                  outcome.Checkin.IsMakeup,
			"soft_pity_hit":              outcome.Checkin.SoftPityHit,
			"current_streak_days":        outcome.CurrentStreakDays,
			"wheel_unlocked":             outcome.WheelUnlocked,
			"wheel_unlocked_just_now":    outcome.WheelUnlockedJustNow,
			"soft_pity_miss_count":       outcome.SoftPityMissCount,
			"soft_pity_next_probability": outcome.SoftPityNextProbability,
			"milestone_reward":           outcome.MilestoneReward,
			"current_quota":              currentQuota,
		},
	})
}

// DoCheckin 执行用户签到
func DoCheckin(c *gin.Context) {
	setting := operation_setting.GetNormalizedCheckinSetting()
	if !setting.Enabled {
		common.ApiErrorMsg(c, "签到功能未启用")
		return
	}

	userId := c.GetInt("id")

	outcome, err := model.UserCheckin(userId)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	currentQuota, quotaErr := model.GetUserQuota(userId, true)
	if quotaErr != nil {
		logger.LogWarn(c, fmt.Sprintf("签到成功后获取用户额度失败 userId=%d: %s", userId, quotaErr.Error()))
	}
	model.RecordLog(userId, model.LogTypeSystem, fmt.Sprintf("用户签到[%s]，获得额度 %s", outcome.Checkin.CheckinTier, logger.LogQuota(outcome.Checkin.QuotaAwarded)))
	if outcome.MilestoneReward != nil {
		model.RecordLog(
			userId,
			model.LogTypeSystem,
			fmt.Sprintf(
				"连续签到达到 %d 天，发放里程碑奖励 %s（周期消费 %s）",
				outcome.MilestoneReward.MilestoneDays,
				logger.LogQuota(outcome.MilestoneReward.RewardQuota),
				logger.LogQuota(outcome.MilestoneReward.ConsumedQuota),
			),
		)
	}
	if outcome.WheelUnlockedJustNow {
		unlockDays := operation_setting.GetNormalizedLotterySetting().GetWheelUnlockStreakDays()
		model.RecordLog(userId, model.LogTypeSystem, fmt.Sprintf("连续签到达到 %d 天，永久解锁 Lucky Wheel", unlockDays))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "签到成功",
		"data": gin.H{
			"quota_awarded":              outcome.Checkin.QuotaAwarded,
			"checkin_date":               outcome.Checkin.CheckinDate,
			"checkin_tier":               outcome.Checkin.CheckinTier,
			"soft_pity_hit":              outcome.Checkin.SoftPityHit,
			"current_streak_days":        outcome.CurrentStreakDays,
			"wheel_unlocked":             outcome.WheelUnlocked,
			"wheel_unlocked_just_now":    outcome.WheelUnlockedJustNow,
			"soft_pity_miss_count":       outcome.SoftPityMissCount,
			"soft_pity_next_probability": outcome.SoftPityNextProbability,
			"milestone_reward":           outcome.MilestoneReward,
			"current_quota":              currentQuota,
		},
	})
}
