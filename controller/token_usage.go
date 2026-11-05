package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// tokenUsageTzOffsetLimitMinutes bounds the client UTC offset to ±14 hours,
// the widest real-world offset, expressed in minutes.
const tokenUsageTzOffsetLimitMinutes = 840

// parseTokenUsageQuery reads the token usage filters. The self endpoint takes
// the user id from the session and ignores channel and username inputs; the
// admin endpoint also accepts the username, channel and user filters.
//
// The self endpoint filters on user_id rather than username: user_id is part
// of the idx_logs_user_usage covering index, so a self query stays an
// index-only scan, and it keeps historical rows attributed after a rename.
// A self request without a session user id is rejected instead of falling
// through to an unscoped query, which would return every user's data.
func parseTokenUsageQuery(c *gin.Context, admin bool) (model.TokenUsageQuery, error) {
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tzOffsetMinutes, _ := strconv.Atoi(c.Query("tz_offset"))
	tzOffsetMinutes = min(max(tzOffsetMinutes, -tokenUsageTzOffsetLimitMinutes), tokenUsageTzOffsetLimitMinutes)
	query := model.TokenUsageQuery{
		StartTimestamp: startTimestamp,
		EndTimestamp:   endTimestamp,
		Granularity:    c.Query("granularity"),
		TzOffsetSec:    tzOffsetMinutes * 60,
		ModelName:      c.Query("model_name"),
	}
	if admin {
		query.Channel, _ = strconv.Atoi(c.Query("channel"))
		query.Username = c.Query("username")
		query.UserID, _ = strconv.Atoi(c.Query("user_id"))
		query.IncludeChannels = true
		return query, nil
	}
	query.UserID = c.GetInt("id")
	if query.UserID <= 0 {
		return model.TokenUsageQuery{}, errors.New("failed to resolve the signed-in user")
	}
	return query, nil
}

// getTokenUsageByRole answers both /api/log/token-usage (admin) and
// /api/log/self/token-usage (user); the user response always carries an
// empty channel list because channel names are admin-level information,
// matching formatUserLogs.
func getTokenUsageByRole(c *gin.Context, admin bool) {
	query, err := parseTokenUsageQuery(c, admin)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	report, err := model.GetTokenUsageReport(query)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    report,
	})
}

// GetLogsTokenUsage answers /api/log/token-usage for administrators. Named
// after GetLogsStat because controller.GetTokenUsage is already taken by the
// OpenAI credit-summary handler in token.go.
func GetLogsTokenUsage(c *gin.Context) {
	getTokenUsageByRole(c, true)
}

// GetLogsSelfTokenUsage answers /api/log/self/token-usage for the signed-in
// user, mirroring GetLogsSelfStat.
func GetLogsSelfTokenUsage(c *gin.Context) {
	getTokenUsageByRole(c, false)
}
