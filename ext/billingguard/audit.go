package billingguard

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxEvidenceMessageRunes = 500

const compensationReviewWarning = "Upstream failures that were already refunded may not write a type=6 refund log. Verify the user's billing history before confirming any amount; this tool only credits wallet quota."

// CompensationEvidence is the JSON summary stored on a candidate task. It
// never contains tokens, keys, IP addresses, or usernames.
type CompensationEvidence struct {
	ErrorLogId      int    `json:"error_log_id"`
	LogCreatedAt    int64  `json:"log_created_at"`
	RequestId       string `json:"request_id"`
	UserId          int    `json:"user_id"`
	TokenId         int    `json:"token_id"`
	ModelName       string `json:"model_name,omitempty"`
	ChannelId       int    `json:"channel_id,omitempty"`
	ErrorCode       string `json:"error_code,omitempty"`
	ErrorType       string `json:"error_type,omitempty"`
	StatusCode      int    `json:"status_code,omitempty"`
	RequestPath     string `json:"request_path,omitempty"`
	EmptyFailure    bool   `json:"empty_failure,omitempty"`
	MessageExcerpt  string `json:"message_excerpt,omitempty"`
	OtherParseError string `json:"other_parse_error,omitempty"`
	ReviewWarning   string `json:"review_warning"`
}

type errorLogMetadata struct {
	ErrorCode         string
	ErrorType         string
	StatusCode        int
	RequestPath       string
	EmptyFailure      bool
	SettledInOther    bool
	OtherParseError   string
	RawOtherAvailable bool
}

func auditLogDB() (*gorm.DB, bool) {
	if model.LOG_DB == nil {
		return nil, false
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil, false
	}
	if model.LOG_DB.Dialector != nil && model.LOG_DB.Dialector.Name() == "clickhouse" {
		return nil, false
	}
	return model.LOG_DB, true
}

// AuditRecentFailedRequests scans recent error logs for requests that have
// neither a consume nor a refund log and records one unverified candidate per
// request_id. A successful refund also lacks a refund log, so candidates are
// never executable until an administrator reviews the evidence and enters a
// positive amount.
func AuditRecentFailedRequests(ctx context.Context) (createdCount int, scanned int, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if _, err := requireMainDB(); err != nil {
		return 0, 0, err
	}
	logDB, ok := auditLogDB()
	if !ok {
		common.SysLog(common.LogText("billing guard audit skipped: log database is unavailable or ClickHouse"))
		return 0, 0, nil
	}
	now := common.GetTimestamp()
	currentSetting := GetSetting()
	var logs []model.Log
	if err := logDB.WithContext(ctx).Model(&model.Log{}).
		Where("type = ? AND created_at >= ?", model.LogTypeError, now-int64(currentSetting.LookbackSeconds)).
		Order("created_at DESC, id DESC").
		Limit(currentSetting.ScanBatchSize).
		Find(&logs).Error; err != nil {
		return 0, 0, fmt.Errorf("billing guard query error logs: %w", err)
	}
	seenRequestIds := make(map[string]struct{}, len(logs))
	for i := range logs {
		if err := ctx.Err(); err != nil {
			return createdCount, scanned, err
		}
		scanned++
		logEntry := &logs[i]
		requestId := strings.TrimSpace(logEntry.RequestId)
		if requestId == "" || logEntry.UserId <= 0 {
			continue
		}
		if _, seen := seenRequestIds[requestId]; seen {
			continue
		}
		seenRequestIds[requestId] = struct{}{}
		meta, parseErr := parseErrorLogOther(logEntry.Other)
		if parseErr != "" {
			continue
		}
		if meta.SettledInOther {
			continue
		}
		if isPreChargeErrorCode(meta.ErrorCode) {
			continue
		}
		if meta.StatusCode < 500 {
			continue
		}
		settled, err := hasSettlementOrRefundLog(ctx, logDB, requestId)
		if err != nil {
			return createdCount, scanned, err
		}
		if settled {
			continue
		}
		created, err := createCompensationCandidate(ctx, logEntry, requestId, meta)
		if err != nil {
			return createdCount, scanned, err
		}
		if created {
			createdCount++
		}
	}
	if createdCount > 0 {
		common.SysLog(common.LogText("billing guard audit recorded %d unverified compensation candidate(s) from %d error log(s); successful refunds without a refund log may also appear and require manual review before any compensation", createdCount, scanned))
	}
	return createdCount, scanned, nil
}

func parseErrorLogOther(raw string) (errorLogMetadata, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errorLogMetadata{}, ""
	}
	var values map[string]any
	if err := common.UnmarshalJsonStr(trimmed, &values); err != nil {
		return errorLogMetadata{}, err.Error()
	}
	meta := errorLogMetadata{RawOtherAvailable: true}
	if value, ok := values["error_code"]; ok && value != nil {
		meta.ErrorCode = fmt.Sprint(value)
	}
	if value, ok := values["error_type"]; ok && value != nil {
		meta.ErrorType = fmt.Sprint(value)
	}
	if value, ok := values["request_path"]; ok && value != nil {
		meta.RequestPath = fmt.Sprint(value)
	}
	if value, ok := values["status_code"]; ok {
		meta.StatusCode = intFromAny(value)
	}
	if value, ok := values["empty_failure"].(bool); ok {
		meta.EmptyFailure = value
	}
	meta.SettledInOther = otherIndicatesSettledOrRefunded(values)
	return meta, ""
}

func intFromAny(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case int64:
		return int(typed)
	case string:
		var parsed int
		if _, err := fmt.Sscan(strings.TrimSpace(typed), &parsed); err == nil {
			return parsed
		}
	}
	return 0
}

func floatFromAny(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	}
	return 0, false
}

func otherIndicatesSettledOrRefunded(values map[string]any) bool {
	if _, ok := values["settlement_failure"]; ok {
		return true
	}
	for _, key := range []string{"subscription_consumed", "subscription_post_delta", "wallet_quota_deducted"} {
		if value, ok := values[key]; ok {
			if number, valid := floatFromAny(value); valid && number != 0 {
				return true
			}
		}
	}
	for _, key := range []string{"settled", "billing_settled", "refunded", "refund_applied"} {
		if value, ok := values[key].(bool); ok && value {
			return true
		}
	}
	return false
}

func isPreChargeErrorCode(code string) bool {
	normalized := strings.ToLower(strings.TrimSpace(code))
	if strings.HasPrefix(normalized, "violation_fee.") {
		return true
	}
	switch normalized {
	case "pre_consume_token_quota_failed",
		"insufficient_user_quota",
		"model_price_error",
		"invalid_request",
		"sensitive_words_detected",
		"request_rejected",
		"request_plugin_failed",
		"response_rejected",
		"prompt_blocked",
		"content_filter",
		"content_policy_violation",
		"count_token_failed",
		"invalid_api_type",
		"gen_relay_info_failed",
		"get_channel_failed",
		"read_request_body_failed",
		"bad_request_body",
		"convert_request_failed",
		"json_marshal_failed",
		"access_denied",
		"model_not_found":
		return true
	default:
		return false
	}
}

func hasSettlementOrRefundLog(ctx context.Context, logDB *gorm.DB, requestId string) (bool, error) {
	var rows []model.Log
	if err := logDB.WithContext(ctx).Where("request_id = ? AND type IN ?", requestId,
		[]int{model.LogTypeConsume, model.LogTypeRefund}).Limit(1).Find(&rows).Error; err != nil {
		return false, fmt.Errorf("billing guard query settlement logs: %w", err)
	}
	return len(rows) > 0, nil
}

func createCompensationCandidate(ctx context.Context, logEntry *model.Log, requestId string, meta errorLogMetadata) (bool, error) {
	evidenceJSON, err := buildCompensationEvidence(logEntry, requestId, meta)
	if err != nil {
		return false, err
	}
	now := common.GetTimestamp()
	task := &BillingCompensationTask{
		RequestId:  requestId,
		UserId:     logEntry.UserId,
		TokenId:    logEntry.TokenId,
		ErrorLogId: logEntry.Id,
		Status:     CompensationStatusUnverifiedCandidate,
		Amount:     0,
		Reason:     compensationReasonUnsettledFailure,
		Evidence:   evidenceJSON,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	result := model.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "request_id"}},
		DoNothing: true,
	}).Create(task)
	if result.Error != nil {
		return false, fmt.Errorf("billing guard create compensation candidate: %w", result.Error)
	}
	return result.RowsAffected > 0, nil
}

func buildCompensationEvidence(logEntry *model.Log, requestId string, meta errorLogMetadata) (string, error) {
	excerpt := logEntry.Content
	if runes := []rune(excerpt); len(runes) > maxEvidenceMessageRunes {
		excerpt = string(runes[:maxEvidenceMessageRunes]) + "..."
	}
	evidence := CompensationEvidence{
		ErrorLogId:      logEntry.Id,
		LogCreatedAt:    logEntry.CreatedAt,
		RequestId:       requestId,
		UserId:          logEntry.UserId,
		TokenId:         logEntry.TokenId,
		ModelName:       logEntry.ModelName,
		ChannelId:       logEntry.ChannelId,
		ErrorCode:       meta.ErrorCode,
		ErrorType:       meta.ErrorType,
		StatusCode:      meta.StatusCode,
		RequestPath:     meta.RequestPath,
		EmptyFailure:    meta.EmptyFailure,
		MessageExcerpt:  excerpt,
		OtherParseError: meta.OtherParseError,
		ReviewWarning:   compensationReviewWarning,
	}
	data, err := common.Marshal(evidence)
	if err != nil {
		return "", fmt.Errorf("billing guard marshal compensation evidence: %w", err)
	}
	return string(data), nil
}
