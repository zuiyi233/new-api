package codecenter

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type codeCenterCodeStats struct {
	Total    int64 `json:"total"`
	Enabled  int64 `json:"enabled"`
	Disabled int64 `json:"disabled"`
	Used     int64 `json:"used"`
	Expired  int64 `json:"expired"`
}

type codeCenterOrderClaimStats struct {
	Total         int64 `json:"total"`
	PendingReview int64 `json:"pending_review"`
	Approved      int64 `json:"approved"`
	Rejected      int64 `json:"rejected"`
}

type codeCenterPublicationStats struct {
	Total           int64 `json:"total"`
	PendingDelivery int64 `json:"pending_delivery"`
	Published       int64 `json:"published"`
	Delivered       int64 `json:"delivered"`
	Claimed         int64 `json:"claimed"`
	Used            int64 `json:"used"`
	Revoked         int64 `json:"revoked"`
}

type codeCenterStatsPayload struct {
	RegistrationCodes codeCenterCodeStats        `json:"registration_codes"`
	SubscriptionCodes codeCenterCodeStats        `json:"subscription_codes"`
	Redemptions       codeCenterCodeStats        `json:"redemptions"`
	OrderClaims       codeCenterOrderClaimStats  `json:"order_claims"`
	Publications      codeCenterPublicationStats `json:"publications"`
}

func countRegistrationCodeStats() (codeCenterCodeStats, error) {
	var stats codeCenterCodeStats
	now := common.GetTimestamp()
	if err := modelDB().Model(&RegistrationCode{}).Count(&stats.Total).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&RegistrationCode{}).Where("status = ?", RegistrationCodeStatusEnabled).Count(&stats.Enabled).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&RegistrationCode{}).Where("status = ?", RegistrationCodeStatusDisabled).Count(&stats.Disabled).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&RegistrationCode{}).Where("max_uses > 0 AND used_count >= max_uses").Count(&stats.Used).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&RegistrationCode{}).Where("expires_at != 0 AND expires_at < ?", now).Count(&stats.Expired).Error; err != nil {
		return stats, err
	}
	return stats, nil
}

func countSubscriptionCodeStats() (codeCenterCodeStats, error) {
	var stats codeCenterCodeStats
	now := common.GetTimestamp()
	if err := modelDB().Model(&SubscriptionCode{}).Count(&stats.Total).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&SubscriptionCode{}).Where("status = ?", SubscriptionCodeStatusEnabled).Count(&stats.Enabled).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&SubscriptionCode{}).Where("status = ?", SubscriptionCodeStatusDisabled).Count(&stats.Disabled).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&SubscriptionCode{}).Where("status = ?", SubscriptionCodeStatusUsed).Count(&stats.Used).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&SubscriptionCode{}).Where("expires_at != 0 AND expires_at < ?", now).Count(&stats.Expired).Error; err != nil {
		return stats, err
	}
	return stats, nil
}

func countRedemptionStats() (codeCenterCodeStats, error) {
	var stats codeCenterCodeStats
	now := common.GetTimestamp()
	if err := modelDB().Model(&model.Redemption{}).Count(&stats.Total).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&model.Redemption{}).Where("status = ?", common.RedemptionCodeStatusEnabled).Count(&stats.Enabled).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&model.Redemption{}).Where("status = ?", common.RedemptionCodeStatusDisabled).Count(&stats.Disabled).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&model.Redemption{}).Where("status = ?", common.RedemptionCodeStatusUsed).Count(&stats.Used).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&model.Redemption{}).Where("expired_time != 0 AND expired_time < ?", now).Count(&stats.Expired).Error; err != nil {
		return stats, err
	}
	return stats, nil
}

func countOrderClaimStats() (codeCenterOrderClaimStats, error) {
	var stats codeCenterOrderClaimStats
	if err := modelDB().Model(&OrderClaim{}).Count(&stats.Total).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&OrderClaim{}).Where("claim_status = ?", OrderClaimStatusPendingReview).Count(&stats.PendingReview).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&OrderClaim{}).Where("claim_status = ?", OrderClaimStatusApproved).Count(&stats.Approved).Error; err != nil {
		return stats, err
	}
	if err := modelDB().Model(&OrderClaim{}).Where("claim_status = ?", OrderClaimStatusRejected).Count(&stats.Rejected).Error; err != nil {
		return stats, err
	}
	return stats, nil
}

func countPublicationStats() (codeCenterPublicationStats, error) {
	var stats codeCenterPublicationStats
	if err := modelDB().Model(&CodePublication{}).Count(&stats.Total).Error; err != nil {
		return stats, err
	}
	for _, item := range []struct {
		status string
		field  *int64
	}{
		{CodePublicationStatusPendingDelivery, &stats.PendingDelivery},
		{CodePublicationStatusPublished, &stats.Published},
		{CodePublicationStatusDelivered, &stats.Delivered},
		{CodePublicationStatusClaimed, &stats.Claimed},
		{CodePublicationStatusUsed, &stats.Used},
		{CodePublicationStatusRevoked, &stats.Revoked},
	} {
		if err := modelDB().Model(&CodePublication{}).Where("publication_status = ?", item.status).Count(item.field).Error; err != nil {
			return stats, err
		}
	}
	return stats, nil
}

func HandleCodeCenterStats(c *gin.Context) {
	registrationStats, err := countRegistrationCodeStats()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	subscriptionStats, err := countSubscriptionCodeStats()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	redemptionStats, err := countRedemptionStats()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	orderClaimStats, err := countOrderClaimStats()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	publicationStats, err := countPublicationStats()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, codeCenterStatsPayload{
		RegistrationCodes: registrationStats,
		SubscriptionCodes: subscriptionStats,
		Redemptions:       redemptionStats,
		OrderClaims:       orderClaimStats,
		Publications:      publicationStats,
	})
}

func HandleCodeOperationHistory(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filters, err := buildCodeOperationLogQuery(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	logs, total, err := GetCodeOperationLogs(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
}

func HandleCreateCodeOperationHistoryExportLog(c *gin.Context) {
	payload := &codeOperationExportPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	payload.CodeType = strings.TrimSpace(payload.CodeType)
	payload.FileName = strings.TrimSpace(payload.FileName)
	payload.BatchNo = strings.TrimSpace(payload.BatchNo)
	payload.TargetSummary = strings.TrimSpace(payload.TargetSummary)
	payload.Filters = strings.TrimSpace(payload.Filters)
	payload.Notes = strings.TrimSpace(payload.Notes)
	if !isSupportedCodeType(payload.CodeType) {
		common.ApiErrorMsg(c, "Invalid code type")
		return
	}
	recordCodeOperationLog(c, &CodeOperationLog{
		CodeType:      payload.CodeType,
		OperationType: CodeOperationExport,
		FileName:      payload.FileName,
		BatchNo:       payload.BatchNo,
		TargetSummary: payload.TargetSummary,
		Filters:       payload.Filters,
		TotalCount:    payload.TotalCount,
		SuccessCount:  payload.SuccessCount,
		FailedCount:   payload.FailedCount,
		Notes:         payload.Notes,
	})
	common.ApiSuccess(c, nil)
}
