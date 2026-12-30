package codecenter

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

func nextCodeDeliveryAttemptNoTx(tx *gorm.DB, publicationId int) (int, error) {
	var count int64
	if err := tx.Model(&CodeDelivery{}).Where("publication_id = ?", publicationId).Count(&count).Error; err != nil {
		return 0, err
	}
	return int(count) + 1, nil
}

func getLatestCodeDeliveryByPublicationIdTx(tx *gorm.DB, publicationId int) (*CodeDelivery, error) {
	if publicationId <= 0 {
		return nil, errors.New("invalid publication id")
	}
	delivery := &CodeDelivery{}
	if err := lockForUpdate(tx).
		Where("publication_id = ?", publicationId).
		Order("attempt_no desc, id desc").
		First(delivery).Error; err != nil {
		return nil, err
	}
	return delivery, nil
}

func createCodeDeliveryOperationLogTx(tx *gorm.DB, log *CodeDeliveryOperationLog) error {
	if log == nil {
		return nil
	}
	if tx == nil {
		tx = modelDB()
	}
	return tx.Create(log).Error
}

func applyDeliveryTimestampsByStatus(delivery *CodeDelivery, operatorId int, status string, now int64) {
	if delivery == nil {
		return
	}
	delivery.DeliveryStatus = status
	switch status {
	case CodePublicationStatusPendingDelivery:
		delivery.DeliveredBy = 0
		delivery.DeliveredAt = 0
		delivery.ClaimedAt = 0
		delivery.ClaimedByUserId = 0
		delivery.UsedAt = 0
		delivery.RevokedAt = 0
	case CodePublicationStatusDelivered:
		delivery.DeliveredBy = operatorId
		delivery.DeliveredAt = now
		delivery.ClaimedAt = 0
		delivery.ClaimedByUserId = 0
		delivery.UsedAt = 0
		delivery.RevokedAt = 0
	case CodePublicationStatusClaimed:
		delivery.DeliveredBy = operatorId
		delivery.DeliveredAt = now
		delivery.ClaimedAt = now
		if delivery.ClaimedByUserId == 0 {
			delivery.ClaimedByUserId = delivery.TargetUserId
		}
		delivery.UsedAt = 0
		delivery.RevokedAt = 0
	case CodePublicationStatusUsed:
		delivery.DeliveredBy = operatorId
		delivery.DeliveredAt = now
		delivery.ClaimedAt = now
		if delivery.ClaimedByUserId == 0 {
			delivery.ClaimedByUserId = delivery.TargetUserId
		}
		delivery.UsedAt = now
		delivery.RevokedAt = 0
	case CodePublicationStatusRevoked:
		delivery.RevokedAt = now
		if delivery.DeliveredAt == 0 {
			delivery.DeliveredAt = now
		}
		if delivery.DeliveredBy == 0 {
			delivery.DeliveredBy = operatorId
		}
	}
}

func buildDeliveryAttemptFromPrevious(previous *CodeDelivery, publication *CodePublication, attemptNo int, operatorId int, status string, operationType string, deliveryChannel string, revokeReason string, notes string, now int64) *CodeDelivery {
	next := &CodeDelivery{
		PublicationId:    publication.Id,
		OrderClaimId:     publication.OrderClaimId,
		CodeType:         publication.CodeType,
		CodeId:           publication.CodeId,
		CodeValue:        publication.CodeValue,
		AttemptNo:        attemptNo,
		ParentDeliveryId: 0,
		OperationType:    operationType,
		DeliveryStatus:   status,
		DeliveryChannel:  strings.TrimSpace(deliveryChannel),
		TargetUserId:     publication.TargetUserId,
		TargetContact:    publication.TargetContact,
		SourcePlatform:   publication.SourcePlatform,
		ExternalOrderNo:  publication.ExternalOrderNo,
		ClaimedProduct:   publication.ClaimedProduct,
		RevokeReason:     strings.TrimSpace(revokeReason),
		Notes:            strings.TrimSpace(notes),
		CreatedAt:        now,
	}
	if previous != nil {
		next.ParentDeliveryId = previous.Id
		if next.DeliveryChannel == "" {
			next.DeliveryChannel = previous.DeliveryChannel
		}
		if next.RevokeReason == "" {
			next.RevokeReason = previous.RevokeReason
		}
		next.ClaimedByUserId = previous.ClaimedByUserId
	}
	if next.DeliveryChannel == "" {
		next.DeliveryChannel = publication.PublicationChannel
	}
	if status != CodePublicationStatusRevoked {
		next.RevokeReason = ""
	}
	applyDeliveryTimestampsByStatus(next, operatorId, status, now)
	return next
}

func buildCodeObjectSummary(codeType string, codeId int) (*CodeObjectSummary, error) {
	if codeId <= 0 {
		return nil, nil
	}
	switch codeType {
	case OrderClaimGrantTypeSubscription:
		return buildSubscriptionObjectSummary(codeId)
	case OrderClaimGrantTypeSubscriptionCode:
		return buildSubscriptionCodeObjectSummary(codeId)
	case OrderClaimGrantTypeRegistrationCode:
		return buildRegistrationCodeObjectSummary(codeId)
	case OrderClaimGrantTypeRedemption:
		return buildRedemptionObjectSummary(codeId)
	default:
		return nil, nil
	}
}

func buildSubscriptionObjectSummary(codeId int) (*CodeObjectSummary, error) {
	subscription := &model.UserSubscription{}
	if err := modelDB().Where("id = ?", codeId).First(subscription).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	summary := &CodeObjectSummary{
		CodeType:              OrderClaimGrantTypeSubscription,
		ObjectId:              subscription.Id,
		GrantedSubscriptionId: subscription.Id,
		Status:                subscription.Status,
		StatusText:            subscription.Status,
		PlanId:                subscription.PlanId,
		SubscriptionStatus:    subscription.Status,
		SubscriptionStartTime: subscription.StartTime,
		SubscriptionEndTime:   subscription.EndTime,
	}
	if plan, err := model.GetSubscriptionPlanById(subscription.PlanId); err == nil && plan != nil {
		summary.Name = plan.Title
		summary.PlanTitle = plan.Title
	}
	return summary, nil
}

func buildSubscriptionCodeObjectSummary(codeId int) (*CodeObjectSummary, error) {
	subscriptionCode, err := GetSubscriptionCodeById(codeId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	summary := &CodeObjectSummary{
		CodeType:        OrderClaimGrantTypeSubscriptionCode,
		ObjectId:        subscriptionCode.Id,
		CodeValue:       subscriptionCode.Code,
		Name:            subscriptionCode.Name,
		Status:          strconv.Itoa(subscriptionCode.Status),
		StatusText:      strconv.Itoa(subscriptionCode.Status),
		PlanId:          subscriptionCode.PlanId,
		MaxUses:         subscriptionCode.MaxUses,
		UsedCount:       subscriptionCode.UsedCount,
		ExpiresAt:       subscriptionCode.ExpiresAt,
		CreatedBy:       subscriptionCode.CreatedBy,
		BatchNo:         subscriptionCode.BatchNo,
		CampaignName:    subscriptionCode.CampaignName,
		Channel:         subscriptionCode.Channel,
		SourcePlatform:  subscriptionCode.SourcePlatform,
		ExternalOrderNo: subscriptionCode.ExternalOrderNo,
		Notes:           subscriptionCode.Notes,
	}
	if plan, err := model.GetSubscriptionPlanById(subscriptionCode.PlanId); err == nil && plan != nil {
		summary.PlanTitle = plan.Title
	}
	return summary, nil
}

func buildRegistrationCodeObjectSummary(codeId int) (*CodeObjectSummary, error) {
	registrationCode, err := GetRegistrationCodeById(codeId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &CodeObjectSummary{
		CodeType:        OrderClaimGrantTypeRegistrationCode,
		ObjectId:        registrationCode.Id,
		CodeValue:       registrationCode.Code,
		Name:            registrationCode.Name,
		Status:          strconv.Itoa(registrationCode.Status),
		StatusText:      strconv.Itoa(registrationCode.Status),
		ProductKey:      registrationCode.ProductKey,
		MaxUses:         registrationCode.MaxUses,
		UsedCount:       registrationCode.UsedCount,
		ExpiresAt:       registrationCode.ExpiresAt,
		CreatedBy:       registrationCode.CreatedBy,
		BatchNo:         registrationCode.BatchNo,
		CampaignName:    registrationCode.CampaignName,
		Channel:         registrationCode.Channel,
		SourcePlatform:  registrationCode.SourcePlatform,
		ExternalOrderNo: registrationCode.ExternalOrderNo,
		Notes:           registrationCode.Notes,
	}, nil
}

func buildRedemptionObjectSummary(codeId int) (*CodeObjectSummary, error) {
	redemption, err := model.GetRedemptionById(codeId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &CodeObjectSummary{
		CodeType:   OrderClaimGrantTypeRedemption,
		ObjectId:   redemption.Id,
		CodeValue:  redemption.Key,
		Name:       redemption.Name,
		Status:     strconv.Itoa(redemption.Status),
		StatusText: strconv.Itoa(redemption.Status),
		Quota:      redemption.Quota,
		CreatedBy:  redemption.UserId,
		ExpiresAt:  redemption.ExpiredTime,
	}, nil
}

func getOptionalOrderClaimById(id int) (*OrderClaim, error) {
	if id <= 0 {
		return nil, nil
	}
	claim := &OrderClaim{}
	err := modelDB().Where("id = ?", id).First(claim).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return claim, nil
}

func CreateCodePublicationWithInitialDeliveryTx(tx *gorm.DB, input *CodePublicationCreateInput) (*CodePublication, *CodeDelivery, error) {
	if tx == nil {
		tx = modelDB()
	}
	if err := ValidateCodePublicationCreateInput(input); err != nil {
		return nil, nil, err
	}
	now := input.PublishedAt
	if now == 0 {
		now = common.GetTimestamp()
	}
	publicationStatus := CodePublicationStatusPublished
	deliveryStatus := CodePublicationStatusPendingDelivery
	if input.CodeType == OrderClaimGrantTypeSubscription {
		publicationStatus = CodePublicationStatusClaimed
		deliveryStatus = CodePublicationStatusClaimed
	}
	publication := &CodePublication{
		OrderClaimId:          input.OrderClaimId,
		CodeType:              input.CodeType,
		CodeId:                input.CodeId,
		CodeValue:             input.CodeValue,
		PublicationStatus:     publicationStatus,
		TargetUserId:          input.TargetUserId,
		TargetContact:         input.TargetContact,
		SourcePlatform:        input.SourcePlatform,
		ExternalOrderNo:       input.ExternalOrderNo,
		ClaimedProduct:        input.ClaimedProduct,
		GrantPlanId:           input.GrantPlanId,
		GrantProductKey:       input.GrantProductKey,
		GrantQuota:            input.GrantQuota,
		GrantedSubscriptionId: input.GrantedSubscriptionId,
		PublicationChannel:    input.PublicationChannel,
		PublishedBy:           input.PublishedBy,
		PublishedAt:           now,
		LastDeliveryStatus:    deliveryStatus,
		LastDeliveryAt:        now,
		Notes:                 input.Notes,
	}
	if err := tx.Create(publication).Error; err != nil {
		return nil, nil, err
	}
	delivery := buildDeliveryAttemptFromPrevious(nil, publication, 1, input.PublishedBy, deliveryStatus, CodeDeliveryOperationPublish, input.PublicationChannel, "", input.Notes, now)
	if err := tx.Create(delivery).Error; err != nil {
		return nil, nil, err
	}
	if err := createCodeDeliveryOperationLogTx(tx, &CodeDeliveryOperationLog{
		PublicationId:   publication.Id,
		DeliveryId:      delivery.Id,
		OperationType:   CodeDeliveryOperationPublish,
		FromStatus:      "",
		ToStatus:        deliveryStatus,
		OperatorId:      input.PublishedBy,
		DeliveryChannel: delivery.DeliveryChannel,
		Notes:           input.Notes,
		CreatedAt:       now,
	}); err != nil {
		return nil, nil, err
	}
	return publication, delivery, nil
}

type deliveryAttemptInput struct {
	base              *CodeDelivery
	fromStatus        string
	operatorId        int
	status            string
	operationType     string
	deliveryChannel   string
	revokeReason      string
	notes             string
	metaJSON          string
	publicationStatus string
}

func appendCodeDeliveryAttemptTx(tx *gorm.DB, publication *CodePublication, input deliveryAttemptInput) (*CodeDelivery, error) {
	now := common.GetTimestamp()
	attemptNo, err := nextCodeDeliveryAttemptNoTx(tx, publication.Id)
	if err != nil {
		return nil, err
	}
	delivery := buildDeliveryAttemptFromPrevious(
		input.base, publication, attemptNo, input.operatorId, input.status,
		input.operationType, input.deliveryChannel, input.revokeReason, input.notes, now,
	)
	if err := tx.Create(delivery).Error; err != nil {
		return nil, err
	}
	publication.PublicationStatus = input.publicationStatus
	publication.LastDeliveryStatus = delivery.DeliveryStatus
	publication.LastDeliveryAt = now
	if err := tx.Model(publication).Select("publication_status", "last_delivery_status", "last_delivery_at", "updated_at").Updates(publication).Error; err != nil {
		return nil, err
	}
	fromStatus := input.fromStatus
	if fromStatus == "" && input.base != nil {
		fromStatus = input.base.DeliveryStatus
	}
	if err := createCodeDeliveryOperationLogTx(tx, &CodeDeliveryOperationLog{
		PublicationId:   publication.Id,
		DeliveryId:      delivery.Id,
		OperationType:   delivery.OperationType,
		FromStatus:      fromStatus,
		ToStatus:        delivery.DeliveryStatus,
		OperatorId:      input.operatorId,
		DeliveryChannel: delivery.DeliveryChannel,
		RevokeReason:    delivery.RevokeReason,
		Notes:           delivery.Notes,
		MetaJSON:        input.metaJSON,
		CreatedAt:       now,
	}); err != nil {
		return nil, err
	}
	return delivery, nil
}

func UpdateCodeDeliveryStatus(id int, operatorId int, input *CodeDeliveryUpdateInput) (*CodeDelivery, error) {
	if id <= 0 {
		return nil, errors.New("invalid delivery id")
	}
	if operatorId <= 0 {
		return nil, errors.New("invalid operator")
	}
	if err := ValidateCodeDeliveryUpdateInput(input); err != nil {
		return nil, err
	}
	var updated *CodeDelivery
	err := modelDB().Transaction(func(tx *gorm.DB) error {
		target := &CodeDelivery{}
		if err := lockForUpdate(tx).Where("id = ?", id).First(target).Error; err != nil {
			return err
		}
		publication := &CodePublication{}
		if err := lockForUpdate(tx).Where("id = ?", target.PublicationId).First(publication).Error; err != nil {
			return err
		}
		latest, err := getLatestCodeDeliveryByPublicationIdTx(tx, publication.Id)
		if err != nil {
			return err
		}
		updated, err = appendCodeDeliveryAttemptTx(tx, publication, deliveryAttemptInput{
			base:              latest,
			fromStatus:        latest.DeliveryStatus,
			operatorId:        operatorId,
			status:            input.DeliveryStatus,
			operationType:     deliveryOperationTypeFromStatus(input.DeliveryStatus),
			deliveryChannel:   input.DeliveryChannel,
			revokeReason:      input.RevokeReason,
			notes:             input.Notes,
			publicationStatus: publicationStatusFromDeliveryStatus(input.DeliveryStatus),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	model.RecordLog(operatorId, model.LogTypeManage, common.NewMessage(
		"Updated code publication delivery status, delivery ID: {{id}}, new status: {{status}}",
		map[string]any{"id": id, "status": input.DeliveryStatus},
	))
	return updated, nil
}

func ReissueCodePublication(id int, operatorId int, input *CodePublicationActionInput) (*CodeDelivery, error) {
	if id <= 0 {
		return nil, errors.New("invalid publication id")
	}
	if operatorId <= 0 {
		return nil, errors.New("invalid operator")
	}
	if err := ValidateCodePublicationActionInput(input); err != nil {
		return nil, err
	}
	var created *CodeDelivery
	err := modelDB().Transaction(func(tx *gorm.DB) error {
		publication := &CodePublication{}
		if err := lockForUpdate(tx).Where("id = ?", id).First(publication).Error; err != nil {
			return err
		}
		latest, err := getLatestCodeDeliveryByPublicationIdTx(tx, publication.Id)
		if err != nil {
			return err
		}
		created, err = appendCodeDeliveryAttemptTx(tx, publication, deliveryAttemptInput{
			base:              latest,
			fromStatus:        latest.DeliveryStatus,
			operatorId:        operatorId,
			status:            CodePublicationStatusPendingDelivery,
			operationType:     CodeDeliveryOperationReissue,
			deliveryChannel:   input.DeliveryChannel,
			notes:             input.Notes,
			publicationStatus: CodePublicationStatusPublished,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	model.RecordLog(operatorId, model.LogTypeManage, common.NewMessage(
		"Reissued code publication, publication ID: {{id}}", map[string]any{"id": id},
	))
	return created, nil
}

func RevokeCodePublication(id int, operatorId int, input *CodePublicationActionInput) (*CodeDelivery, error) {
	if id <= 0 {
		return nil, errors.New("invalid publication id")
	}
	if operatorId <= 0 {
		return nil, errors.New("invalid operator")
	}
	if err := ValidateCodePublicationActionInput(input); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.RevokeReason) == "" {
		return nil, errors.New("revoke reason is required")
	}
	var created *CodeDelivery
	err := modelDB().Transaction(func(tx *gorm.DB) error {
		publication := &CodePublication{}
		if err := lockForUpdate(tx).Where("id = ?", id).First(publication).Error; err != nil {
			return err
		}
		latest, err := getLatestCodeDeliveryByPublicationIdTx(tx, publication.Id)
		if err != nil {
			return err
		}
		created, err = appendCodeDeliveryAttemptTx(tx, publication, deliveryAttemptInput{
			base:              latest,
			fromStatus:        latest.DeliveryStatus,
			operatorId:        operatorId,
			status:            CodePublicationStatusRevoked,
			operationType:     CodeDeliveryOperationMarkRevoked,
			deliveryChannel:   input.DeliveryChannel,
			revokeReason:      input.RevokeReason,
			notes:             input.Notes,
			publicationStatus: CodePublicationStatusRevoked,
		})
		if err != nil {
			return err
		}
		if err := revokePublishedResourcesTx(tx, publication); err != nil {
			model.RecordLog(operatorId, model.LogTypeManage, common.NewMessage(
				"Failed to revoke underlying resource for publication ID: {{id}}, error: {{error}}",
				map[string]any{"id": id, "error": err.Error()},
			))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	model.RecordLog(operatorId, model.LogTypeManage, common.NewMessage(
		"Revoked code publication, publication ID: {{id}}", map[string]any{"id": id},
	))
	return created, nil
}

func RollbackCodePublication(id int, operatorId int, input *CodePublicationActionInput) (*CodeDelivery, error) {
	if id <= 0 {
		return nil, errors.New("invalid publication id")
	}
	if operatorId <= 0 {
		return nil, errors.New("invalid operator")
	}
	if err := ValidateCodePublicationActionInput(input); err != nil {
		return nil, err
	}
	var created *CodeDelivery
	err := modelDB().Transaction(func(tx *gorm.DB) error {
		publication := &CodePublication{}
		if err := lockForUpdate(tx).Where("id = ?", id).First(publication).Error; err != nil {
			return err
		}
		latest, err := getLatestCodeDeliveryByPublicationIdTx(tx, publication.Id)
		if err != nil {
			return err
		}
		previous := &CodeDelivery{}
		if err := lockForUpdate(tx).
			Where("publication_id = ? AND id <> ?", publication.Id, latest.Id).
			Order("attempt_no desc, id desc").
			First(previous).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("no previous delivery status to roll back to")
			}
			return err
		}
		revokeReason := strings.TrimSpace(previous.RevokeReason)
		if revokeReason == "" {
			revokeReason = strings.TrimSpace(input.RevokeReason)
		}
		metaJSON := ""
		if data, err := common.Marshal(map[string]any{
			"rollback_from_delivery_id":   latest.Id,
			"rollback_target_delivery_id": previous.Id,
		}); err == nil {
			metaJSON = string(data)
		}
		created, err = appendCodeDeliveryAttemptTx(tx, publication, deliveryAttemptInput{
			base:              previous,
			fromStatus:        latest.DeliveryStatus,
			operatorId:        operatorId,
			status:            previous.DeliveryStatus,
			operationType:     CodeDeliveryOperationRollback,
			deliveryChannel:   input.DeliveryChannel,
			revokeReason:      revokeReason,
			notes:             input.Notes,
			metaJSON:          metaJSON,
			publicationStatus: publicationStatusFromDeliveryStatus(previous.DeliveryStatus),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	model.RecordLog(operatorId, model.LogTypeManage, common.NewMessage(
		"Rolled back code publication, publication ID: {{id}}", map[string]any{"id": id},
	))
	return created, nil
}

func revokePublishedResourcesTx(tx *gorm.DB, publication *CodePublication) error {
	now := common.GetTimestamp()
	switch publication.CodeType {
	case OrderClaimGrantTypeSubscription:
		if publication.GrantedSubscriptionId > 0 {
			return tx.Model(&model.UserSubscription{}).
				Where("id = ? AND status = ?", publication.GrantedSubscriptionId, "active").
				Updates(map[string]any{"status": "cancelled", "updated_at": now}).Error
		}
	case OrderClaimGrantTypeSubscriptionCode:
		if publication.CodeId > 0 {
			return tx.Model(&SubscriptionCode{}).
				Where("id = ? AND status = ?", publication.CodeId, SubscriptionCodeStatusEnabled).
				Updates(map[string]any{"status": SubscriptionCodeStatusDisabled, "updated_at": now}).Error
		}
	case OrderClaimGrantTypeRegistrationCode:
		if publication.CodeId > 0 {
			return tx.Model(&RegistrationCode{}).
				Where("id = ? AND status = ?", publication.CodeId, RegistrationCodeStatusEnabled).
				Updates(map[string]any{"status": RegistrationCodeStatusDisabled, "updated_at": now}).Error
		}
	case OrderClaimGrantTypeRedemption:
		if publication.CodeId > 0 {
			return tx.Model(&model.Redemption{}).
				Where("id = ? AND status = ?", publication.CodeId, common.RedemptionCodeStatusEnabled).
				Update("status", common.RedemptionCodeStatusDisabled).Error
		}
	}
	return nil
}

func GetCodePublicationDetail(id int) (*CodePublicationDetail, error) {
	publication, err := GetCodePublicationById(id)
	if err != nil {
		return nil, err
	}
	orderClaim, err := getOptionalOrderClaimById(publication.OrderClaimId)
	if err != nil {
		return nil, err
	}
	codeObject, err := buildCodeObjectSummary(publication.CodeType, publication.CodeId)
	if err != nil {
		return nil, err
	}
	deliveries, err := GetCodeDeliveriesByPublicationId(publication.Id, 100)
	if err != nil {
		return nil, err
	}
	logs, err := GetCodeDeliveryOperationLogsByRelation(publication.Id, 0, 200)
	if err != nil {
		return nil, err
	}
	return &CodePublicationDetail{
		Publication:   publication,
		OrderClaim:    orderClaim,
		CodeObject:    codeObject,
		Deliveries:    deliveries,
		OperationLogs: logs,
	}, nil
}

func GetCodeDeliveryDetail(id int) (*CodeDeliveryDetail, error) {
	delivery, err := GetCodeDeliveryById(id)
	if err != nil {
		return nil, err
	}
	publication, err := GetCodePublicationById(delivery.PublicationId)
	if err != nil {
		return nil, err
	}
	orderClaim, err := getOptionalOrderClaimById(publication.OrderClaimId)
	if err != nil {
		return nil, err
	}
	codeObject, err := buildCodeObjectSummary(publication.CodeType, publication.CodeId)
	if err != nil {
		return nil, err
	}
	deliveries, err := GetCodeDeliveriesByPublicationId(publication.Id, 100)
	if err != nil {
		return nil, err
	}
	logs, err := GetCodeDeliveryOperationLogsByRelation(publication.Id, 0, 200)
	if err != nil {
		return nil, err
	}
	return &CodeDeliveryDetail{
		Delivery:      delivery,
		Publication:   publication,
		OrderClaim:    orderClaim,
		CodeObject:    codeObject,
		Deliveries:    deliveries,
		OperationLogs: logs,
	}, nil
}
