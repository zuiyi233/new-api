package codecenter

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

type registrationCodeValidatePayload struct {
	Code             string `json:"code"`
	RegistrationCode string `json:"registration_code"`
}

func buildRegistrationCodeQuery(c *gin.Context, keyword string) (RegistrationCodeQuery, error) {
	filters := RegistrationCodeQuery{
		Keyword:         strings.TrimSpace(keyword),
		ProductKey:      strings.TrimSpace(c.Query("product_key")),
		Availability:    strings.TrimSpace(c.Query("availability")),
		BatchNo:         strings.TrimSpace(c.Query("batch_no")),
		CampaignName:    strings.TrimSpace(c.Query("campaign_name")),
		Channel:         strings.TrimSpace(c.Query("channel")),
		SourcePlatform:  strings.TrimSpace(c.Query("source_platform")),
		ExternalOrderNo: strings.TrimSpace(c.Query("external_order_no")),
	}
	var err error
	if rawStatus := strings.TrimSpace(c.Query("status")); rawStatus != "" {
		filters.Status, err = strconv.Atoi(rawStatus)
		if err != nil {
			return filters, errors.New("invalid registration code status")
		}
	}
	if filters.CreatedBy, err = parsePositiveIntQuery(c.Query("created_by"), "created_by"); err != nil {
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

func HandleListRegistrationCodes(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filters, err := buildRegistrationCodeQuery(c, c.Query("keyword"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	codes, total, err := GetAllRegistrationCodes(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(codes)
	common.ApiSuccess(c, pageInfo)
}

func HandleSearchRegistrationCodes(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	filters, err := buildRegistrationCodeQuery(c, keyword)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	codes, total, err := SearchRegistrationCodes(keyword, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(codes)
	common.ApiSuccess(c, pageInfo)
}

func HandleRegistrationCodeBatches(c *gin.Context) {
	filters, err := buildRegistrationCodeQuery(c, c.Query("keyword"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	limit, err := parsePositiveIntQuery(c.Query("limit"), "limit")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	summaries, err := GetRegistrationCodeBatchSummaries(filters, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, summaries)
}

func HandleValidateRegistrationCode(c *gin.Context) {
	payload := &registrationCodeValidatePayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	rawCode := strings.TrimSpace(payload.RegistrationCode)
	if rawCode == "" {
		rawCode = strings.TrimSpace(payload.Code)
	}
	if rawCode == "" {
		common.ApiErrorMsg(c, "Registration code is required")
		return
	}
	registrationCode, err := ValidateRegistrationCode(rawCode)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	remainingUses := 0
	if registrationCode.MaxUses > 0 {
		remainingUses = registrationCode.MaxUses - registrationCode.UsedCount
		if remainingUses < 0 {
			remainingUses = 0
		}
	}
	common.ApiSuccess(c, gin.H{
		"available":      true,
		"code":           registrationCode.Code,
		"name":           registrationCode.Name,
		"product_key":    registrationCode.ProductKey,
		"status":         registrationCode.Status,
		"expires_at":     registrationCode.ExpiresAt,
		"max_uses":       registrationCode.MaxUses,
		"used_count":     registrationCode.UsedCount,
		"remaining_uses": remainingUses,
	})
}

func HandleGetRegistrationCode(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	code, err := GetRegistrationCodeById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, code)
}

func HandleCreateRegistrationCode(c *gin.Context) {
	payload := &RegistrationCode{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Count <= 0 {
		payload.Count = 1
	}
	if err := ValidateRegistrationCodeAdminPayload(payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Count > 1 && strings.TrimSpace(payload.Code) != "" {
		common.ApiErrorMsg(c, "Cannot specify a fixed registration code when creating multiple codes")
		return
	}
	operatorId := c.GetInt("id")
	entities, createdCodes := BuildRegistrationCodes(operatorId, *payload)
	for _, code := range entities {
		if err := code.Insert(); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRegistrationCode,
		OperationType: CodeOperationCreate,
		BatchNo:       payload.BatchNo,
		TargetSummary: "create registration codes",
		TotalCount:    len(createdCodes),
		SuccessCount:  len(createdCodes),
		Notes:         payload.Name,
		ErrorDetails:  marshalLogValue(createdCodes),
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": createdCodes})
}

func HandleUpdateRegistrationCode(c *gin.Context) {
	statusOnly := c.Query("status_only") != ""
	payload := &RegistrationCode{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Id == 0 {
		common.ApiErrorMsg(c, "Registration code ID is required")
		return
	}
	code, err := GetRegistrationCodeById(payload.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if statusOnly {
		if payload.Status != RegistrationCodeStatusEnabled && payload.Status != RegistrationCodeStatusDisabled {
			common.ApiErrorMsg(c, "Invalid registration code status")
			return
		}
		code.Status = payload.Status
	} else {
		if payload.Status == 0 {
			payload.Status = code.Status
		}
		payload.Count = 1
		if err := ValidateRegistrationCodeAdminPayload(payload); err != nil {
			common.ApiError(c, err)
			return
		}
		code.Name = payload.Name
		code.Status = payload.Status
		code.ProductKey = payload.ProductKey
		code.PlanKey = payload.PlanKey
		code.EntitlementsJSON = payload.EntitlementsJSON
		code.ExpiresAt = payload.ExpiresAt
		code.MaxUses = payload.MaxUses
		code.BatchNo = payload.BatchNo
		code.CampaignName = payload.CampaignName
		code.Channel = payload.Channel
		code.SourcePlatform = payload.SourcePlatform
		code.ExternalOrderNo = payload.ExternalOrderNo
		code.Notes = payload.Notes
		if err := code.ValidateUpdateConstraints(); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if err := code.Update(); err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRegistrationCode,
		OperationType: CodeOperationUpdate,
		BatchNo:       code.BatchNo,
		TargetSummary: "id=" + strconv.Itoa(code.Id),
		TotalCount:    1,
		SuccessCount:  1,
		Notes:         code.Name,
	})
	common.ApiSuccess(c, code)
}

func HandleDeleteRegistrationCode(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	code, err := GetRegistrationCodeById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := DeleteRegistrationCodeById(id); err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRegistrationCode,
		OperationType: CodeOperationDelete,
		BatchNo:       code.BatchNo,
		TargetSummary: "delete registration code",
		TotalCount:    1,
		SuccessCount:  1,
		Notes:         code.Name,
		ErrorDetails:  marshalLogValue([]string{code.Code}),
	})
	common.ApiSuccess(c, nil)
}

func HandleBatchDeleteRegistrationCodes(c *gin.Context) {
	ids, err := parseCodeBatchPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	count, err := BatchDeleteRegistrationCodes(ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRegistrationCode,
		OperationType: CodeOperationBatchDelete,
		TargetSummary: summarizeIDs(ids),
		TotalCount:    len(ids),
		SuccessCount:  int(count),
		FailedCount:   len(ids) - int(count),
	})
	common.ApiSuccess(c, count)
}

func HandleBatchUpdateRegistrationCodeStatus(c *gin.Context) {
	ids, status, err := parseCodeBatchStatusPayload(c, RegistrationCodeStatusEnabled, RegistrationCodeStatusDisabled)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	count, err := BatchUpdateRegistrationCodeStatus(ids, status)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRegistrationCode,
		OperationType: CodeOperationBatchStatus,
		TargetSummary: summarizeIDs(ids),
		TotalCount:    len(ids),
		SuccessCount:  int(count),
		FailedCount:   len(ids) - int(count),
		Notes:         "status=" + strconv.Itoa(status),
	})
	common.ApiSuccess(c, count)
}

func HandleRegistrationCodeUsages(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	registrationCodeId := 0
	if rawId := strings.TrimSpace(c.Query("registration_code_id")); rawId != "" {
		parsedId, err := strconv.Atoi(rawId)
		if err != nil || parsedId <= 0 {
			common.ApiErrorMsg(c, "Invalid registration code ID")
			return
		}
		registrationCodeId = parsedId
	}
	usages, total, err := GetRegistrationCodeUsages(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), registrationCodeId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(usages)
	common.ApiSuccess(c, pageInfo)
}

func HandlePreviewRegistrationCodeImport(c *gin.Context) {
	payload, err := parseCodeImportPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := PreviewRegistrationCodeCSV(payload.FileName, payload.CsvContent)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRegistrationCode,
		OperationType: CodeOperationImportPreview,
		FileName:      result.FileName,
		BatchNo:       result.BatchNo,
		TotalCount:    result.TotalRows,
		SuccessCount:  result.ValidRows,
		FailedCount:   result.InvalidRows,
		ErrorDetails:  marshalLogValue(result.Errors),
	})
	common.ApiSuccess(c, result)
}

func HandleImportRegistrationCode(c *gin.Context) {
	payload, err := parseCodeImportPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := ImportRegistrationCodeCSV(c.GetInt("id"), payload.FileName, payload.CsvContent)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRegistrationCode,
		OperationType: CodeOperationImport,
		FileName:      result.FileName,
		BatchNo:       result.BatchNo,
		TotalCount:    result.TotalRows,
		SuccessCount:  result.SuccessCount,
		FailedCount:   result.FailedCount,
		ErrorDetails:  marshalLogValue(result.Errors),
		Notes:         marshalLogValue(result.CreatedCodes),
	})
	common.ApiSuccess(c, result)
}
