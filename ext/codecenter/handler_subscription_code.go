package codecenter

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func buildSubscriptionCodeQuery(c *gin.Context, keyword string) (SubscriptionCodeQuery, error) {
	filters := SubscriptionCodeQuery{
		Keyword:         strings.TrimSpace(keyword),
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
			return filters, errors.New("invalid subscription code status")
		}
	}
	if rawPlanId := strings.TrimSpace(c.Query("plan_id")); rawPlanId != "" {
		filters.PlanId, err = strconv.Atoi(rawPlanId)
		if err != nil || filters.PlanId <= 0 {
			return filters, errors.New("invalid plan ID")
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

func HandleListSubscriptionCodes(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filters, err := buildSubscriptionCodeQuery(c, c.Query("keyword"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	codes, total, err := GetAllSubscriptionCodes(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(codes)
	common.ApiSuccess(c, pageInfo)
}

func HandleSearchSubscriptionCodes(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	filters, err := buildSubscriptionCodeQuery(c, keyword)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	codes, total, err := SearchSubscriptionCodes(keyword, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(codes)
	common.ApiSuccess(c, pageInfo)
}

func HandleSubscriptionCodeBatches(c *gin.Context) {
	filters, err := buildSubscriptionCodeQuery(c, c.Query("keyword"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	limit, err := parsePositiveIntQuery(c.Query("limit"), "limit")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	summaries, err := GetSubscriptionCodeBatchSummaries(filters, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, summaries)
}

func HandleGetSubscriptionCode(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	code, err := GetSubscriptionCodeById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, code)
}

func HandleCreateSubscriptionCode(c *gin.Context) {
	payload := &SubscriptionCode{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Count <= 0 {
		payload.Count = 1
	}
	if err := ValidateSubscriptionCodeAdminPayload(payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Count > 1 && strings.TrimSpace(payload.Code) != "" {
		common.ApiErrorMsg(c, "Cannot specify a fixed subscription code when creating multiple codes")
		return
	}
	operatorId := c.GetInt("id")
	entities, createdCodes := BuildSubscriptionCodes(operatorId, *payload)
	for _, code := range entities {
		if err := code.Insert(); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeSubscriptionCode,
		OperationType: CodeOperationCreate,
		BatchNo:       payload.BatchNo,
		TargetSummary: "create subscription codes",
		TotalCount:    len(createdCodes),
		SuccessCount:  len(createdCodes),
		Notes:         payload.Name,
		ErrorDetails:  marshalLogValue(createdCodes),
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": createdCodes})
}

func HandleUpdateSubscriptionCode(c *gin.Context) {
	statusOnly := c.Query("status_only") != ""
	payload := &SubscriptionCode{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Id == 0 {
		common.ApiErrorMsg(c, "Subscription code ID is required")
		return
	}
	code, err := GetSubscriptionCodeById(payload.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if statusOnly {
		if payload.Status != SubscriptionCodeStatusEnabled && payload.Status != SubscriptionCodeStatusDisabled {
			common.ApiErrorMsg(c, "Invalid subscription code status")
			return
		}
		code.Status = payload.Status
	} else {
		if payload.Status == 0 {
			payload.Status = code.Status
		}
		payload.Count = 1
		if err := ValidateSubscriptionCodeAdminPayload(payload); err != nil {
			common.ApiError(c, err)
			return
		}
		code.Name = payload.Name
		code.PlanId = payload.PlanId
		code.ProductKey = payload.ProductKey
		code.ProductPlanKey = payload.ProductPlanKey
		code.ProductEntitlementsJSON = payload.ProductEntitlementsJSON
		code.Status = payload.Status
		code.ExpiresAt = payload.ExpiresAt
		code.MaxUses = payload.MaxUses
		code.BatchNo = payload.BatchNo
		code.CampaignName = payload.CampaignName
		code.Channel = payload.Channel
		code.SourcePlatform = payload.SourcePlatform
		code.ExternalOrderNo = payload.ExternalOrderNo
		code.Notes = payload.Notes
		if code.MaxUses > 0 && code.UsedCount > code.MaxUses {
			common.ApiErrorMsg(c, "Max uses cannot be less than used count")
			return
		}
	}
	if err := code.Update(); err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeSubscriptionCode,
		OperationType: CodeOperationUpdate,
		BatchNo:       code.BatchNo,
		TargetSummary: "id=" + strconv.Itoa(code.Id),
		TotalCount:    1,
		SuccessCount:  1,
		Notes:         code.Name,
	})
	common.ApiSuccess(c, code)
}

func HandleDeleteSubscriptionCode(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	code, err := GetSubscriptionCodeById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := DeleteSubscriptionCodeById(id); err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeSubscriptionCode,
		OperationType: CodeOperationDelete,
		BatchNo:       code.BatchNo,
		TargetSummary: "delete subscription code",
		TotalCount:    1,
		SuccessCount:  1,
		Notes:         code.Name,
		ErrorDetails:  marshalLogValue([]string{code.Code}),
	})
	common.ApiSuccess(c, nil)
}

func HandleBatchDeleteSubscriptionCodes(c *gin.Context) {
	ids, err := parseCodeBatchPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	count, err := BatchDeleteSubscriptionCodes(ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeSubscriptionCode,
		OperationType: CodeOperationBatchDelete,
		TargetSummary: summarizeIDs(ids),
		TotalCount:    len(ids),
		SuccessCount:  int(count),
		FailedCount:   len(ids) - int(count),
	})
	common.ApiSuccess(c, count)
}

func HandleBatchUpdateSubscriptionCodeStatus(c *gin.Context) {
	ids, status, err := parseCodeBatchStatusPayload(c, SubscriptionCodeStatusEnabled, SubscriptionCodeStatusDisabled)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	count, err := BatchUpdateSubscriptionCodeStatus(ids, status)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeSubscriptionCode,
		OperationType: CodeOperationBatchStatus,
		TargetSummary: summarizeIDs(ids),
		TotalCount:    len(ids),
		SuccessCount:  int(count),
		FailedCount:   len(ids) - int(count),
		Notes:         "status=" + strconv.Itoa(status),
	})
	common.ApiSuccess(c, count)
}

func HandleSubscriptionCodeUsages(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	subscriptionCodeId := 0
	if rawId := strings.TrimSpace(c.Query("subscription_code_id")); rawId != "" {
		parsedId, err := strconv.Atoi(rawId)
		if err != nil || parsedId <= 0 {
			common.ApiErrorMsg(c, "Invalid subscription code ID")
			return
		}
		subscriptionCodeId = parsedId
	}
	usages, total, err := GetSubscriptionCodeUsages(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), subscriptionCodeId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(usages)
	common.ApiSuccess(c, pageInfo)
}

func HandlePreviewSubscriptionCodeImport(c *gin.Context) {
	payload, err := parseCodeImportPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := PreviewSubscriptionCodeCSV(payload.FileName, payload.CsvContent)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeSubscriptionCode,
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

func HandleImportSubscriptionCode(c *gin.Context) {
	payload, err := parseCodeImportPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := ImportSubscriptionCodeCSV(c.GetInt("id"), payload.FileName, payload.CsvContent)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeSubscriptionCode,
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
