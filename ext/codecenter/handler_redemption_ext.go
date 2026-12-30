package codecenter

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

func buildRedemptionQuery(c *gin.Context, keyword string) (RedemptionQuery, error) {
	filters := RedemptionQuery{
		Keyword:         strings.TrimSpace(keyword),
		Availability:    strings.TrimSpace(c.Query("availability")),
		BenefitType:     strings.TrimSpace(c.Query("benefit_type")),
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
			return filters, errors.New("invalid redemption code status")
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

func HandleListRedemptions(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filters, err := buildRedemptionQuery(c, c.Query("keyword"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views, total, err := GetRedemptionViews(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(views)
	common.ApiSuccess(c, pageInfo)
}

func HandleRedemptionBatches(c *gin.Context) {
	filters, err := buildRedemptionQuery(c, c.Query("keyword"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	limit, err := parsePositiveIntQuery(c.Query("limit"), "limit")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	summaries, err := GetRedemptionBatchSummaries(filters, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, summaries)
}

func HandleGetRedemption(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid redemption code ID")
		return
	}
	view, err := GetRedemptionViewById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, view)
}

func HandleCreateRedemption(c *gin.Context) {
	payload := &RedemptionAdminPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Count <= 0 {
		payload.Count = 1
	}
	if err := ValidateRedemptionAdminPayload(payload, false); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Count > 1 && strings.TrimSpace(payload.Key) != "" {
		common.ApiErrorMsg(c, "Cannot specify a fixed redemption code when creating multiple codes")
		return
	}
	keys, err := CreateRedemptionWithExt(c.GetInt("id"), payload)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRedemption,
		OperationType: CodeOperationCreate,
		TargetSummary: "create redemption codes",
		TotalCount:    len(keys),
		SuccessCount:  len(keys),
		Notes:         payload.Name,
		ErrorDetails:  marshalLogValue(keys),
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": keys})
}

func HandleUpdateRedemption(c *gin.Context) {
	statusOnly := c.Query("status_only") != ""
	payload := &RedemptionAdminPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.Id == 0 {
		common.ApiErrorMsg(c, "Redemption code ID is required")
		return
	}
	view, err := UpdateRedemptionWithExt(payload.Id, payload, statusOnly)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRedemption,
		OperationType: CodeOperationUpdate,
		TargetSummary: "id=" + strconv.Itoa(view.Id),
		TotalCount:    1,
		SuccessCount:  1,
		Notes:         view.Name,
	})
	common.ApiSuccess(c, view)
}

func HandleDeleteRedemption(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid redemption code ID")
		return
	}
	view, err := DeleteRedemptionWithExt(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRedemption,
		OperationType: CodeOperationDelete,
		TargetSummary: "delete redemption code",
		TotalCount:    1,
		SuccessCount:  1,
		Notes:         view.Name,
		ErrorDetails:  marshalLogValue([]string{view.Key}),
	})
	common.ApiSuccess(c, nil)
}

func HandleBatchDeleteRedemptions(c *gin.Context) {
	ids, err := parseCodeBatchPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	count, err := BatchDeleteRedemptions(ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRedemption,
		OperationType: CodeOperationBatchDelete,
		TargetSummary: summarizeIDs(ids),
		TotalCount:    len(ids),
		SuccessCount:  int(count),
		FailedCount:   len(ids) - int(count),
	})
	common.ApiSuccess(c, count)
}

func HandleBatchUpdateRedemptionStatus(c *gin.Context) {
	ids, status, err := parseCodeBatchStatusPayload(c, common.RedemptionCodeStatusEnabled, common.RedemptionCodeStatusDisabled)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	count, err := BatchUpdateRedemptionStatus(ids, status)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRedemption,
		OperationType: CodeOperationBatchStatus,
		TargetSummary: summarizeIDs(ids),
		TotalCount:    len(ids),
		SuccessCount:  int(count),
		FailedCount:   len(ids) - int(count),
		Notes:         "status=" + strconv.Itoa(status),
	})
	common.ApiSuccess(c, count)
}

func HandlePreviewRedemptionImport(c *gin.Context) {
	payload, err := parseCodeImportPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := PreviewRedemptionCSV(payload.FileName, payload.CsvContent)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRedemption,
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

func HandleImportRedemption(c *gin.Context) {
	payload, err := parseCodeImportPayload(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := ImportRedemptionCSV(c.GetInt("id"), payload.FileName, payload.CsvContent)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      CodeTypeRedemption,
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

func HandleListSubscriptionPlanExts(c *gin.Context) {
	views, err := ListSubscriptionPlanExts()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, views)
}

type updateSubscriptionPlanExtPayload struct {
	GiftQuotaAmount float64 `json:"gift_quota_amount"`
}

func HandleUpdateSubscriptionPlanExt(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid plan ID")
		return
	}
	payload := &updateSubscriptionPlanExtPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	ext, err := SetSubscriptionPlanGiftQuota(id, payload.GiftQuotaAmount)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, ext)
}

type redeemCodeRequest struct {
	Code string `json:"code"`
	Key  string `json:"key"`
}

func HandleRedeemCode(c *gin.Context) {
	if !operation_setting.IsPaymentComplianceConfirmed() {
		common.ApiErrorT(c, "Payment, redemption, subscription, and invitation reward features are disabled. The administrator must confirm compliance terms before enabling them.")
		return
	}
	req := &redeemCodeRequest{}
	if err := common.DecodeJson(c.Request.Body, req); err != nil {
		common.ApiError(c, err)
		return
	}
	code := req.Code
	if code == "" {
		code = req.Key
	}
	result, err := RedeemUnifiedCode(c.GetInt("id"), code, c.ClientIP())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}
