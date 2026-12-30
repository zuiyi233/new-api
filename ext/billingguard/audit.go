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
}

type errorLogMetadata struct {
	ErrorCode    string
	ErrorType    string
	StatusCode   int
	RequestPath  string
	EmptyFailure bool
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
// neither a consume nor a refund log and records one pending compensation task
// per request_id. A successful refund also lacks a refund log, so candidates
// always require administrator review and an explicit positive amount before
// ExecuteCompensationTask may credit the wallet.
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
		if requestId == "" {
			continue
		}
		if _, seen := seenRequestIds[requestId]; seen {
			continue
		}
		seenRequestIds[requestId] = struct{}{}
		meta, parseErr := parseErrorLogOther(logEntry.Other)
		if isPreChargeErrorCode(meta.ErrorCode) {
			continue
		}
		settled, err := hasSettlementOrRefundLog(ctx, logDB, requestId)
		if err != nil {
			return createdCount, scanned, err
		}
		if settled {
			continue
		}
		created, err := createCompensationCandidate(ctx, logEntry, requestId, meta, parseErr)
		if err != nil {
			return createdCount, scanned, err
		}
		if created {
			createdCount++
		}
	}
	if createdCount > 0 {
		common.SysLog(common.LogText("billing guard audit created %d pending compensation task(s) from %d error log(s); successful refunds without a refund log may also appear as candidates and require manual review before compensation", createdCount, scanned))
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
	meta := errorLogMetadata{}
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
		switch code := value.(type) {
		case float64:
			meta.StatusCode = int(code)
		case int:
			meta.StatusCode = code
		}
	}
	if value, ok := values["empty_failure"].(bool); ok {
		meta.EmptyFailure = value
	}
	return meta, ""
}

func isPreChargeErrorCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "pre_consume_token_quota_failed",
		"insufficient_user_quota",
		"model_price_error",
		"invalid_request",
		"sensitive_words_detected",
		"request_rejected",
		"request_plugin_failed",
		"count_token_failed",
		"invalid_api_type",
		"gen_relay_info_failed",
		"get_channel_failed":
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

func createCompensationCandidate(ctx context.Context, logEntry *model.Log, requestId string, meta errorLogMetadata, parseErr string) (bool, error) {
	evidenceJSON, err := buildCompensationEvidence(logEntry, requestId, meta, parseErr)
	if err != nil {
		return false, err
	}
	now := common.GetTimestamp()
	task := &BillingCompensationTask{
		RequestId:  requestId,
		UserId:     logEntry.UserId,
		TokenId:    logEntry.TokenId,
		ErrorLogId: logEntry.Id,
		Status:     CompensationStatusPending,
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
		return false, fmt.Errorf("billing guard create compensation task: %w", result.Error)
	}
	return result.RowsAffected > 0, nil
}

func buildCompensationEvidence(logEntry *model.Log, requestId string, meta errorLogMetadata, parseErr string) (string, error) {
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
		OtherParseError: parseErr,
	}
	data, err := common.Marshal(evidence)
	if err != nil {
		return "", fmt.Errorf("billing guard marshal compensation evidence: %w", err)
	}
	return string(data), nil
}
