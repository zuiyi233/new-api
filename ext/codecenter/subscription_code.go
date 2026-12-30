package codecenter

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type SubscriptionCode struct {
	Id                      int            `json:"id"`
	Code                    string         `json:"code" gorm:"type:varchar(64);uniqueIndex"`
	Name                    string         `json:"name" gorm:"index"`
	PlanId                  int            `json:"plan_id" gorm:"index"`
	ProductKey              string         `json:"product_key" gorm:"type:varchar(64);default:'';index"`
	ProductPlanKey          string         `json:"product_plan_key" gorm:"type:varchar(64);default:'';index"`
	ProductEntitlementsJSON string         `json:"product_entitlements_json" gorm:"type:text"`
	Status                  int            `json:"status" gorm:"default:1"`
	ExpiresAt               int64          `json:"expires_at" gorm:"bigint"`
	MaxUses                 int            `json:"max_uses" gorm:"default:1"`
	UsedCount               int            `json:"used_count" gorm:"default:0"`
	CreatedBy               int            `json:"created_by" gorm:"index"`
	BatchNo                 string         `json:"batch_no" gorm:"type:varchar(128);index"`
	CampaignName            string         `json:"campaign_name" gorm:"type:varchar(128);index"`
	Channel                 string         `json:"channel" gorm:"type:varchar(64);index"`
	SourcePlatform          string         `json:"source_platform" gorm:"type:varchar(64);index"`
	ExternalOrderNo         string         `json:"external_order_no" gorm:"type:varchar(128);index"`
	Notes                   string         `json:"notes" gorm:"type:text"`
	CreatedAt               int64          `json:"created_at" gorm:"bigint"`
	UpdatedAt               int64          `json:"updated_at" gorm:"bigint"`
	DeletedAt               gorm.DeletedAt `json:"-" gorm:"index"`
	Count                   int            `json:"count" gorm:"-:all"`
}

func (SubscriptionCode) TableName() string {
	return "subscription_codes"
}

type SubscriptionCodeUsage struct {
	Id                 int            `json:"id"`
	SubscriptionCodeId int            `json:"subscription_code_id" gorm:"index"`
	UserId             int            `json:"user_id" gorm:"index"`
	UserSubscriptionId int            `json:"user_subscription_id" gorm:"index"`
	PlanId             int            `json:"plan_id" gorm:"index"`
	UsedAt             int64          `json:"used_at" gorm:"bigint"`
	IP                 string         `json:"ip" gorm:"type:varchar(64)"`
	Notes              string         `json:"notes" gorm:"type:text"`
	DeletedAt          gorm.DeletedAt `json:"-" gorm:"index"`
}

func (SubscriptionCodeUsage) TableName() string {
	return "subscription_code_usages"
}

type SubscriptionCodeUsageView struct {
	Id                   int    `json:"id"`
	SubscriptionCodeId   int    `json:"subscription_code_id"`
	Code                 string `json:"code"`
	SubscriptionCodeName string `json:"subscription_code_name"`
	PlanId               int    `json:"plan_id"`
	PlanTitle            string `json:"plan_title"`
	UserId               int    `json:"user_id"`
	Username             string `json:"username"`
	UserSubscriptionId   int    `json:"user_subscription_id"`
	UsedAt               int64  `json:"used_at"`
	IP                   string `json:"ip"`
	Notes                string `json:"notes"`
}

type SubscriptionCodeQuery struct {
	Keyword         string
	Status          int
	PlanId          int
	Availability    string
	BatchNo         string
	CampaignName    string
	Channel         string
	SourcePlatform  string
	ExternalOrderNo string
	CreatedBy       int
	CreatedFrom     int64
	CreatedTo       int64
}

func normalizeSubscriptionCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func (subscriptionCode *SubscriptionCode) trimFields() {
	subscriptionCode.Name = strings.TrimSpace(subscriptionCode.Name)
	subscriptionCode.BatchNo = strings.TrimSpace(subscriptionCode.BatchNo)
	subscriptionCode.CampaignName = strings.TrimSpace(subscriptionCode.CampaignName)
	subscriptionCode.Channel = strings.TrimSpace(subscriptionCode.Channel)
	subscriptionCode.SourcePlatform = strings.TrimSpace(subscriptionCode.SourcePlatform)
	subscriptionCode.ExternalOrderNo = strings.TrimSpace(subscriptionCode.ExternalOrderNo)
	subscriptionCode.Notes = strings.TrimSpace(subscriptionCode.Notes)
	subscriptionCode.ProductKey = strings.TrimSpace(subscriptionCode.ProductKey)
	subscriptionCode.ProductPlanKey = strings.TrimSpace(subscriptionCode.ProductPlanKey)
	subscriptionCode.ProductEntitlementsJSON = strings.TrimSpace(subscriptionCode.ProductEntitlementsJSON)
}

func (subscriptionCode *SubscriptionCode) BeforeCreate(tx *gorm.DB) error {
	subscriptionCode.Code = normalizeSubscriptionCode(subscriptionCode.Code)
	if subscriptionCode.Code == "" {
		subscriptionCode.Code = strings.ToUpper(common.GetUUID())
	}
	subscriptionCode.trimFields()
	if subscriptionCode.Status == 0 {
		subscriptionCode.Status = SubscriptionCodeStatusEnabled
	}
	now := common.GetTimestamp()
	if subscriptionCode.CreatedAt == 0 {
		subscriptionCode.CreatedAt = now
	}
	subscriptionCode.UpdatedAt = now
	return nil
}

func (subscriptionCode *SubscriptionCode) BeforeUpdate(tx *gorm.DB) error {
	if subscriptionCode.Code != "" {
		subscriptionCode.Code = normalizeSubscriptionCode(subscriptionCode.Code)
	}
	subscriptionCode.trimFields()
	subscriptionCode.UpdatedAt = common.GetTimestamp()
	return nil
}

func (subscriptionCode *SubscriptionCode) IsExpired() bool {
	return subscriptionCode.ExpiresAt != 0 && subscriptionCode.ExpiresAt < common.GetTimestamp()
}

func (subscriptionCode *SubscriptionCode) IsExhausted() bool {
	return subscriptionCode.MaxUses > 0 && subscriptionCode.UsedCount >= subscriptionCode.MaxUses
}

func applySubscriptionCodeFilters(query *gorm.DB, filters SubscriptionCodeQuery) (*gorm.DB, error) {
	now := common.GetTimestamp()
	if keyword := strings.TrimSpace(filters.Keyword); keyword != "" {
		if id, convErr := strconv.Atoi(keyword); convErr == nil {
			query = query.Where(
				"id = ? OR name LIKE ? ESCAPE '!' OR code LIKE ? ESCAPE '!'",
				id,
				likeContains(keyword),
				likeContains(strings.ToUpper(keyword)),
			)
		} else {
			query = query.Where(
				"name LIKE ? ESCAPE '!' OR code LIKE ? ESCAPE '!'",
				likeContains(keyword),
				likeContains(strings.ToUpper(keyword)),
			)
		}
	}
	if filters.Status != 0 {
		query = query.Where("status = ?", filters.Status)
	}
	if filters.PlanId > 0 {
		query = query.Where("plan_id = ?", filters.PlanId)
	}
	if filters.CreatedBy > 0 {
		query = query.Where("created_by = ?", filters.CreatedBy)
	}
	if batchNo := strings.TrimSpace(filters.BatchNo); batchNo != "" {
		query = query.Where("batch_no LIKE ? ESCAPE '!'", likeContains(batchNo))
	}
	if campaignName := strings.TrimSpace(filters.CampaignName); campaignName != "" {
		query = query.Where("campaign_name LIKE ? ESCAPE '!'", likeContains(campaignName))
	}
	if channel := strings.TrimSpace(filters.Channel); channel != "" {
		query = query.Where("channel LIKE ? ESCAPE '!'", likeContains(channel))
	}
	if sourcePlatform := strings.TrimSpace(filters.SourcePlatform); sourcePlatform != "" {
		query = query.Where("source_platform LIKE ? ESCAPE '!'", likeContains(sourcePlatform))
	}
	if externalOrderNo := strings.TrimSpace(filters.ExternalOrderNo); externalOrderNo != "" {
		query = query.Where("external_order_no LIKE ? ESCAPE '!'", likeContains(externalOrderNo))
	}
	if filters.CreatedFrom > 0 {
		query = query.Where("created_at >= ?", filters.CreatedFrom)
	}
	if filters.CreatedTo > 0 {
		query = query.Where("created_at <= ?", filters.CreatedTo)
	}
	switch strings.ToLower(strings.TrimSpace(filters.Availability)) {
	case "":
		return query, nil
	case "available":
		query = query.Where("status = ?", SubscriptionCodeStatusEnabled).
			Where("(expires_at = 0 OR expires_at >= ?)", now).
			Where("(max_uses = 0 OR used_count < max_uses)")
	case "exhausted":
		query = query.Where("max_uses > 0 AND used_count >= max_uses")
	case "expired":
		query = query.Where("expires_at != 0 AND expires_at < ?", now)
	case "disabled":
		query = query.Where("status = ?", SubscriptionCodeStatusDisabled)
	default:
		return nil, errors.New("invalid subscription code availability filter")
	}
	return query, nil
}

func GetAllSubscriptionCodes(startIdx int, num int, filters SubscriptionCodeQuery) (subscriptionCodes []*SubscriptionCode, total int64, err error) {
	query, err := applySubscriptionCodeFilters(modelDB().Model(&SubscriptionCode{}), filters)
	if err != nil {
		return nil, 0, err
	}
	if err = query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&subscriptionCodes).Error; err != nil {
		return nil, 0, err
	}
	return subscriptionCodes, total, nil
}

func SearchSubscriptionCodes(keyword string, startIdx int, num int, filters SubscriptionCodeQuery) ([]*SubscriptionCode, int64, error) {
	filters.Keyword = keyword
	return GetAllSubscriptionCodes(startIdx, num, filters)
}

func GetSubscriptionCodeBatchSummaries(filters SubscriptionCodeQuery, limit int) ([]*CodeBatchSummary, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	now := common.GetTimestamp()
	query, err := applySubscriptionCodeFilters(modelDB().Model(&SubscriptionCode{}), filters)
	if err != nil {
		return nil, err
	}
	summaries := make([]*CodeBatchSummary, 0)
	err = query.
		Where("batch_no != ''").
		Select(
			`batch_no,
			COUNT(*) AS total_count,
			SUM(CASE WHEN status = ? AND (expires_at = 0 OR expires_at >= ?) AND (max_uses = 0 OR used_count < max_uses) THEN 1 ELSE 0 END) AS available_count,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS enabled_count,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS disabled_count,
			SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS used_count,
			SUM(CASE WHEN max_uses > 0 AND used_count >= max_uses THEN 1 ELSE 0 END) AS exhausted_count,
			SUM(CASE WHEN expires_at != 0 AND expires_at < ? THEN 1 ELSE 0 END) AS expired_count,
			MAX(created_at) AS latest_created_at`,
			SubscriptionCodeStatusEnabled,
			now,
			SubscriptionCodeStatusEnabled,
			SubscriptionCodeStatusDisabled,
			SubscriptionCodeStatusUsed,
			now,
		).
		Group("batch_no").
		Order("latest_created_at desc").
		Limit(limit).
		Scan(&summaries).Error
	return summaries, err
}

func GetSubscriptionCodeById(id int) (*SubscriptionCode, error) {
	if id == 0 {
		return nil, errors.New("subscription code id is empty")
	}
	subscriptionCode := SubscriptionCode{Id: id}
	if err := modelDB().First(&subscriptionCode, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &subscriptionCode, nil
}

func validateSubscriptionCodeQuery(tx *gorm.DB, rawCode string, forUpdate bool) (*SubscriptionCode, error) {
	code := normalizeSubscriptionCode(rawCode)
	if code == "" {
		return nil, errors.New("subscription code is required")
	}
	subscriptionCode := &SubscriptionCode{}
	query := tx
	if forUpdate {
		query = lockForUpdate(query)
	}
	err := query.Where("code = ?", code).First(subscriptionCode).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("invalid subscription code")
		}
		return nil, err
	}
	if subscriptionCode.Status != SubscriptionCodeStatusEnabled {
		return nil, errors.New("subscription code is disabled")
	}
	if subscriptionCode.IsExpired() {
		return nil, errors.New("subscription code has expired")
	}
	if subscriptionCode.IsExhausted() {
		return nil, errors.New("subscription code has been used up")
	}
	return subscriptionCode, nil
}

func ValidateSubscriptionCode(rawCode string) (*SubscriptionCode, error) {
	return validateSubscriptionCodeQuery(modelDB(), rawCode, false)
}

func ValidateSubscriptionCodeTx(tx *gorm.DB, rawCode string) (*SubscriptionCode, error) {
	return validateSubscriptionCodeQuery(tx, rawCode, true)
}

func FindSubscriptionCodeByCode(rawCode string) (*SubscriptionCode, error) {
	code := normalizeSubscriptionCode(rawCode)
	if code == "" {
		return nil, errors.New("subscription code is required")
	}
	subscriptionCode := &SubscriptionCode{}
	err := modelDB().Where("code = ?", code).First(subscriptionCode).Error
	return subscriptionCode, err
}

func (subscriptionCode *SubscriptionCode) Insert() error {
	return modelDB().Create(subscriptionCode).Error
}

func (subscriptionCode *SubscriptionCode) Update() error {
	return modelDB().Model(subscriptionCode).Select(
		"name", "plan_id", "product_key", "product_plan_key", "product_entitlements_json",
		"status", "expires_at", "max_uses", "batch_no", "campaign_name", "channel",
		"source_platform", "external_order_no", "notes", "updated_at",
	).Updates(subscriptionCode).Error
}

func (subscriptionCode *SubscriptionCode) Delete() error {
	return modelDB().Delete(subscriptionCode).Error
}

func DeleteSubscriptionCodeById(id int) error {
	if id == 0 {
		return errors.New("subscription code id is empty")
	}
	subscriptionCode := SubscriptionCode{Id: id}
	if err := modelDB().Where("id = ?", id).First(&subscriptionCode).Error; err != nil {
		return err
	}
	return subscriptionCode.Delete()
}

func BatchDeleteSubscriptionCodes(ids []int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids cannot be empty")
	}
	result := modelDB().Where("id IN ?", ids).Delete(&SubscriptionCode{})
	return result.RowsAffected, result.Error
}

func BatchUpdateSubscriptionCodeStatus(ids []int, status int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids cannot be empty")
	}
	if status != SubscriptionCodeStatusEnabled && status != SubscriptionCodeStatusDisabled {
		return 0, errors.New("invalid subscription code status")
	}
	result := modelDB().Model(&SubscriptionCode{}).
		Where("id IN ?", ids).
		Where("status IN ?", []int{SubscriptionCodeStatusEnabled, SubscriptionCodeStatusDisabled}).
		Update("status", status)
	return result.RowsAffected, result.Error
}

func GetSubscriptionCodeUsages(startIdx int, num int, subscriptionCodeId int) (usages []*SubscriptionCodeUsageView, total int64, err error) {
	baseQuery := modelDB().Table("subscription_code_usages AS scu").
		Joins("LEFT JOIN subscription_codes sc ON sc.id = scu.subscription_code_id").
		Joins("LEFT JOIN users u ON u.id = scu.user_id").
		Joins("LEFT JOIN subscription_plans sp ON sp.id = scu.plan_id")
	if subscriptionCodeId > 0 {
		baseQuery = baseQuery.Where("scu.subscription_code_id = ?", subscriptionCodeId)
	}
	if err = baseQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err = baseQuery.Select("scu.id, scu.subscription_code_id, sc.code, sc.name AS subscription_code_name, scu.plan_id, sp.title AS plan_title, scu.user_id, u.username, scu.user_subscription_id, scu.used_at, scu.ip, scu.notes").
		Order("scu.id desc").
		Limit(num).
		Offset(startIdx).
		Scan(&usages).Error
	if err != nil {
		return nil, 0, err
	}
	return usages, total, nil
}

func BuildSubscriptionCodes(createBy int, template SubscriptionCode) ([]*SubscriptionCode, []string) {
	count := template.Count
	if count <= 0 {
		count = 1
	}
	createdCodes := make([]*SubscriptionCode, 0, count)
	codes := make([]string, 0, count)
	for range count {
		code := template.Code
		if count > 1 || strings.TrimSpace(code) == "" {
			code = strings.ToUpper(common.GetUUID())
		}
		subscriptionCode := &SubscriptionCode{
			Code:                    code,
			Name:                    template.Name,
			PlanId:                  template.PlanId,
			ProductKey:              template.ProductKey,
			ProductPlanKey:          template.ProductPlanKey,
			ProductEntitlementsJSON: template.ProductEntitlementsJSON,
			Status:                  template.Status,
			ExpiresAt:               template.ExpiresAt,
			MaxUses:                 template.MaxUses,
			CreatedBy:               createBy,
			BatchNo:                 template.BatchNo,
			CampaignName:            template.CampaignName,
			Channel:                 template.Channel,
			SourcePlatform:          template.SourcePlatform,
			ExternalOrderNo:         template.ExternalOrderNo,
			Notes:                   template.Notes,
		}
		createdCodes = append(createdCodes, subscriptionCode)
		codes = append(codes, normalizeSubscriptionCode(code))
	}
	return createdCodes, codes
}

func ValidateSubscriptionCodeAdminPayload(subscriptionCode *SubscriptionCode) error {
	if subscriptionCode == nil {
		return errors.New("subscription code payload is required")
	}
	subscriptionCode.trimFields()
	if subscriptionCode.Name == "" {
		return errors.New("subscription code name is required")
	}
	if len([]rune(subscriptionCode.Name)) > 64 {
		return errors.New("subscription code name cannot exceed 64 characters")
	}
	subscriptionCode.Code = normalizeSubscriptionCode(subscriptionCode.Code)
	if subscriptionCode.Code != "" && len([]rune(subscriptionCode.Code)) > 64 {
		return errors.New("subscription code cannot exceed 64 characters")
	}
	if subscriptionCode.PlanId <= 0 {
		return errors.New("plan ID is required")
	}
	if _, err := model.GetSubscriptionPlanById(subscriptionCode.PlanId); err != nil {
		return errors.New("subscription plan not found")
	}
	if subscriptionCode.MaxUses < 0 {
		return errors.New("max uses cannot be less than 0")
	}
	if subscriptionCode.ExpiresAt != 0 && subscriptionCode.ExpiresAt < common.GetTimestamp() {
		return errors.New("expiration time cannot be earlier than current time")
	}
	if subscriptionCode.Status == 0 {
		subscriptionCode.Status = SubscriptionCodeStatusEnabled
	}
	if subscriptionCode.Status != SubscriptionCodeStatusEnabled && subscriptionCode.Status != SubscriptionCodeStatusDisabled {
		return errors.New("invalid subscription code status")
	}
	return nil
}
