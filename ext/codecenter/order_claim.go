package codecenter

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type OrderClaim struct {
	Id                        int            `json:"id"`
	UserId                    int            `json:"user_id" gorm:"index"`
	SourcePlatform            string         `json:"source_platform" gorm:"type:varchar(64);index"`
	ExternalOrderNo           string         `json:"external_order_no" gorm:"type:varchar(128);index"`
	BuyerContact              string         `json:"buyer_contact" gorm:"type:varchar(128);index"`
	ClaimedProduct            string         `json:"claimed_product" gorm:"type:varchar(128);index"`
	ClaimNote                 string         `json:"claim_note" gorm:"type:text"`
	ClaimStatus               string         `json:"claim_status" gorm:"type:varchar(32);index"`
	ProofImagesJSON           string         `json:"-" gorm:"column:proof_images;type:text"`
	ProofImages               []string       `json:"proof_images" gorm:"-:all"`
	ReviewerId                int            `json:"reviewer_id" gorm:"index"`
	ReviewNote                string         `json:"review_note" gorm:"type:text"`
	ReviewedAt                int64          `json:"reviewed_at" gorm:"bigint"`
	GrantType                 string         `json:"grant_type" gorm:"type:varchar(32);index"`
	GrantedCode               string         `json:"granted_code" gorm:"type:varchar(128)"`
	GrantedPlanId             int            `json:"granted_plan_id" gorm:"index"`
	GrantedProductKey         string         `json:"granted_product_key" gorm:"type:varchar(64);index"`
	GrantedQuota              int            `json:"granted_quota"`
	GrantedRedemptionId       int            `json:"granted_redemption_id" gorm:"index"`
	GrantedRegistrationCodeId int            `json:"granted_registration_code_id" gorm:"index"`
	GrantedSubscriptionCodeId int            `json:"granted_subscription_code_id" gorm:"index"`
	GrantedSubscriptionId     int            `json:"granted_subscription_id" gorm:"index"`
	CreatedAt                 int64          `json:"created_at" gorm:"bigint;index"`
	UpdatedAt                 int64          `json:"updated_at" gorm:"bigint"`
	DeletedAt                 gorm.DeletedAt `json:"-" gorm:"index"`
}

func (OrderClaim) TableName() string {
	return "order_claims"
}

type OrderClaimQuery struct {
	Keyword        string
	ClaimStatus    string
	SourcePlatform string
	ClaimedProduct string
	UserId         int
	ReviewerId     int
	CreatedFrom    int64
	CreatedTo      int64
}

type OrderClaimReviewInput struct {
	Action     string
	ReviewNote string
	GrantType  string
	PlanId     int
	ProductKey string
	Quota      int
	ExpiresAt  int64
	MaxUses    int
	GrantName  string
	GrantNote  string
}

type OrderClaimGrantedSubscription struct {
	SubscriptionId int    `json:"subscription_id"`
	PlanId         int    `json:"plan_id"`
	PlanTitle      string `json:"plan_title"`
	StartTime      int64  `json:"start_time"`
	EndTime        int64  `json:"end_time"`
	Status         string `json:"status"`
	Source         string `json:"source"`
}

type OrderClaimReviewResult struct {
	Claim             *OrderClaim                    `json:"claim"`
	Message           string                         `json:"message"`
	GeneratedCode     string                         `json:"generated_code,omitempty"`
	GeneratedCodeType string                         `json:"generated_code_type,omitempty"`
	Subscription      *OrderClaimGrantedSubscription `json:"subscription,omitempty"`
}

func normalizeOrderClaimImages(images []string) []string {
	if len(images) == 0 {
		return []string{}
	}
	normalized := make([]string, 0, len(images))
	for _, item := range images {
		value := strings.TrimSpace(item)
		if value != "" {
			normalized = append(normalized, value)
		}
	}
	return normalized
}

func (claim *OrderClaim) normalizeFields() {
	if claim == nil {
		return
	}
	claim.SourcePlatform = strings.TrimSpace(claim.SourcePlatform)
	claim.ExternalOrderNo = strings.TrimSpace(claim.ExternalOrderNo)
	claim.BuyerContact = strings.TrimSpace(claim.BuyerContact)
	claim.ClaimedProduct = strings.TrimSpace(claim.ClaimedProduct)
	claim.ClaimNote = strings.TrimSpace(claim.ClaimNote)
	claim.ReviewNote = strings.TrimSpace(claim.ReviewNote)
	claim.GrantType = strings.TrimSpace(claim.GrantType)
	claim.GrantedCode = strings.TrimSpace(claim.GrantedCode)
	claim.GrantedProductKey = strings.TrimSpace(claim.GrantedProductKey)
	claim.ProofImages = normalizeOrderClaimImages(claim.ProofImages)
}

func (claim *OrderClaim) syncProofImagesJSON() error {
	if claim == nil {
		return nil
	}
	claim.ProofImages = normalizeOrderClaimImages(claim.ProofImages)
	if len(claim.ProofImages) == 0 {
		claim.ProofImagesJSON = "[]"
		return nil
	}
	data, err := common.Marshal(claim.ProofImages)
	if err != nil {
		return err
	}
	claim.ProofImagesJSON = string(data)
	return nil
}

func (claim *OrderClaim) loadProofImages() error {
	if claim == nil {
		return nil
	}
	if strings.TrimSpace(claim.ProofImagesJSON) == "" {
		claim.ProofImages = []string{}
		return nil
	}
	images := make([]string, 0)
	if err := common.UnmarshalJsonStr(claim.ProofImagesJSON, &images); err != nil {
		return err
	}
	claim.ProofImages = normalizeOrderClaimImages(images)
	return nil
}

func (claim *OrderClaim) BeforeCreate(tx *gorm.DB) error {
	claim.normalizeFields()
	if err := claim.syncProofImagesJSON(); err != nil {
		return err
	}
	if claim.ClaimStatus == "" {
		claim.ClaimStatus = OrderClaimStatusPendingReview
	}
	now := common.GetTimestamp()
	if claim.CreatedAt == 0 {
		claim.CreatedAt = now
	}
	claim.UpdatedAt = now
	return nil
}

func (claim *OrderClaim) BeforeUpdate(tx *gorm.DB) error {
	claim.normalizeFields()
	if err := claim.syncProofImagesJSON(); err != nil {
		return err
	}
	claim.UpdatedAt = common.GetTimestamp()
	return nil
}

func (claim *OrderClaim) AfterFind(tx *gorm.DB) error {
	return claim.loadProofImages()
}

func ValidateOrderClaimCreatePayload(claim *OrderClaim) error {
	if claim == nil {
		return errors.New("order claim payload is required")
	}
	claim.normalizeFields()
	if claim.SourcePlatform == "" {
		return errors.New("source platform is required")
	}
	if claim.ExternalOrderNo == "" {
		return errors.New("external order number is required")
	}
	if claim.BuyerContact == "" {
		return errors.New("buyer contact is required")
	}
	if claim.ClaimedProduct == "" {
		return errors.New("claimed product is required")
	}
	if len([]rune(claim.SourcePlatform)) > 64 {
		return errors.New("source platform cannot exceed 64 characters")
	}
	if len([]rune(claim.ExternalOrderNo)) > 128 {
		return errors.New("external order number cannot exceed 128 characters")
	}
	if len([]rune(claim.BuyerContact)) > 128 {
		return errors.New("buyer contact cannot exceed 128 characters")
	}
	if len([]rune(claim.ClaimedProduct)) > 128 {
		return errors.New("claimed product cannot exceed 128 characters")
	}
	if len([]rune(claim.ClaimNote)) > 1000 {
		return errors.New("claim note cannot exceed 1000 characters")
	}
	if len(claim.ProofImages) > 10 {
		return errors.New("proof images cannot exceed 10")
	}
	for _, item := range claim.ProofImages {
		if len([]rune(item)) > 500 {
			return errors.New("proof image URL cannot exceed 500 characters")
		}
	}
	return nil
}

func ValidateOrderClaimReviewInput(input *OrderClaimReviewInput) error {
	if input == nil {
		return errors.New("review payload is required")
	}
	input.Action = strings.TrimSpace(input.Action)
	input.ReviewNote = strings.TrimSpace(input.ReviewNote)
	input.GrantType = strings.TrimSpace(input.GrantType)
	input.ProductKey = strings.TrimSpace(input.ProductKey)
	input.GrantName = strings.TrimSpace(input.GrantName)
	input.GrantNote = strings.TrimSpace(input.GrantNote)
	if input.Action != OrderClaimActionApprove && input.Action != OrderClaimActionReject {
		return errors.New("invalid review action")
	}
	if len([]rune(input.ReviewNote)) > 1000 {
		return errors.New("review note cannot exceed 1000 characters")
	}
	if input.Action == OrderClaimActionReject {
		return nil
	}
	switch input.GrantType {
	case OrderClaimGrantTypeSubscription:
		if input.PlanId <= 0 {
			return errors.New("subscription plan is required")
		}
	case OrderClaimGrantTypeSubscriptionCode:
		if input.PlanId <= 0 {
			return errors.New("subscription plan is required")
		}
		if input.MaxUses < 0 {
			return errors.New("max uses cannot be less than 0")
		}
	case OrderClaimGrantTypeRegistrationCode:
		if input.MaxUses < 0 {
			return errors.New("max uses cannot be less than 0")
		}
	case OrderClaimGrantTypeRedemption:
		if input.Quota <= 0 {
			return errors.New("redemption quota must be greater than 0")
		}
		if err := common.ValidateWalletQuota(input.Quota); err != nil {
			return err
		}
	default:
		return errors.New("invalid grant type")
	}
	if input.ExpiresAt != 0 && input.ExpiresAt < common.GetTimestamp() {
		return errors.New("expiration time cannot be earlier than current time")
	}
	if len([]rune(input.GrantName)) > 128 {
		return errors.New("grant name cannot exceed 128 characters")
	}
	if len([]rune(input.GrantNote)) > 1000 {
		return errors.New("grant note cannot exceed 1000 characters")
	}
	return nil
}

func buildOrderClaimName(claim *OrderClaim, fallback string) string {
	parts := make([]string, 0, 3)
	if fallback != "" {
		parts = append(parts, fallback)
	}
	if claim != nil && claim.ClaimedProduct != "" {
		parts = append(parts, claim.ClaimedProduct)
	}
	if claim != nil && claim.ExternalOrderNo != "" {
		parts = append(parts, claim.ExternalOrderNo)
	}
	if len(parts) == 0 {
		return "order claim grant"
	}
	return strings.Join(parts, "-")
}

func applyOrderClaimFilters(query *gorm.DB, filters OrderClaimQuery) *gorm.DB {
	if keyword := strings.TrimSpace(filters.Keyword); keyword != "" {
		pattern := likeContains(keyword)
		if id, convErr := strconv.Atoi(keyword); convErr == nil {
			query = query.Where(
				"id = ? OR external_order_no LIKE ? ESCAPE '!' OR buyer_contact LIKE ? ESCAPE '!' OR claimed_product LIKE ? ESCAPE '!'",
				id, pattern, pattern, pattern,
			)
		} else {
			query = query.Where(
				"external_order_no LIKE ? ESCAPE '!' OR buyer_contact LIKE ? ESCAPE '!' OR claimed_product LIKE ? ESCAPE '!'",
				pattern, pattern, pattern,
			)
		}
	}
	if value := strings.TrimSpace(filters.ClaimStatus); value != "" {
		query = query.Where("claim_status = ?", value)
	}
	if value := strings.TrimSpace(filters.SourcePlatform); value != "" {
		query = query.Where("source_platform LIKE ? ESCAPE '!'", likeContains(value))
	}
	if value := strings.TrimSpace(filters.ClaimedProduct); value != "" {
		query = query.Where("claimed_product LIKE ? ESCAPE '!'", likeContains(value))
	}
	if filters.UserId > 0 {
		query = query.Where("user_id = ?", filters.UserId)
	}
	if filters.ReviewerId > 0 {
		query = query.Where("reviewer_id = ?", filters.ReviewerId)
	}
	if filters.CreatedFrom > 0 {
		query = query.Where("created_at >= ?", filters.CreatedFrom)
	}
	if filters.CreatedTo > 0 {
		query = query.Where("created_at <= ?", filters.CreatedTo)
	}
	return query
}

func GetAllOrderClaims(startIdx int, num int, filters OrderClaimQuery) (claims []*OrderClaim, total int64, err error) {
	query := applyOrderClaimFilters(modelDB().Model(&OrderClaim{}), filters)
	if err = query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&claims).Error; err != nil {
		return nil, 0, err
	}
	return claims, total, nil
}

func GetOrderClaimById(id int) (*OrderClaim, error) {
	if id <= 0 {
		return nil, errors.New("invalid order claim id")
	}
	claim := &OrderClaim{}
	if err := modelDB().First(claim, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return claim, nil
}

func GetOrderClaimByIdForUser(id int, userId int) (*OrderClaim, error) {
	if id <= 0 || userId <= 0 {
		return nil, errors.New("invalid order claim parameters")
	}
	claim := &OrderClaim{}
	if err := modelDB().Where("id = ? AND user_id = ?", id, userId).First(claim).Error; err != nil {
		return nil, err
	}
	return claim, nil
}

func CreateOrderClaim(userId int, claim *OrderClaim) (*OrderClaim, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	if err := ValidateOrderClaimCreatePayload(claim); err != nil {
		return nil, err
	}
	claim.UserId = userId
	claim.ClaimStatus = OrderClaimStatusPendingReview
	var existing OrderClaim
	err := modelDB().Where(
		"user_id = ? AND source_platform = ? AND external_order_no = ? AND claim_status IN ?",
		userId, claim.SourcePlatform, claim.ExternalOrderNo,
		[]string{OrderClaimStatusPendingReview, OrderClaimStatusApproved},
	).First(&existing).Error
	if err == nil && existing.Id > 0 {
		return nil, errors.New("an order claim for this order is already pending or approved")
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err := modelDB().Create(claim).Error; err != nil {
		return nil, err
	}
	model.RecordLog(userId, model.LogTypeSystem, common.NewMessage(
		"Order claim submitted, platform: {{platform}}, order: {{order}}",
		map[string]any{"platform": claim.SourcePlatform, "order": claim.ExternalOrderNo},
	))
	return claim, nil
}

func getSubscriptionPlanByIdTx(tx *gorm.DB, id int) (*model.SubscriptionPlan, error) {
	if id <= 0 {
		return nil, errors.New("invalid plan id")
	}
	var plan model.SubscriptionPlan
	if err := tx.Where("id = ?", id).First(&plan).Error; err != nil {
		return nil, err
	}
	plan.NormalizeDefaults()
	return &plan, nil
}

type orderClaimGrantOutcome struct {
	result      *OrderClaimReviewResult
	publication *CodePublicationCreateInput
	userLog     *common.Message
	reviewerLog *common.Message
}

func grantClaimSubscriptionTx(tx *gorm.DB, claim *OrderClaim, reviewerId int, input *OrderClaimReviewInput, baseNote string) (*orderClaimGrantOutcome, error) {
	plan, err := getSubscriptionPlanByIdTx(tx, input.PlanId)
	if err != nil {
		return nil, err
	}
	subscription, err := model.CreateUserSubscriptionFromPlanTx(tx, claim.UserId, plan, "order_claim")
	if err != nil {
		return nil, err
	}
	claim.GrantedPlanId = plan.Id
	claim.GrantedSubscriptionId = subscription.Id
	result := &OrderClaimReviewResult{
		Claim:   claim,
		Message: "Order claim approved, subscription activated",
		Subscription: &OrderClaimGrantedSubscription{
			SubscriptionId: subscription.Id,
			PlanId:         plan.Id,
			PlanTitle:      plan.Title,
			StartTime:      subscription.StartTime,
			EndTime:        subscription.EndTime,
			Status:         subscription.Status,
			Source:         subscription.Source,
		},
	}
	publication := &CodePublicationCreateInput{
		OrderClaimId:          claim.Id,
		CodeType:              OrderClaimGrantTypeSubscription,
		CodeId:                subscription.Id,
		TargetUserId:          claim.UserId,
		TargetContact:         claim.BuyerContact,
		SourcePlatform:        claim.SourcePlatform,
		ExternalOrderNo:       claim.ExternalOrderNo,
		ClaimedProduct:        claim.ClaimedProduct,
		GrantPlanId:           plan.Id,
		GrantedSubscriptionId: subscription.Id,
		PublicationChannel:    CodePublicationChannelOrderClaim,
		PublishedBy:           reviewerId,
		PublishedAt:           claim.ReviewedAt,
		Notes:                 baseNote,
	}
	userLog := common.NewMessage("Order claim approved, subscription plan activated: {{plan}}", map[string]any{"plan": plan.Title})
	reviewerLog := common.NewMessage(
		"Reviewed order claim and activated subscription, claim ID: {{claim_id}}, user ID: {{user_id}}, plan ID: {{plan_id}}",
		map[string]any{"claim_id": claim.Id, "user_id": claim.UserId, "plan_id": plan.Id},
	)
	return &orderClaimGrantOutcome{result: result, publication: publication, userLog: userLog, reviewerLog: reviewerLog}, nil
}

func grantClaimSubscriptionCodeTx(tx *gorm.DB, claim *OrderClaim, reviewerId int, input *OrderClaimReviewInput, baseNote string) (*orderClaimGrantOutcome, error) {
	plan, err := getSubscriptionPlanByIdTx(tx, input.PlanId)
	if err != nil {
		return nil, err
	}
	maxUses := input.MaxUses
	if maxUses == 0 {
		maxUses = 1
	}
	code := &SubscriptionCode{
		Name:            buildOrderClaimName(claim, input.GrantName),
		PlanId:          plan.Id,
		Status:          SubscriptionCodeStatusEnabled,
		ExpiresAt:       input.ExpiresAt,
		MaxUses:         maxUses,
		CreatedBy:       reviewerId,
		BatchNo:         fmt.Sprintf("order-claim-%d", claim.Id),
		CampaignName:    claim.ClaimedProduct,
		Channel:         "order_claim",
		SourcePlatform:  claim.SourcePlatform,
		ExternalOrderNo: claim.ExternalOrderNo,
		Notes:           baseNote,
	}
	if err := tx.Create(code).Error; err != nil {
		return nil, err
	}
	claim.GrantedPlanId = plan.Id
	claim.GrantedCode = code.Code
	claim.GrantedSubscriptionCodeId = code.Id
	result := &OrderClaimReviewResult{
		Claim:             claim,
		Message:           "Order claim approved, subscription code issued",
		GeneratedCode:     code.Code,
		GeneratedCodeType: OrderClaimGrantTypeSubscriptionCode,
	}
	publication := &CodePublicationCreateInput{
		OrderClaimId:       claim.Id,
		CodeType:           OrderClaimGrantTypeSubscriptionCode,
		CodeId:             code.Id,
		CodeValue:          code.Code,
		TargetUserId:       claim.UserId,
		TargetContact:      claim.BuyerContact,
		SourcePlatform:     claim.SourcePlatform,
		ExternalOrderNo:    claim.ExternalOrderNo,
		ClaimedProduct:     claim.ClaimedProduct,
		GrantPlanId:        plan.Id,
		PublicationChannel: CodePublicationChannelOrderClaim,
		PublishedBy:        reviewerId,
		PublishedAt:        claim.ReviewedAt,
		Notes:              baseNote,
	}
	userLog := common.NewMessage("Order claim approved, subscription code issued, plan: {{plan}}", map[string]any{"plan": plan.Title})
	reviewerLog := common.NewMessage(
		"Reviewed order claim and issued subscription code, claim ID: {{claim_id}}, user ID: {{user_id}}, subscription code ID: {{code_id}}",
		map[string]any{"claim_id": claim.Id, "user_id": claim.UserId, "code_id": code.Id},
	)
	return &orderClaimGrantOutcome{result: result, publication: publication, userLog: userLog, reviewerLog: reviewerLog}, nil
}

func grantClaimRegistrationCodeTx(tx *gorm.DB, claim *OrderClaim, reviewerId int, input *OrderClaimReviewInput, baseNote string) (*orderClaimGrantOutcome, error) {
	maxUses := input.MaxUses
	if maxUses == 0 {
		maxUses = 1
	}
	code := &RegistrationCode{
		Name:            buildOrderClaimName(claim, input.GrantName),
		Status:          RegistrationCodeStatusEnabled,
		ProductKey:      input.ProductKey,
		ExpiresAt:       input.ExpiresAt,
		MaxUses:         maxUses,
		CreatedBy:       reviewerId,
		BatchNo:         fmt.Sprintf("order-claim-%d", claim.Id),
		CampaignName:    claim.ClaimedProduct,
		Channel:         "order_claim",
		SourcePlatform:  claim.SourcePlatform,
		ExternalOrderNo: claim.ExternalOrderNo,
		Notes:           baseNote,
	}
	if err := tx.Create(code).Error; err != nil {
		return nil, err
	}
	claim.GrantedCode = code.Code
	claim.GrantedProductKey = code.ProductKey
	claim.GrantedRegistrationCodeId = code.Id
	result := &OrderClaimReviewResult{
		Claim:             claim,
		Message:           "Order claim approved, registration code issued",
		GeneratedCode:     code.Code,
		GeneratedCodeType: OrderClaimGrantTypeRegistrationCode,
	}
	publication := &CodePublicationCreateInput{
		OrderClaimId:       claim.Id,
		CodeType:           OrderClaimGrantTypeRegistrationCode,
		CodeId:             code.Id,
		CodeValue:          code.Code,
		TargetUserId:       claim.UserId,
		TargetContact:      claim.BuyerContact,
		SourcePlatform:     claim.SourcePlatform,
		ExternalOrderNo:    claim.ExternalOrderNo,
		ClaimedProduct:     claim.ClaimedProduct,
		GrantProductKey:    code.ProductKey,
		PublicationChannel: CodePublicationChannelOrderClaim,
		PublishedBy:        reviewerId,
		PublishedAt:        claim.ReviewedAt,
		Notes:              baseNote,
	}
	userLog := common.NewMessage("Order claim approved, registration code issued", nil)
	reviewerLog := common.NewMessage(
		"Reviewed order claim and issued registration code, claim ID: {{claim_id}}, user ID: {{user_id}}, registration code ID: {{code_id}}",
		map[string]any{"claim_id": claim.Id, "user_id": claim.UserId, "code_id": code.Id},
	)
	return &orderClaimGrantOutcome{result: result, publication: publication, userLog: userLog, reviewerLog: reviewerLog}, nil
}

func grantClaimRedemptionTx(tx *gorm.DB, claim *OrderClaim, reviewerId int, input *OrderClaimReviewInput, baseNote string) (*orderClaimGrantOutcome, error) {
	if err := common.ValidateWalletQuota(input.Quota); err != nil {
		return nil, err
	}
	code := &model.Redemption{
		UserId:      reviewerId,
		Key:         strings.ToUpper(common.GetUUID()),
		Status:      common.RedemptionCodeStatusEnabled,
		Name:        buildOrderClaimName(claim, input.GrantName),
		Quota:       input.Quota,
		CreatedTime: common.GetTimestamp(),
		ExpiredTime: input.ExpiresAt,
	}
	if err := tx.Create(code).Error; err != nil {
		return nil, err
	}
	claim.GrantedCode = code.Key
	claim.GrantedQuota = code.Quota
	claim.GrantedRedemptionId = code.Id
	result := &OrderClaimReviewResult{
		Claim:             claim,
		Message:           "Order claim approved, redemption code issued",
		GeneratedCode:     code.Key,
		GeneratedCodeType: OrderClaimGrantTypeRedemption,
	}
	publication := &CodePublicationCreateInput{
		OrderClaimId:       claim.Id,
		CodeType:           OrderClaimGrantTypeRedemption,
		CodeId:             code.Id,
		CodeValue:          code.Key,
		TargetUserId:       claim.UserId,
		TargetContact:      claim.BuyerContact,
		SourcePlatform:     claim.SourcePlatform,
		ExternalOrderNo:    claim.ExternalOrderNo,
		ClaimedProduct:     claim.ClaimedProduct,
		GrantQuota:         code.Quota,
		PublicationChannel: CodePublicationChannelOrderClaim,
		PublishedBy:        reviewerId,
		PublishedAt:        claim.ReviewedAt,
		Notes:              baseNote,
	}
	userLog := common.NewMessage("Order claim approved, redemption code issued, quota: {{quota}}", map[string]any{"quota": code.Quota})
	reviewerLog := common.NewMessage(
		"Reviewed order claim and issued redemption code, claim ID: {{claim_id}}, user ID: {{user_id}}, redemption ID: {{code_id}}",
		map[string]any{"claim_id": claim.Id, "user_id": claim.UserId, "code_id": code.Id},
	)
	return &orderClaimGrantOutcome{result: result, publication: publication, userLog: userLog, reviewerLog: reviewerLog}, nil
}

func approveOrderClaimTx(tx *gorm.DB, claim *OrderClaim, reviewerId int, input *OrderClaimReviewInput, baseNote string) (*orderClaimGrantOutcome, error) {
	claim.ClaimStatus = OrderClaimStatusApproved
	claim.GrantType = input.GrantType
	claim.GrantedPlanId = 0
	claim.GrantedProductKey = ""
	claim.GrantedQuota = 0
	claim.GrantedCode = ""
	claim.GrantedRedemptionId = 0
	claim.GrantedRegistrationCodeId = 0
	claim.GrantedSubscriptionCodeId = 0
	claim.GrantedSubscriptionId = 0
	switch input.GrantType {
	case OrderClaimGrantTypeSubscription:
		return grantClaimSubscriptionTx(tx, claim, reviewerId, input, baseNote)
	case OrderClaimGrantTypeSubscriptionCode:
		return grantClaimSubscriptionCodeTx(tx, claim, reviewerId, input, baseNote)
	case OrderClaimGrantTypeRegistrationCode:
		return grantClaimRegistrationCodeTx(tx, claim, reviewerId, input, baseNote)
	case OrderClaimGrantTypeRedemption:
		return grantClaimRedemptionTx(tx, claim, reviewerId, input, baseNote)
	default:
		return nil, errors.New("invalid grant type")
	}
}

func AdminReviewOrderClaim(claimId int, reviewerId int, input *OrderClaimReviewInput) (*OrderClaimReviewResult, error) {
	if claimId <= 0 {
		return nil, errors.New("invalid order claim id")
	}
	if reviewerId <= 0 {
		return nil, errors.New("invalid reviewer")
	}
	if err := ValidateOrderClaimReviewInput(input); err != nil {
		return nil, err
	}
	var (
		outcome      *orderClaimGrantOutcome
		targetUserId int
	)
	err := modelDB().Transaction(func(tx *gorm.DB) error {
		claim := &OrderClaim{}
		if err := lockForUpdate(tx).Where("id = ?", claimId).First(claim).Error; err != nil {
			return err
		}
		if claim.ClaimStatus != OrderClaimStatusPendingReview {
			return errors.New("this order claim has already been processed, please refresh and retry")
		}
		targetUserId = claim.UserId
		claim.ReviewerId = reviewerId
		claim.ReviewNote = input.ReviewNote
		claim.ReviewedAt = common.GetTimestamp()
		if input.Action == OrderClaimActionReject {
			claim.ClaimStatus = OrderClaimStatusRejected
			if err := tx.Model(claim).Select("claim_status", "reviewer_id", "review_note", "reviewed_at", "updated_at").Updates(claim).Error; err != nil {
				return err
			}
			outcome = &orderClaimGrantOutcome{
				result:  &OrderClaimReviewResult{Claim: claim, Message: "Order claim rejected"},
				userLog: common.NewMessage("Order claim rejected, order: {{order}}", map[string]any{"order": claim.ExternalOrderNo}),
				reviewerLog: common.NewMessage(
					"Reviewed order claim and rejected it, claim ID: {{claim_id}}, user ID: {{user_id}}, order: {{order}}",
					map[string]any{"claim_id": claim.Id, "user_id": claim.UserId, "order": claim.ExternalOrderNo},
				),
			}
			return nil
		}
		baseNote := strings.TrimSpace(input.GrantNote)
		if baseNote == "" {
			baseNote = fmt.Sprintf("order_claim:%d", claim.Id)
		}
		var err error
		outcome, err = approveOrderClaimTx(tx, claim, reviewerId, input, baseNote)
		if err != nil {
			return err
		}
		if outcome.publication != nil {
			if _, _, err := CreateCodePublicationWithInitialDeliveryTx(tx, outcome.publication); err != nil {
				return err
			}
		}
		if err := tx.Model(claim).Select(
			"claim_status", "reviewer_id", "review_note", "reviewed_at", "grant_type",
			"granted_code", "granted_plan_id", "granted_product_key", "granted_quota",
			"granted_redemption_id", "granted_registration_code_id", "granted_subscription_code_id",
			"granted_subscription_id", "updated_at",
		).Updates(claim).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if outcome != nil && outcome.result != nil && outcome.result.Subscription != nil {
		invalidateUserCache(targetUserId)
	}
	if targetUserId > 0 && outcome != nil && outcome.userLog != nil {
		model.RecordLog(targetUserId, model.LogTypeSystem, outcome.userLog)
	}
	if outcome != nil && outcome.reviewerLog != nil {
		model.RecordLog(reviewerId, model.LogTypeManage, outcome.reviewerLog)
	}
	return outcome.result, nil
}
