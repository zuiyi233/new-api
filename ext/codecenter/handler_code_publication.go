package codecenter

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

type codePublicationLegacyPublishInputRaw struct {
	PublicationID      int    `json:"publication_id"`
	PublicationIDAlt   int    `json:"publicationId"`
	PublicationIDByID  int    `json:"id"`
	Action             string `json:"action"`
	DeliveryChannel    string `json:"delivery_channel"`
	DeliveryChannelAlt string `json:"deliveryChannel"`
	RevokeReason       string `json:"revoke_reason"`
	RevokeReasonAlt    string `json:"revokeReason"`
	Notes              string `json:"notes"`
}

type codePublicationLegacyPublishInput struct {
	PublicationID   int
	Action          string
	DeliveryChannel string
	RevokeReason    string
	Notes           string
}

func (i *codePublicationLegacyPublishInput) UnmarshalJSON(data []byte) error {
	var raw codePublicationLegacyPublishInputRaw
	if err := common.Unmarshal(data, &raw); err != nil {
		return err
	}
	i.PublicationID = raw.PublicationID
	if i.PublicationID <= 0 {
		i.PublicationID = raw.PublicationIDAlt
	}
	if i.PublicationID <= 0 {
		i.PublicationID = raw.PublicationIDByID
	}
	i.Action = raw.Action
	i.DeliveryChannel = raw.DeliveryChannel
	if i.DeliveryChannel == "" {
		i.DeliveryChannel = raw.DeliveryChannelAlt
	}
	i.RevokeReason = raw.RevokeReason
	if i.RevokeReason == "" {
		i.RevokeReason = raw.RevokeReasonAlt
	}
	i.Notes = raw.Notes
	return nil
}

func buildCodePublicationQuery(c *gin.Context) (CodePublicationQuery, error) {
	filters := CodePublicationQuery{
		Keyword:            strings.TrimSpace(c.Query("keyword")),
		PublicationStatus:  strings.TrimSpace(c.Query("publication_status")),
		CodeType:           strings.TrimSpace(c.Query("code_type")),
		SourcePlatform:     strings.TrimSpace(c.Query("source_platform")),
		ExternalOrderNo:    strings.TrimSpace(c.Query("external_order_no")),
		ClaimedProduct:     strings.TrimSpace(c.Query("claimed_product")),
		PublicationChannel: strings.TrimSpace(c.Query("publication_channel")),
	}
	var err error
	if filters.CodeId, err = parsePositiveIntQuery(c.Query("code_id"), "code"); err != nil {
		return filters, err
	}
	if filters.OrderClaimId, err = parsePositiveIntQuery(c.Query("order_claim_id"), "order claim"); err != nil {
		return filters, err
	}
	if filters.TargetUserId, err = parsePositiveIntQuery(c.Query("target_user_id"), "target user"); err != nil {
		return filters, err
	}
	if filters.PublishedBy, err = parsePositiveIntQuery(c.Query("published_by"), "publisher"); err != nil {
		return filters, err
	}
	if filters.PublishedFrom, err = parseTimestampQuery(c.Query("published_from"), "published_from"); err != nil {
		return filters, err
	}
	if filters.PublishedTo, err = parseTimestampQuery(c.Query("published_to"), "published_to"); err != nil {
		return filters, err
	}
	return filters, nil
}

func buildCodeDeliveryQuery(c *gin.Context) (CodeDeliveryQuery, error) {
	filters := CodeDeliveryQuery{
		Keyword:         strings.TrimSpace(c.Query("keyword")),
		DeliveryStatus:  strings.TrimSpace(c.Query("delivery_status")),
		CodeType:        strings.TrimSpace(c.Query("code_type")),
		SourcePlatform:  strings.TrimSpace(c.Query("source_platform")),
		ExternalOrderNo: strings.TrimSpace(c.Query("external_order_no")),
		ClaimedProduct:  strings.TrimSpace(c.Query("claimed_product")),
		DeliveryChannel: strings.TrimSpace(c.Query("delivery_channel")),
	}
	var err error
	if filters.PublicationId, err = parsePositiveIntQuery(c.Query("publication_id"), "publication"); err != nil {
		return filters, err
	}
	if filters.OrderClaimId, err = parsePositiveIntQuery(c.Query("order_claim_id"), "order claim"); err != nil {
		return filters, err
	}
	if filters.TargetUserId, err = parsePositiveIntQuery(c.Query("target_user_id"), "target user"); err != nil {
		return filters, err
	}
	if filters.DeliveredBy, err = parsePositiveIntQuery(c.Query("delivered_by"), "delivered_by"); err != nil {
		return filters, err
	}
	if filters.AttemptNo, err = parsePositiveIntQuery(c.Query("attempt_no"), "attempt_no"); err != nil {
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

func HandleListCodePublications(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filters, err := buildCodePublicationQuery(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items, total, err := GetAllCodePublications(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

func HandleGetCodePublication(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid publication ID")
		return
	}
	item, err := GetCodePublicationById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandleGetCodePublicationDetail(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid publication ID")
		return
	}
	item, err := GetCodePublicationDetail(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandleListCodeDeliveries(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filters, err := buildCodeDeliveryQuery(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items, total, err := GetAllCodeDeliveries(pageInfo.GetStartIdx(), pageInfo.GetPageSize(), filters)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, pageInfo)
}

func HandleGetCodeDelivery(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid delivery ID")
		return
	}
	item, err := GetCodeDeliveryById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandleGetCodeDeliveryDetail(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid delivery ID")
		return
	}
	item, err := GetCodeDeliveryDetail(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandleUpdateCodeDeliveryStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid delivery ID")
		return
	}
	payload := &CodeDeliveryUpdateInput{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	item, err := UpdateCodeDeliveryStatus(id, c.GetInt("id"), payload)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandleReissueCodePublication(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid publication ID")
		return
	}
	payload := &CodePublicationActionInput{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	item, err := ReissueCodePublication(id, c.GetInt("id"), payload)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandleRevokeCodePublication(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid publication ID")
		return
	}
	payload := &CodePublicationActionInput{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	item, err := RevokeCodePublication(id, c.GetInt("id"), payload)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandleRollbackCodePublication(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid publication ID")
		return
	}
	payload := &CodePublicationActionInput{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	item, err := RollbackCodePublication(id, c.GetInt("id"), payload)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}

func HandlePublishCodePublicationCompat(c *gin.Context) {
	payload := &codePublicationLegacyPublishInput{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		common.ApiError(c, err)
		return
	}
	if payload.PublicationID <= 0 {
		common.ApiErrorMsg(c, "publication_id is required")
		return
	}
	action := strings.ToLower(strings.TrimSpace(payload.Action))
	if action == "" {
		action = "reissue"
	}
	actionInput := &CodePublicationActionInput{
		DeliveryChannel: strings.TrimSpace(payload.DeliveryChannel),
		RevokeReason:    strings.TrimSpace(payload.RevokeReason),
		Notes:           strings.TrimSpace(payload.Notes),
	}
	var (
		item *CodeDelivery
		err  error
	)
	operatorId := c.GetInt("id")
	switch action {
	case "reissue":
		item, err = ReissueCodePublication(payload.PublicationID, operatorId, actionInput)
	case "revoke":
		item, err = RevokeCodePublication(payload.PublicationID, operatorId, actionInput)
	case "rollback":
		item, err = RollbackCodePublication(payload.PublicationID, operatorId, actionInput)
	default:
		common.ApiErrorMsg(c, "unsupported action: "+action)
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, item)
}
