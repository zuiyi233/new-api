package codecenter

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

type codeImportPayload struct {
	FileName   string `json:"file_name"`
	CsvContent string `json:"csv_content"`
}

type codeOperationExportPayload struct {
	CodeType      string `json:"code_type"`
	FileName      string `json:"file_name"`
	BatchNo       string `json:"batch_no"`
	TotalCount    int    `json:"total_count"`
	SuccessCount  int    `json:"success_count"`
	FailedCount   int    `json:"failed_count"`
	TargetSummary string `json:"target_summary"`
	Filters       string `json:"filters"`
	Notes         string `json:"notes"`
}

func isSupportedCodeType(codeType string) bool {
	switch strings.TrimSpace(codeType) {
	case CodeTypeRedemption, CodeTypeRegistrationCode, CodeTypeSubscriptionCode:
		return true
	default:
		return false
	}
}

func parsePositiveIntQuery(raw string, fieldName string) (int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return 0, errors.New(fieldName + " is invalid")
	}
	return parsed, nil
}

func parseTimestampQuery(raw string, fieldName string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 {
		return 0, errors.New(fieldName + " is invalid")
	}
	return parsed, nil
}

func summarizeIDs(ids []int) string {
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			parts = append(parts, strconv.Itoa(id))
		}
	}
	return "ids=" + strings.Join(parts, ",")
}

func marshalLogValue(data any) string {
	if data == nil {
		return ""
	}
	bytes, err := common.Marshal(data)
	if err != nil {
		common.SysError(common.LogText("codecenter: failed to marshal code operation log data: %s", err.Error()))
		return ""
	}
	return string(bytes)
}

func recordCodeOperationLog(c *gin.Context, log *CodeOperationLog) {
	if log == nil {
		return
	}
	if log.OperatorId == 0 && c != nil {
		log.OperatorId = c.GetInt("id")
	}
	if err := CreateCodeOperationLog(log); err != nil {
		common.SysError(common.LogText("codecenter: failed to create code operation log: %s", err.Error()))
	}
}

func parseCodeImportPayload(c *gin.Context) (*codeImportPayload, error) {
	payload := &codeImportPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		return nil, err
	}
	payload.FileName = strings.TrimSpace(payload.FileName)
	payload.CsvContent = strings.TrimSpace(payload.CsvContent)
	if payload.CsvContent == "" {
		return nil, errors.New("CSV content is required")
	}
	return payload, nil
}

func buildCodeOperationLogQuery(c *gin.Context) (CodeOperationLogQuery, error) {
	filters := CodeOperationLogQuery{
		CodeType:      strings.TrimSpace(c.Query("code_type")),
		OperationType: strings.TrimSpace(c.Query("operation_type")),
		Keyword:       strings.TrimSpace(c.Query("keyword")),
		BatchNo:       strings.TrimSpace(c.Query("batch_no")),
		Result:        strings.TrimSpace(c.Query("result")),
	}
	var err error
	if filters.CodeType != "" && !isSupportedCodeType(filters.CodeType) {
		return filters, errors.New("invalid code type")
	}
	if filters.OperatorId, err = parsePositiveIntQuery(c.Query("operator_id"), "operator"); err != nil {
		return filters, err
	}
	if filters.CreatedFrom, err = parseTimestampQuery(c.Query("created_from"), "created_from"); err != nil {
		return filters, err
	}
	if filters.CreatedTo, err = parseTimestampQuery(c.Query("created_to"), "created_to"); err != nil {
		return filters, err
	}
	return filters, nil
}

type codeBatchPayload struct {
	Ids []int `json:"ids"`
}

type codeBatchStatusPayload struct {
	Ids    []int `json:"ids"`
	Status int   `json:"status"`
}

const codeBatchMaxIDs = 1000

func normalizePositiveIDs(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	result := make([]int, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}

func validateCodeBatchIDs(ids []int) error {
	if len(ids) > codeBatchMaxIDs {
		return errors.New("a single batch operation can include at most 1000 records")
	}
	for _, id := range ids {
		if id <= 0 {
			return errors.New("record IDs must be positive integers")
		}
	}
	return nil
}

func parseCodeBatchPayload(c *gin.Context) ([]int, error) {
	payload := &codeBatchPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		return nil, err
	}
	if err := validateCodeBatchIDs(payload.Ids); err != nil {
		return nil, err
	}
	if len(payload.Ids) == 0 {
		return nil, errors.New("select at least one record")
	}
	return payload.Ids, nil
}

func parseCodeBatchStatusPayload(c *gin.Context, allowedStatuses ...int) ([]int, int, error) {
	payload := &codeBatchStatusPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		return nil, 0, err
	}
	if err := validateCodeBatchIDs(payload.Ids); err != nil {
		return nil, 0, err
	}
	ids := normalizePositiveIDs(payload.Ids)
	if len(ids) == 0 {
		return nil, 0, errors.New("select at least one record")
	}
	for _, status := range allowedStatuses {
		if payload.Status == status {
			return ids, payload.Status, nil
		}
	}
	return nil, 0, errors.New("invalid status parameter")
}
