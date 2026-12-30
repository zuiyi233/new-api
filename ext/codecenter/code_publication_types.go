package codecenter

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	CodeDeliveryOperationPublish       = "publish"
	CodeDeliveryOperationMarkPending   = "mark_pending_delivery"
	CodeDeliveryOperationMarkDelivered = "mark_delivered"
	CodeDeliveryOperationMarkClaimed   = "mark_claimed"
	CodeDeliveryOperationMarkUsed      = "mark_used"
	CodeDeliveryOperationMarkRevoked   = "mark_revoked"
	CodeDeliveryOperationReissue       = "reissue"
	CodeDeliveryOperationRollback      = "rollback"
)

type CodePublication struct {
	Id                    int            `json:"id"`
	OrderClaimId          int            `json:"order_claim_id" gorm:"index"`
	CodeType              string         `json:"code_type" gorm:"type:varchar(32);index"`
	CodeId                int            `json:"code_id" gorm:"index"`
	CodeValue             string         `json:"code_value" gorm:"type:varchar(128)"`
	PublicationStatus     string         `json:"publication_status" gorm:"type:varchar(32);index"`
	TargetUserId          int            `json:"target_user_id" gorm:"index"`
	TargetContact         string         `json:"target_contact" gorm:"type:varchar(128);index"`
	SourcePlatform        string         `json:"source_platform" gorm:"type:varchar(64);index"`
	ExternalOrderNo       string         `json:"external_order_no" gorm:"type:varchar(128);index"`
	ClaimedProduct        string         `json:"claimed_product" gorm:"type:varchar(128);index"`
	GrantPlanId           int            `json:"grant_plan_id" gorm:"index"`
	GrantProductKey       string         `json:"grant_product_key" gorm:"type:varchar(64);index"`
	GrantQuota            int            `json:"grant_quota"`
	GrantedSubscriptionId int            `json:"granted_subscription_id" gorm:"index"`
	PublicationChannel    string         `json:"publication_channel" gorm:"type:varchar(64);index"`
	PublishedBy           int            `json:"published_by" gorm:"index"`
	PublishedAt           int64          `json:"published_at" gorm:"bigint;index"`
	LastDeliveryStatus    string         `json:"last_delivery_status" gorm:"type:varchar(32);index"`
	LastDeliveryAt        int64          `json:"last_delivery_at" gorm:"bigint"`
	Notes                 string         `json:"notes" gorm:"type:text"`
	CreatedAt             int64          `json:"created_at" gorm:"bigint;index"`
	UpdatedAt             int64          `json:"updated_at" gorm:"bigint"`
	DeletedAt             gorm.DeletedAt `json:"-" gorm:"index"`
}

func (CodePublication) TableName() string {
	return "code_publications"
}

type CodeDelivery struct {
	Id               int            `json:"id"`
	PublicationId    int            `json:"publication_id" gorm:"index"`
	OrderClaimId     int            `json:"order_claim_id" gorm:"index"`
	CodeType         string         `json:"code_type" gorm:"type:varchar(32);index"`
	CodeId           int            `json:"code_id" gorm:"index"`
	CodeValue        string         `json:"code_value" gorm:"type:varchar(128)"`
	AttemptNo        int            `json:"attempt_no" gorm:"index"`
	ParentDeliveryId int            `json:"parent_delivery_id" gorm:"index"`
	OperationType    string         `json:"operation_type" gorm:"type:varchar(32);index"`
	DeliveryStatus   string         `json:"delivery_status" gorm:"type:varchar(32);index"`
	DeliveryChannel  string         `json:"delivery_channel" gorm:"type:varchar(64);index"`
	TargetUserId     int            `json:"target_user_id" gorm:"index"`
	TargetContact    string         `json:"target_contact" gorm:"type:varchar(128);index"`
	SourcePlatform   string         `json:"source_platform" gorm:"type:varchar(64);index"`
	ExternalOrderNo  string         `json:"external_order_no" gorm:"type:varchar(128);index"`
	ClaimedProduct   string         `json:"claimed_product" gorm:"type:varchar(128);index"`
	DeliveredBy      int            `json:"delivered_by" gorm:"index"`
	DeliveredAt      int64          `json:"delivered_at" gorm:"bigint;index"`
	ClaimedByUserId  int            `json:"claimed_by_user_id" gorm:"index"`
	ClaimedAt        int64          `json:"claimed_at" gorm:"bigint"`
	UsedAt           int64          `json:"used_at" gorm:"bigint"`
	RevokedAt        int64          `json:"revoked_at" gorm:"bigint"`
	RevokeReason     string         `json:"revoke_reason" gorm:"type:text"`
	Notes            string         `json:"notes" gorm:"type:text"`
	CreatedAt        int64          `json:"created_at" gorm:"bigint;index"`
	UpdatedAt        int64          `json:"updated_at" gorm:"bigint"`
	DeletedAt        gorm.DeletedAt `json:"-" gorm:"index"`
}

func (CodeDelivery) TableName() string {
	return "code_deliveries"
}

type CodeDeliveryOperationLog struct {
	Id              int            `json:"id"`
	PublicationId   int            `json:"publication_id" gorm:"index"`
	DeliveryId      int            `json:"delivery_id" gorm:"index"`
	OperationType   string         `json:"operation_type" gorm:"type:varchar(32);index"`
	FromStatus      string         `json:"from_status" gorm:"type:varchar(32);index"`
	ToStatus        string         `json:"to_status" gorm:"type:varchar(32);index"`
	OperatorId      int            `json:"operator_id" gorm:"index"`
	DeliveryChannel string         `json:"delivery_channel" gorm:"type:varchar(64);index"`
	RevokeReason    string         `json:"revoke_reason" gorm:"type:text"`
	Notes           string         `json:"notes" gorm:"type:text"`
	MetaJSON        string         `json:"meta_json" gorm:"type:text"`
	CreatedAt       int64          `json:"created_at" gorm:"bigint;index"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

func (CodeDeliveryOperationLog) TableName() string {
	return "code_delivery_operation_logs"
}

type CodeDeliveryOperationLogView struct {
	Id              int    `json:"id"`
	PublicationId   int    `json:"publication_id"`
	DeliveryId      int    `json:"delivery_id"`
	OperationType   string `json:"operation_type"`
	FromStatus      string `json:"from_status"`
	ToStatus        string `json:"to_status"`
	OperatorId      int    `json:"operator_id"`
	OperatorName    string `json:"operator_name"`
	DeliveryChannel string `json:"delivery_channel"`
	RevokeReason    string `json:"revoke_reason"`
	Notes           string `json:"notes"`
	MetaJSON        string `json:"meta_json"`
	CreatedAt       int64  `json:"created_at"`
}

type CodePublicationQuery struct {
	Keyword            string
	PublicationStatus  string
	CodeType           string
	CodeId             int
	OrderClaimId       int
	TargetUserId       int
	SourcePlatform     string
	ExternalOrderNo    string
	ClaimedProduct     string
	PublicationChannel string
	PublishedBy        int
	PublishedFrom      int64
	PublishedTo        int64
}

type CodeDeliveryQuery struct {
	Keyword         string
	DeliveryStatus  string
	CodeType        string
	PublicationId   int
	OrderClaimId    int
	TargetUserId    int
	SourcePlatform  string
	ExternalOrderNo string
	ClaimedProduct  string
	DeliveryChannel string
	DeliveredBy     int
	AttemptNo       int
	CreatedFrom     int64
	CreatedTo       int64
}

type CodePublicationCreateInput struct {
	OrderClaimId          int
	CodeType              string
	CodeId                int
	CodeValue             string
	TargetUserId          int
	TargetContact         string
	SourcePlatform        string
	ExternalOrderNo       string
	ClaimedProduct        string
	GrantPlanId           int
	GrantProductKey       string
	GrantQuota            int
	GrantedSubscriptionId int
	PublicationChannel    string
	PublishedBy           int
	PublishedAt           int64
	Notes                 string
}

type CodeDeliveryUpdateInput struct {
	DeliveryStatus  string `json:"delivery_status"`
	DeliveryChannel string `json:"delivery_channel"`
	RevokeReason    string `json:"revoke_reason"`
	Notes           string `json:"notes"`
}

type CodePublicationActionInput struct {
	DeliveryChannel string `json:"delivery_channel"`
	RevokeReason    string `json:"revoke_reason"`
	Notes           string `json:"notes"`
}

type CodeObjectSummary struct {
	CodeType              string `json:"code_type"`
	ObjectId              int    `json:"object_id"`
	CodeValue             string `json:"code_value"`
	Name                  string `json:"name"`
	Status                string `json:"status"`
	StatusText            string `json:"status_text"`
	ProductKey            string `json:"product_key"`
	PlanId                int    `json:"plan_id"`
	PlanTitle             string `json:"plan_title"`
	Quota                 int    `json:"quota"`
	MaxUses               int    `json:"max_uses"`
	UsedCount             int    `json:"used_count"`
	ExpiresAt             int64  `json:"expires_at"`
	CreatedBy             int    `json:"created_by"`
	BatchNo               string `json:"batch_no"`
	CampaignName          string `json:"campaign_name"`
	Channel               string `json:"channel"`
	SourcePlatform        string `json:"source_platform"`
	ExternalOrderNo       string `json:"external_order_no"`
	Notes                 string `json:"notes"`
	GrantedSubscriptionId int    `json:"granted_subscription_id"`
	SubscriptionStatus    string `json:"subscription_status"`
	SubscriptionStartTime int64  `json:"subscription_start_time"`
	SubscriptionEndTime   int64  `json:"subscription_end_time"`
}

type CodePublicationDetail struct {
	Publication   *CodePublication                `json:"publication"`
	OrderClaim    *OrderClaim                     `json:"order_claim,omitempty"`
	CodeObject    *CodeObjectSummary              `json:"code_object,omitempty"`
	Deliveries    []*CodeDelivery                 `json:"deliveries"`
	OperationLogs []*CodeDeliveryOperationLogView `json:"operation_logs"`
}

type CodeDeliveryDetail struct {
	Delivery      *CodeDelivery                   `json:"delivery"`
	Publication   *CodePublication                `json:"publication,omitempty"`
	OrderClaim    *OrderClaim                     `json:"order_claim,omitempty"`
	CodeObject    *CodeObjectSummary              `json:"code_object,omitempty"`
	Deliveries    []*CodeDelivery                 `json:"deliveries"`
	OperationLogs []*CodeDeliveryOperationLogView `json:"operation_logs"`
}

func (publication *CodePublication) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	if publication.CreatedAt == 0 {
		publication.CreatedAt = now
	}
	publication.UpdatedAt = now
	if publication.PublishedAt == 0 {
		publication.PublishedAt = now
	}
	publication.trimFields()
	return nil
}

func (publication *CodePublication) BeforeUpdate(tx *gorm.DB) error {
	publication.UpdatedAt = common.GetTimestamp()
	publication.trimFields()
	return nil
}

func (publication *CodePublication) trimFields() {
	publication.CodeType = strings.TrimSpace(publication.CodeType)
	publication.CodeValue = strings.TrimSpace(publication.CodeValue)
	publication.PublicationStatus = strings.TrimSpace(publication.PublicationStatus)
	publication.TargetContact = strings.TrimSpace(publication.TargetContact)
	publication.SourcePlatform = strings.TrimSpace(publication.SourcePlatform)
	publication.ExternalOrderNo = strings.TrimSpace(publication.ExternalOrderNo)
	publication.ClaimedProduct = strings.TrimSpace(publication.ClaimedProduct)
	publication.GrantProductKey = strings.TrimSpace(publication.GrantProductKey)
	publication.PublicationChannel = strings.TrimSpace(publication.PublicationChannel)
	publication.LastDeliveryStatus = strings.TrimSpace(publication.LastDeliveryStatus)
	publication.Notes = strings.TrimSpace(publication.Notes)
}

func (delivery *CodeDelivery) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	if delivery.CreatedAt == 0 {
		delivery.CreatedAt = now
	}
	delivery.UpdatedAt = now
	delivery.trimFields()
	return nil
}

func (delivery *CodeDelivery) BeforeUpdate(tx *gorm.DB) error {
	delivery.UpdatedAt = common.GetTimestamp()
	delivery.trimFields()
	return nil
}

func (delivery *CodeDelivery) trimFields() {
	delivery.CodeType = strings.TrimSpace(delivery.CodeType)
	delivery.CodeValue = strings.TrimSpace(delivery.CodeValue)
	delivery.OperationType = strings.TrimSpace(delivery.OperationType)
	delivery.DeliveryStatus = strings.TrimSpace(delivery.DeliveryStatus)
	delivery.DeliveryChannel = strings.TrimSpace(delivery.DeliveryChannel)
	delivery.TargetContact = strings.TrimSpace(delivery.TargetContact)
	delivery.SourcePlatform = strings.TrimSpace(delivery.SourcePlatform)
	delivery.ExternalOrderNo = strings.TrimSpace(delivery.ExternalOrderNo)
	delivery.ClaimedProduct = strings.TrimSpace(delivery.ClaimedProduct)
	delivery.RevokeReason = strings.TrimSpace(delivery.RevokeReason)
	delivery.Notes = strings.TrimSpace(delivery.Notes)
}

func (log *CodeDeliveryOperationLog) BeforeCreate(tx *gorm.DB) error {
	if log.CreatedAt == 0 {
		log.CreatedAt = common.GetTimestamp()
	}
	log.OperationType = strings.TrimSpace(log.OperationType)
	log.FromStatus = strings.TrimSpace(log.FromStatus)
	log.ToStatus = strings.TrimSpace(log.ToStatus)
	log.DeliveryChannel = strings.TrimSpace(log.DeliveryChannel)
	log.RevokeReason = strings.TrimSpace(log.RevokeReason)
	log.Notes = strings.TrimSpace(log.Notes)
	log.MetaJSON = strings.TrimSpace(log.MetaJSON)
	return nil
}

func isValidCodePublicationStatus(status string) bool {
	switch status {
	case CodePublicationStatusPendingDelivery, CodePublicationStatusPublished,
		CodePublicationStatusDelivered, CodePublicationStatusClaimed,
		CodePublicationStatusUsed, CodePublicationStatusRevoked:
		return true
	default:
		return false
	}
}

func publicationStatusFromDeliveryStatus(status string) string {
	switch status {
	case CodePublicationStatusPendingDelivery:
		return CodePublicationStatusPublished
	case CodePublicationStatusDelivered, CodePublicationStatusClaimed,
		CodePublicationStatusUsed, CodePublicationStatusRevoked:
		return status
	default:
		return CodePublicationStatusPublished
	}
}

func deliveryOperationTypeFromStatus(status string) string {
	switch status {
	case CodePublicationStatusPendingDelivery:
		return CodeDeliveryOperationMarkPending
	case CodePublicationStatusDelivered:
		return CodeDeliveryOperationMarkDelivered
	case CodePublicationStatusClaimed:
		return CodeDeliveryOperationMarkClaimed
	case CodePublicationStatusUsed:
		return CodeDeliveryOperationMarkUsed
	case CodePublicationStatusRevoked:
		return CodeDeliveryOperationMarkRevoked
	default:
		return CodeDeliveryOperationPublish
	}
}

func applyCodePublicationFilters(query *gorm.DB, filters CodePublicationQuery) *gorm.DB {
	if keyword := strings.TrimSpace(filters.Keyword); keyword != "" {
		pattern := likeContains(keyword)
		if id, convErr := strconv.Atoi(keyword); convErr == nil {
			query = query.Where(
				"id = ? OR order_claim_id = ? OR code_id = ? OR code_value LIKE ? ESCAPE '!' OR target_contact LIKE ? ESCAPE '!' OR external_order_no LIKE ? ESCAPE '!' OR claimed_product LIKE ? ESCAPE '!'",
				id, id, id, pattern, pattern, pattern, pattern,
			)
		} else {
			query = query.Where(
				"code_value LIKE ? ESCAPE '!' OR target_contact LIKE ? ESCAPE '!' OR external_order_no LIKE ? ESCAPE '!' OR claimed_product LIKE ? ESCAPE '!'",
				pattern, pattern, pattern, pattern,
			)
		}
	}
	if value := strings.TrimSpace(filters.PublicationStatus); value != "" {
		query = query.Where("publication_status = ?", value)
	}
	if value := strings.TrimSpace(filters.CodeType); value != "" {
		query = query.Where("code_type = ?", value)
	}
	if filters.CodeId > 0 {
		query = query.Where("code_id = ?", filters.CodeId)
	}
	if filters.OrderClaimId > 0 {
		query = query.Where("order_claim_id = ?", filters.OrderClaimId)
	}
	if filters.TargetUserId > 0 {
		query = query.Where("target_user_id = ?", filters.TargetUserId)
	}
	if value := strings.TrimSpace(filters.SourcePlatform); value != "" {
		query = query.Where("source_platform LIKE ? ESCAPE '!'", likeContains(value))
	}
	if value := strings.TrimSpace(filters.ExternalOrderNo); value != "" {
		query = query.Where("external_order_no LIKE ? ESCAPE '!'", likeContains(value))
	}
	if value := strings.TrimSpace(filters.ClaimedProduct); value != "" {
		query = query.Where("claimed_product LIKE ? ESCAPE '!'", likeContains(value))
	}
	if value := strings.TrimSpace(filters.PublicationChannel); value != "" {
		query = query.Where("publication_channel LIKE ? ESCAPE '!'", likeContains(value))
	}
	if filters.PublishedBy > 0 {
		query = query.Where("published_by = ?", filters.PublishedBy)
	}
	if filters.PublishedFrom > 0 {
		query = query.Where("published_at >= ?", filters.PublishedFrom)
	}
	if filters.PublishedTo > 0 {
		query = query.Where("published_at <= ?", filters.PublishedTo)
	}
	return query
}

func applyCodeDeliveryFilters(query *gorm.DB, filters CodeDeliveryQuery) *gorm.DB {
	if keyword := strings.TrimSpace(filters.Keyword); keyword != "" {
		pattern := likeContains(keyword)
		if id, convErr := strconv.Atoi(keyword); convErr == nil {
			query = query.Where(
				"id = ? OR publication_id = ? OR order_claim_id = ? OR code_id = ? OR code_value LIKE ? ESCAPE '!' OR target_contact LIKE ? ESCAPE '!' OR external_order_no LIKE ? ESCAPE '!' OR claimed_product LIKE ? ESCAPE '!'",
				id, id, id, id, pattern, pattern, pattern, pattern,
			)
		} else {
			query = query.Where(
				"code_value LIKE ? ESCAPE '!' OR target_contact LIKE ? ESCAPE '!' OR external_order_no LIKE ? ESCAPE '!' OR claimed_product LIKE ? ESCAPE '!'",
				pattern, pattern, pattern, pattern,
			)
		}
	}
	if value := strings.TrimSpace(filters.DeliveryStatus); value != "" {
		query = query.Where("delivery_status = ?", value)
	}
	if value := strings.TrimSpace(filters.CodeType); value != "" {
		query = query.Where("code_type = ?", value)
	}
	if filters.PublicationId > 0 {
		query = query.Where("publication_id = ?", filters.PublicationId)
	}
	if filters.OrderClaimId > 0 {
		query = query.Where("order_claim_id = ?", filters.OrderClaimId)
	}
	if filters.TargetUserId > 0 {
		query = query.Where("target_user_id = ?", filters.TargetUserId)
	}
	if value := strings.TrimSpace(filters.SourcePlatform); value != "" {
		query = query.Where("source_platform LIKE ? ESCAPE '!'", likeContains(value))
	}
	if value := strings.TrimSpace(filters.ExternalOrderNo); value != "" {
		query = query.Where("external_order_no LIKE ? ESCAPE '!'", likeContains(value))
	}
	if value := strings.TrimSpace(filters.ClaimedProduct); value != "" {
		query = query.Where("claimed_product LIKE ? ESCAPE '!'", likeContains(value))
	}
	if value := strings.TrimSpace(filters.DeliveryChannel); value != "" {
		query = query.Where("delivery_channel LIKE ? ESCAPE '!'", likeContains(value))
	}
	if filters.DeliveredBy > 0 {
		query = query.Where("delivered_by = ?", filters.DeliveredBy)
	}
	if filters.AttemptNo > 0 {
		query = query.Where("attempt_no = ?", filters.AttemptNo)
	}
	if filters.CreatedFrom > 0 {
		query = query.Where("created_at >= ?", filters.CreatedFrom)
	}
	if filters.CreatedTo > 0 {
		query = query.Where("created_at <= ?", filters.CreatedTo)
	}
	return query
}

func GetAllCodePublications(startIdx int, num int, filters CodePublicationQuery) ([]*CodePublication, int64, error) {
	query := applyCodePublicationFilters(modelDB().Model(&CodePublication{}), filters)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	publications := make([]*CodePublication, 0)
	if err := query.Order("id desc").Limit(num).Offset(startIdx).Find(&publications).Error; err != nil {
		return nil, 0, err
	}
	return publications, total, nil
}

func GetCodePublicationById(id int) (*CodePublication, error) {
	if id <= 0 {
		return nil, errors.New("invalid publication id")
	}
	publication := &CodePublication{}
	if err := modelDB().First(publication, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return publication, nil
}

func GetAllCodeDeliveries(startIdx int, num int, filters CodeDeliveryQuery) ([]*CodeDelivery, int64, error) {
	query := applyCodeDeliveryFilters(modelDB().Model(&CodeDelivery{}), filters)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	deliveries := make([]*CodeDelivery, 0)
	if err := query.Order("attempt_no desc, id desc").Limit(num).Offset(startIdx).Find(&deliveries).Error; err != nil {
		return nil, 0, err
	}
	return deliveries, total, nil
}

func GetCodeDeliveryById(id int) (*CodeDelivery, error) {
	if id <= 0 {
		return nil, errors.New("invalid delivery id")
	}
	delivery := &CodeDelivery{}
	if err := modelDB().First(delivery, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return delivery, nil
}

func GetCodeDeliveriesByPublicationId(publicationId int, limit int) ([]*CodeDelivery, error) {
	if publicationId <= 0 {
		return []*CodeDelivery{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	deliveries := make([]*CodeDelivery, 0)
	err := modelDB().Where("publication_id = ?", publicationId).
		Order("attempt_no desc, id desc").
		Limit(limit).
		Find(&deliveries).Error
	return deliveries, err
}

func GetCodeDeliveryOperationLogsByRelation(publicationId int, deliveryId int, limit int) ([]*CodeDeliveryOperationLogView, error) {
	if publicationId <= 0 && deliveryId <= 0 {
		return []*CodeDeliveryOperationLogView{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	logs := make([]*CodeDeliveryOperationLogView, 0)
	query := modelDB().Table("code_delivery_operation_logs AS cdol").
		Joins("LEFT JOIN users u ON u.id = cdol.operator_id")
	if publicationId > 0 {
		query = query.Where("cdol.publication_id = ?", publicationId)
	}
	if deliveryId > 0 {
		query = query.Where("cdol.delivery_id = ?", deliveryId)
	}
	err := query.Select("cdol.id, cdol.publication_id, cdol.delivery_id, cdol.operation_type, cdol.from_status, cdol.to_status, cdol.operator_id, u.username AS operator_name, cdol.delivery_channel, cdol.revoke_reason, cdol.notes, cdol.meta_json, cdol.created_at").
		Order("cdol.id desc").
		Limit(limit).
		Scan(&logs).Error
	return logs, err
}

func ValidateCodePublicationCreateInput(input *CodePublicationCreateInput) error {
	if input == nil {
		return errors.New("publication payload is required")
	}
	input.CodeType = strings.TrimSpace(input.CodeType)
	input.CodeValue = strings.TrimSpace(input.CodeValue)
	input.TargetContact = strings.TrimSpace(input.TargetContact)
	input.SourcePlatform = strings.TrimSpace(input.SourcePlatform)
	input.ExternalOrderNo = strings.TrimSpace(input.ExternalOrderNo)
	input.ClaimedProduct = strings.TrimSpace(input.ClaimedProduct)
	input.GrantProductKey = strings.TrimSpace(input.GrantProductKey)
	input.PublicationChannel = strings.TrimSpace(input.PublicationChannel)
	input.Notes = strings.TrimSpace(input.Notes)
	if input.CodeType == "" {
		return errors.New("publication type is required")
	}
	switch input.CodeType {
	case OrderClaimGrantTypeSubscription, OrderClaimGrantTypeSubscriptionCode,
		OrderClaimGrantTypeRegistrationCode, OrderClaimGrantTypeRedemption:
	default:
		return errors.New("invalid publication type")
	}
	if input.TargetUserId <= 0 {
		return errors.New("target user is required")
	}
	if input.PublishedBy <= 0 {
		return errors.New("publisher is required")
	}
	if input.PublicationChannel == "" {
		input.PublicationChannel = CodePublicationChannelOrderClaim
	}
	if len([]rune(input.CodeValue)) > 128 {
		return errors.New("code value cannot exceed 128 characters")
	}
	if len([]rune(input.TargetContact)) > 128 {
		return errors.New("target contact cannot exceed 128 characters")
	}
	if len([]rune(input.SourcePlatform)) > 64 {
		return errors.New("source platform cannot exceed 64 characters")
	}
	if len([]rune(input.ExternalOrderNo)) > 128 {
		return errors.New("external order number cannot exceed 128 characters")
	}
	if len([]rune(input.ClaimedProduct)) > 128 {
		return errors.New("claimed product cannot exceed 128 characters")
	}
	if len([]rune(input.GrantProductKey)) > 64 {
		return errors.New("product key cannot exceed 64 characters")
	}
	if len([]rune(input.PublicationChannel)) > 64 {
		return errors.New("publication channel cannot exceed 64 characters")
	}
	if len([]rune(input.Notes)) > 1000 {
		return errors.New("notes cannot exceed 1000 characters")
	}
	return nil
}

func ValidateCodeDeliveryUpdateInput(input *CodeDeliveryUpdateInput) error {
	if input == nil {
		return errors.New("delivery update payload is required")
	}
	input.DeliveryStatus = strings.TrimSpace(input.DeliveryStatus)
	input.DeliveryChannel = strings.TrimSpace(input.DeliveryChannel)
	input.RevokeReason = strings.TrimSpace(input.RevokeReason)
	input.Notes = strings.TrimSpace(input.Notes)
	if !isValidCodePublicationStatus(input.DeliveryStatus) || input.DeliveryStatus == CodePublicationStatusPublished {
		return errors.New("invalid delivery status")
	}
	if len([]rune(input.DeliveryChannel)) > 64 {
		return errors.New("delivery channel cannot exceed 64 characters")
	}
	if len([]rune(input.RevokeReason)) > 1000 {
		return errors.New("revoke reason cannot exceed 1000 characters")
	}
	if len([]rune(input.Notes)) > 1000 {
		return errors.New("notes cannot exceed 1000 characters")
	}
	if input.DeliveryStatus == CodePublicationStatusRevoked && input.RevokeReason == "" {
		return errors.New("revoke reason is required for revoked status")
	}
	return nil
}

func ValidateCodePublicationActionInput(input *CodePublicationActionInput) error {
	if input == nil {
		return errors.New("action payload is required")
	}
	input.DeliveryChannel = strings.TrimSpace(input.DeliveryChannel)
	input.RevokeReason = strings.TrimSpace(input.RevokeReason)
	input.Notes = strings.TrimSpace(input.Notes)
	if len([]rune(input.DeliveryChannel)) > 64 {
		return errors.New("delivery channel cannot exceed 64 characters")
	}
	if len([]rune(input.RevokeReason)) > 1000 {
		return errors.New("revoke reason cannot exceed 1000 characters")
	}
	if len([]rune(input.Notes)) > 1000 {
		return errors.New("notes cannot exceed 1000 characters")
	}
	return nil
}
