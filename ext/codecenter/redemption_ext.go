package codecenter

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ExtRedemption struct {
	RedemptionId     int    `json:"redemption_id" gorm:"column:redemption_id;primaryKey;autoIncrement:false"`
	BenefitType      string `json:"benefit_type" gorm:"type:varchar(32);not null;default:'quota'"`
	ConcurrencyMode  string `json:"concurrency_mode" gorm:"type:varchar(16);default:''"`
	ConcurrencyValue int    `json:"concurrency_value" gorm:"type:int;not null;default:0"`
	BenefitExpiresAt int64  `json:"benefit_expires_at" gorm:"type:bigint;not null;default:0"`
	BatchNo          string `json:"batch_no" gorm:"type:varchar(128);index"`
	CampaignName     string `json:"campaign_name" gorm:"type:varchar(128)"`
	Channel          string `json:"channel" gorm:"type:varchar(64)"`
	SourcePlatform   string `json:"source_platform" gorm:"type:varchar(64)"`
	ExternalOrderNo  string `json:"external_order_no" gorm:"type:varchar(128)"`
	Notes            string `json:"notes" gorm:"type:text"`
	CreatedAt        int64  `json:"created_at" gorm:"type:bigint;not null;default:0"`
	UpdatedAt        int64  `json:"updated_at" gorm:"type:bigint;not null;default:0"`
}

func (ExtRedemption) TableName() string {
	return "ext_redemption_ext"
}

type ExtSubscriptionPlan struct {
	PlanId          int     `json:"plan_id" gorm:"column:plan_id;primaryKey;autoIncrement:false"`
	GiftQuotaAmount float64 `json:"gift_quota_amount" gorm:"type:decimal(10,6);not null;default:0"`
	UpdatedAt       int64   `json:"updated_at" gorm:"type:bigint;not null;default:0"`
}

func (ExtSubscriptionPlan) TableName() string {
	return "ext_subscription_plan_ext"
}

type SubscriptionGiftLedger struct {
	Id                 int    `json:"id"`
	UserSubscriptionId int    `json:"user_subscription_id" gorm:"uniqueIndex"`
	UserId             int    `json:"user_id" gorm:"index"`
	PlanId             int    `json:"plan_id" gorm:"index"`
	GiftQuota          int    `json:"gift_quota"`
	Status             string `json:"status" gorm:"type:varchar(16);index"`
	AppliedAt          int64  `json:"applied_at" gorm:"type:bigint;not null;default:0"`
	LastError          string `json:"last_error" gorm:"type:text"`
	CreatedAt          int64  `json:"created_at" gorm:"type:bigint;not null;default:0"`
	UpdatedAt          int64  `json:"updated_at" gorm:"type:bigint;not null;default:0"`
}

func (SubscriptionGiftLedger) TableName() string {
	return "ext_subscription_gift_ledger"
}

type ExtCursor struct {
	Name      string `json:"name" gorm:"type:varchar(64);primaryKey"`
	Value     int64  `json:"value" gorm:"type:bigint;not null;default:0"`
	UpdatedAt int64  `json:"updated_at" gorm:"type:bigint;not null;default:0"`
}

func (ExtCursor) TableName() string {
	return "ext_codecenter_cursors"
}

type RedemptionQuery struct {
	Keyword         string
	Status          int
	Availability    string
	BenefitType     string
	BatchNo         string
	CampaignName    string
	Channel         string
	SourcePlatform  string
	ExternalOrderNo string
	CreatedBy       int
	CreatedFrom     int64
	CreatedTo       int64
}

type RedemptionView struct {
	Id               int    `json:"id"`
	UserId           int    `json:"user_id"`
	Key              string `json:"key"`
	Status           int    `json:"status"`
	Name             string `json:"name"`
	Quota            int    `json:"quota"`
	CreatedTime      int64  `json:"created_time"`
	RedeemedTime     int64  `json:"redeemed_time"`
	UsedUserId       int    `json:"used_user_id"`
	ExpiredTime      int64  `json:"expired_time"`
	BenefitType      string `json:"benefit_type"`
	ConcurrencyMode  string `json:"concurrency_mode"`
	ConcurrencyValue int    `json:"concurrency_value"`
	BenefitExpiresAt int64  `json:"benefit_expires_at"`
	BatchNo          string `json:"batch_no"`
	CampaignName     string `json:"campaign_name"`
	Channel          string `json:"channel"`
	SourcePlatform   string `json:"source_platform"`
	ExternalOrderNo  string `json:"external_order_no"`
	Notes            string `json:"notes"`
}

type RedemptionAdminPayload struct {
	Id               int    `json:"id"`
	Name             string `json:"name"`
	Quota            int    `json:"quota"`
	Status           int    `json:"status"`
	Key              string `json:"key"`
	ExpiredTime      int64  `json:"expired_time"`
	Count            int    `json:"count"`
	BenefitType      string `json:"benefit_type"`
	ConcurrencyMode  string `json:"concurrency_mode"`
	ConcurrencyValue int    `json:"concurrency_value"`
	BenefitExpiresAt int64  `json:"benefit_expires_at"`
	BatchNo          string `json:"batch_no"`
	CampaignName     string `json:"campaign_name"`
	Channel          string `json:"channel"`
	SourcePlatform   string `json:"source_platform"`
	ExternalOrderNo  string `json:"external_order_no"`
	Notes            string `json:"notes"`
}

func normalizeRedemptionKey(key string) string {
	return strings.ToUpper(strings.TrimSpace(key))
}

func normalizeRedemptionBenefitType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case RedemptionBenefitTypeConcurrencyStack:
		return RedemptionBenefitTypeConcurrencyStack
	case RedemptionBenefitTypeConcurrencyOverride:
		return RedemptionBenefitTypeConcurrencyOverride
	case RedemptionBenefitTypeMixed:
		return RedemptionBenefitTypeMixed
	case RedemptionBenefitTypeMakeupCard:
		return RedemptionBenefitTypeMakeupCard
	case RedemptionBenefitTypeProductEntitlement:
		return RedemptionBenefitTypeProductEntitlement
	default:
		return RedemptionBenefitTypeQuota
	}
}

func normalizeRedemptionConcurrencyMode(benefitType string, raw string) string {
	switch normalizeRedemptionBenefitType(benefitType) {
	case RedemptionBenefitTypeConcurrencyOverride:
		return "override"
	case RedemptionBenefitTypeConcurrencyStack:
		return "stack"
	default:
		if strings.EqualFold(strings.TrimSpace(raw), "override") {
			return "override"
		}
		return "stack"
	}
}

func redemptionIncludesQuotaBenefit(benefitType string) bool {
	bt := normalizeRedemptionBenefitType(benefitType)
	return bt == RedemptionBenefitTypeQuota || bt == RedemptionBenefitTypeMixed
}

func redemptionIncludesConcurrencyBenefit(benefitType string) bool {
	bt := normalizeRedemptionBenefitType(benefitType)
	return bt == RedemptionBenefitTypeConcurrencyStack ||
		bt == RedemptionBenefitTypeConcurrencyOverride ||
		bt == RedemptionBenefitTypeMixed
}

func redemptionIncludesMakeupCardBenefit(benefitType string) bool {
	return normalizeRedemptionBenefitType(benefitType) == RedemptionBenefitTypeMakeupCard
}

func redemptionIncludesProductEntitlementBenefit(benefitType string) bool {
	return normalizeRedemptionBenefitType(benefitType) == RedemptionBenefitTypeProductEntitlement
}

func ValidateRedemptionAdminPayload(payload *RedemptionAdminPayload, isUpdate bool) error {
	if payload == nil {
		return errors.New("redemption code payload is required")
	}
	payload.Name = strings.TrimSpace(payload.Name)
	if payload.Name == "" {
		return errors.New("redemption code name is required")
	}
	if len([]rune(payload.Name)) > 64 {
		return errors.New("redemption code name cannot exceed 64 characters")
	}
	payload.Key = normalizeRedemptionKey(payload.Key)
	if payload.Key != "" && len([]rune(payload.Key)) > 64 {
		return errors.New("redemption code cannot exceed 64 characters")
	}
	rawBenefitType := strings.ToLower(strings.TrimSpace(payload.BenefitType))
	if rawBenefitType == RedemptionBenefitTypeProductEntitlement {
		return errors.New("product_entitlement redemption codes are no longer supported")
	}
	payload.BenefitType = normalizeRedemptionBenefitType(rawBenefitType)
	payload.ConcurrencyMode = normalizeRedemptionConcurrencyMode(payload.BenefitType, payload.ConcurrencyMode)
	if payload.Count < 0 {
		return errors.New("batch create count cannot be less than 0")
	}
	if payload.Count > 100 {
		return errors.New("batch create count cannot exceed 100")
	}
	if payload.Status == 0 {
		payload.Status = common.RedemptionCodeStatusEnabled
	}
	if err := validateRedemptionStatusAndExpiry(payload, isUpdate); err != nil {
		return err
	}
	if err := validateRedemptionBenefitPayload(payload); err != nil {
		return err
	}
	payload.BatchNo = strings.TrimSpace(payload.BatchNo)
	payload.CampaignName = strings.TrimSpace(payload.CampaignName)
	payload.Channel = strings.TrimSpace(payload.Channel)
	payload.SourcePlatform = strings.TrimSpace(payload.SourcePlatform)
	payload.ExternalOrderNo = strings.TrimSpace(payload.ExternalOrderNo)
	payload.Notes = strings.TrimSpace(payload.Notes)
	return nil
}

func validateRedemptionStatusAndExpiry(payload *RedemptionAdminPayload, isUpdate bool) error {
	if isUpdate {
		if payload.Status != common.RedemptionCodeStatusEnabled &&
			payload.Status != common.RedemptionCodeStatusDisabled &&
			payload.Status != common.RedemptionCodeStatusUsed {
			return errors.New("invalid redemption code status")
		}
		return nil
	}
	if payload.Status != common.RedemptionCodeStatusEnabled &&
		payload.Status != common.RedemptionCodeStatusDisabled {
		return errors.New("invalid redemption code status")
	}
	now := common.GetTimestamp()
	if payload.ExpiredTime != 0 && payload.ExpiredTime < now {
		return errors.New("expiration time cannot be earlier than current time")
	}
	if payload.BenefitExpiresAt != 0 && payload.BenefitExpiresAt < now {
		return errors.New("benefit expiration time cannot be earlier than current time")
	}
	return nil
}

func validateRedemptionBenefitPayload(payload *RedemptionAdminPayload) error {
	if payload.Status == common.RedemptionCodeStatusUsed {
		return nil
	}
	switch {
	case redemptionIncludesMakeupCardBenefit(payload.BenefitType):
		if payload.Quota <= 0 {
			return errors.New("makeup card count must be greater than 0")
		}
	case redemptionIncludesQuotaBenefit(payload.BenefitType):
		if payload.Quota <= 0 {
			return errors.New("redemption quota must be greater than 0")
		}
	default:
		if payload.Quota < 0 {
			return errors.New("redemption quota cannot be negative")
		}
	}
	if payload.Quota > 0 {
		if err := common.ValidateWalletQuota(payload.Quota); err != nil {
			return err
		}
	}
	if redemptionIncludesConcurrencyBenefit(payload.BenefitType) {
		if payload.ConcurrencyValue <= 0 {
			return errors.New("concurrency benefit value must be greater than 0")
		}
		return nil
	}
	payload.ConcurrencyValue = 0
	payload.ConcurrencyMode = ""
	payload.BenefitExpiresAt = 0
	return nil
}

const redemptionViewSelect = "r.*, COALESCE(e.benefit_type, 'quota') AS benefit_type, COALESCE(e.concurrency_mode, '') AS concurrency_mode, COALESCE(e.concurrency_value, 0) AS concurrency_value, COALESCE(e.benefit_expires_at, 0) AS benefit_expires_at, COALESCE(e.batch_no, '') AS batch_no, COALESCE(e.campaign_name, '') AS campaign_name, COALESCE(e.channel, '') AS channel, COALESCE(e.source_platform, '') AS source_platform, COALESCE(e.external_order_no, '') AS external_order_no, COALESCE(e.notes, '') AS notes"

func redemptionViewQuery(db *gorm.DB) *gorm.DB {
	return db.Table("redemptions AS r").
		Joins("LEFT JOIN ext_redemption_ext AS e ON e.redemption_id = r.id").
		Where("r.deleted_at IS NULL")
}

func applyRedemptionFilters(query *gorm.DB, filters RedemptionQuery, prefix string) (*gorm.DB, error) {
	now := common.GetTimestamp()
	if keyword := strings.TrimSpace(filters.Keyword); keyword != "" {
		keyExpr := prefix + keyColumn()
		extClause := "COALESCE(e.batch_no, '') LIKE ? ESCAPE '!' OR COALESCE(e.campaign_name, '') LIKE ? ESCAPE '!' OR COALESCE(e.channel, '') LIKE ? ESCAPE '!' OR COALESCE(e.source_platform, '') LIKE ? ESCAPE '!' OR COALESCE(e.external_order_no, '') LIKE ? ESCAPE '!' OR COALESCE(e.notes, '') LIKE ? ESCAPE '!'"
		extLike := likeContains(keyword)
		extArgs := []any{extLike, extLike, extLike, extLike, extLike, extLike}
		if id, convErr := strconv.Atoi(keyword); convErr == nil {
			args := append([]any{id, likeContains(keyword), likeContains(strings.ToUpper(keyword))}, extArgs...)
			query = query.Where(prefix+"id = ? OR "+prefix+"name LIKE ? ESCAPE '!' OR "+keyExpr+" LIKE ? ESCAPE '!' OR ("+extClause+")", args...)
		} else {
			args := append([]any{likeContains(keyword), likeContains(strings.ToUpper(keyword))}, extArgs...)
			query = query.Where(prefix+"name LIKE ? ESCAPE '!' OR "+keyExpr+" LIKE ? ESCAPE '!' OR ("+extClause+")", args...)
		}
	}
	if filters.Status != 0 {
		query = query.Where(prefix+"status = ?", filters.Status)
	}
	if filters.CreatedBy > 0 {
		query = query.Where(prefix+"user_id = ?", filters.CreatedBy)
	}
	if filters.CreatedFrom > 0 {
		query = query.Where(prefix+"created_time >= ?", filters.CreatedFrom)
	}
	if filters.CreatedTo > 0 {
		query = query.Where(prefix+"created_time <= ?", filters.CreatedTo)
	}
	if raw := strings.TrimSpace(filters.BenefitType); raw != "" {
		query = query.Where("COALESCE(e.benefit_type, 'quota') = ?", normalizeRedemptionBenefitType(raw))
	}
	if batchNo := strings.TrimSpace(filters.BatchNo); batchNo != "" {
		query = query.Where("COALESCE(e.batch_no, '') LIKE ? ESCAPE '!'", likeContains(batchNo))
	}
	if campaignName := strings.TrimSpace(filters.CampaignName); campaignName != "" {
		query = query.Where("COALESCE(e.campaign_name, '') LIKE ? ESCAPE '!'", likeContains(campaignName))
	}
	if channel := strings.TrimSpace(filters.Channel); channel != "" {
		query = query.Where("COALESCE(e.channel, '') LIKE ? ESCAPE '!'", likeContains(channel))
	}
	if sourcePlatform := strings.TrimSpace(filters.SourcePlatform); sourcePlatform != "" {
		query = query.Where("COALESCE(e.source_platform, '') LIKE ? ESCAPE '!'", likeContains(sourcePlatform))
	}
	if externalOrderNo := strings.TrimSpace(filters.ExternalOrderNo); externalOrderNo != "" {
		query = query.Where("COALESCE(e.external_order_no, '') LIKE ? ESCAPE '!'", likeContains(externalOrderNo))
	}
	switch strings.ToLower(strings.TrimSpace(filters.Availability)) {
	case "":
		return query, nil
	case "available":
		query = query.Where(prefix+"status = ?", common.RedemptionCodeStatusEnabled).
			Where("("+prefix+"expired_time = 0 OR "+prefix+"expired_time >= ?)", now)
	case "expired":
		query = query.Where(prefix+"expired_time != 0 AND "+prefix+"expired_time < ?", now)
	case "disabled":
		query = query.Where(prefix+"status = ?", common.RedemptionCodeStatusDisabled)
	case "used":
		query = query.Where(prefix+"status = ?", common.RedemptionCodeStatusUsed)
	default:
		return nil, errors.New("invalid redemption code availability filter")
	}
	return query, nil
}

func GetRedemptionViews(startIdx int, num int, filters RedemptionQuery) (views []*RedemptionView, total int64, err error) {
	query, err := applyRedemptionFilters(redemptionViewQuery(modelDB()), filters, "r.")
	if err != nil {
		return nil, 0, err
	}
	if err = query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	views = make([]*RedemptionView, 0)
	if err = query.Select(redemptionViewSelect).Order("r.id desc").Limit(num).Offset(startIdx).Scan(&views).Error; err != nil {
		return nil, 0, err
	}
	return views, total, nil
}

func GetRedemptionViewById(id int) (*RedemptionView, error) {
	if id <= 0 {
		return nil, errors.New("invalid redemption code id")
	}
	var view RedemptionView
	if err := redemptionViewQuery(modelDB()).Select(redemptionViewSelect).Where("r.id = ?", id).Limit(1).Scan(&view).Error; err != nil {
		return nil, err
	}
	if view.Id == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &view, nil
}

func GetRedemptionBatchSummaries(filters RedemptionQuery, limit int) ([]*CodeBatchSummary, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query, err := applyRedemptionFilters(redemptionViewQuery(modelDB()), filters, "r.")
	if err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	summaries := make([]*CodeBatchSummary, 0)
	err = query.Where("COALESCE(e.batch_no, '') != ''").
		Select(
			`COALESCE(e.batch_no, '') AS batch_no,
			COUNT(*) AS total_count,
			SUM(CASE WHEN r.status = ? AND (r.expired_time = 0 OR r.expired_time >= ?) THEN 1 ELSE 0 END) AS available_count,
			SUM(CASE WHEN r.status = ? THEN 1 ELSE 0 END) AS enabled_count,
			SUM(CASE WHEN r.status = ? THEN 1 ELSE 0 END) AS disabled_count,
			SUM(CASE WHEN r.status = ? THEN 1 ELSE 0 END) AS used_count,
			SUM(CASE WHEN r.expired_time != 0 AND r.expired_time < ? THEN 1 ELSE 0 END) AS expired_count,
			MAX(r.created_time) AS latest_created_at`,
			common.RedemptionCodeStatusEnabled, now,
			common.RedemptionCodeStatusEnabled,
			common.RedemptionCodeStatusDisabled,
			common.RedemptionCodeStatusUsed, now,
		).
		Group("COALESCE(e.batch_no, '')").
		Order("latest_created_at desc").
		Limit(limit).
		Scan(&summaries).Error
	return summaries, err
}

func CreateRedemptionWithExt(operatorId int, payload *RedemptionAdminPayload) ([]string, error) {
	if operatorId <= 0 {
		return nil, errors.New("invalid operator")
	}
	if payload == nil {
		return nil, errors.New("redemption code payload is required")
	}
	if payload.Count <= 0 {
		payload.Count = 1
	}
	if err := ValidateRedemptionAdminPayload(payload, false); err != nil {
		return nil, err
	}
	if payload.Count > 1 && strings.TrimSpace(payload.Key) != "" {
		return nil, errors.New("cannot specify a fixed redemption code when creating multiple codes")
	}
	now := common.GetTimestamp()
	keys := make([]string, 0, payload.Count)
	err := modelDB().Transaction(func(tx *gorm.DB) error {
		for range payload.Count {
			key := payload.Key
			if payload.Count > 1 || key == "" {
				key = strings.ToUpper(common.GetUUID())
			}
			redemption := &model.Redemption{
				UserId:      operatorId,
				Key:         key,
				Status:      payload.Status,
				Name:        payload.Name,
				Quota:       payload.Quota,
				CreatedTime: now,
				ExpiredTime: payload.ExpiredTime,
			}
			if err := tx.Create(redemption).Error; err != nil {
				return err
			}
			ext := &ExtRedemption{
				RedemptionId:     redemption.Id,
				BenefitType:      payload.BenefitType,
				ConcurrencyMode:  payload.ConcurrencyMode,
				ConcurrencyValue: payload.ConcurrencyValue,
				BenefitExpiresAt: payload.BenefitExpiresAt,
				BatchNo:          payload.BatchNo,
				CampaignName:     payload.CampaignName,
				Channel:          payload.Channel,
				SourcePlatform:   payload.SourcePlatform,
				ExternalOrderNo:  payload.ExternalOrderNo,
				Notes:            payload.Notes,
				CreatedAt:        now,
				UpdatedAt:        now,
			}
			if err := tx.Create(ext).Error; err != nil {
				return err
			}
			keys = append(keys, redemption.Key)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return keys, nil
}

func UpdateRedemptionWithExt(id int, payload *RedemptionAdminPayload, statusOnly bool) (*RedemptionView, error) {
	if id <= 0 {
		return nil, errors.New("invalid redemption code id")
	}
	if payload == nil {
		return nil, errors.New("redemption code payload is required")
	}
	base, err := model.GetRedemptionById(id)
	if err != nil {
		return nil, err
	}
	if statusOnly {
		if payload.Status != common.RedemptionCodeStatusEnabled && payload.Status != common.RedemptionCodeStatusDisabled {
			return nil, errors.New("invalid redemption code status")
		}
		if err := modelDB().Model(&model.Redemption{}).Where("id = ?", id).Update("status", payload.Status).Error; err != nil {
			return nil, err
		}
		return GetRedemptionViewById(id)
	}
	payload.Count = 1
	if payload.Status == 0 {
		payload.Status = base.Status
	}
	if err := ValidateRedemptionAdminPayload(payload, true); err != nil {
		return nil, err
	}
	err = modelDB().Transaction(func(tx *gorm.DB) error {
		used := base.Status == common.RedemptionCodeStatusUsed
		if used {
			if err := tx.Model(&model.Redemption{}).Where("id = ?", id).Updates(map[string]any{
				"name":         payload.Name,
				"expired_time": payload.ExpiredTime,
			}).Error; err != nil {
				return err
			}
		} else if err := tx.Model(&model.Redemption{}).Where("id = ?", id).Updates(map[string]any{
			"name":         payload.Name,
			"status":       payload.Status,
			"quota":        payload.Quota,
			"expired_time": payload.ExpiredTime,
		}).Error; err != nil {
			return err
		}
		now := common.GetTimestamp()
		ext := ExtRedemption{
			RedemptionId:     id,
			BenefitType:      payload.BenefitType,
			ConcurrencyMode:  payload.ConcurrencyMode,
			ConcurrencyValue: payload.ConcurrencyValue,
			BenefitExpiresAt: payload.BenefitExpiresAt,
			BatchNo:          payload.BatchNo,
			CampaignName:     payload.CampaignName,
			Channel:          payload.Channel,
			SourcePlatform:   payload.SourcePlatform,
			ExternalOrderNo:  payload.ExternalOrderNo,
			Notes:            payload.Notes,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		updates := map[string]any{
			"batch_no":          ext.BatchNo,
			"campaign_name":     ext.CampaignName,
			"channel":           ext.Channel,
			"source_platform":   ext.SourcePlatform,
			"external_order_no": ext.ExternalOrderNo,
			"notes":             ext.Notes,
			"updated_at":        now,
		}
		if !used {
			updates["benefit_type"] = ext.BenefitType
			updates["concurrency_mode"] = ext.ConcurrencyMode
			updates["concurrency_value"] = ext.ConcurrencyValue
			updates["benefit_expires_at"] = ext.BenefitExpiresAt
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "redemption_id"}},
			DoUpdates: clause.Assignments(updates),
		}).Create(&ext).Error
	})
	if err != nil {
		return nil, err
	}
	return GetRedemptionViewById(id)
}

func DeleteRedemptionWithExt(id int) (*RedemptionView, error) {
	if id <= 0 {
		return nil, errors.New("invalid redemption code id")
	}
	view, err := GetRedemptionViewById(id)
	if err != nil {
		return nil, err
	}
	if err := modelDB().Where("id = ?", id).Delete(&model.Redemption{}).Error; err != nil {
		return nil, err
	}
	return view, nil
}

func BatchDeleteRedemptions(ids []int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids cannot be empty")
	}
	result := modelDB().Where("id IN ?", ids).Delete(&model.Redemption{})
	return result.RowsAffected, result.Error
}

func BatchUpdateRedemptionStatus(ids []int, status int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids cannot be empty")
	}
	if status != common.RedemptionCodeStatusEnabled && status != common.RedemptionCodeStatusDisabled {
		return 0, errors.New("invalid redemption code status")
	}
	result := modelDB().Model(&model.Redemption{}).
		Where("id IN ?", ids).
		Where("status IN ?", []int{common.RedemptionCodeStatusEnabled, common.RedemptionCodeStatusDisabled}).
		Update("status", status)
	return result.RowsAffected, result.Error
}

func GetSubscriptionPlanGiftQuota(planId int) (float64, error) {
	if planId <= 0 {
		return 0, errors.New("invalid plan id")
	}
	var ext ExtSubscriptionPlan
	err := modelDB().Where("plan_id = ?", planId).First(&ext).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return ext.GiftQuotaAmount, nil
}

const maxGiftQuotaAmount = 9999.999999

func SetSubscriptionPlanGiftQuota(planId int, amount float64) (*ExtSubscriptionPlan, error) {
	if planId <= 0 {
		return nil, errors.New("invalid plan id")
	}
	if math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil, errors.New("gift quota amount must be a finite number")
	}
	if amount < 0 {
		return nil, errors.New("gift quota amount cannot be negative")
	}
	if amount > maxGiftQuotaAmount {
		return nil, errors.New("gift quota amount cannot exceed 9999.999999")
	}
	if _, err := model.GetSubscriptionPlanById(planId); err != nil {
		return nil, errors.New("subscription plan not found")
	}
	now := common.GetTimestamp()
	ext := &ExtSubscriptionPlan{PlanId: planId, GiftQuotaAmount: amount, UpdatedAt: now}
	err := modelDB().Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "plan_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"gift_quota_amount": amount,
			"updated_at":        now,
		}),
	}).Create(ext).Error
	if err != nil {
		return nil, err
	}
	return ext, nil
}

type SubscriptionPlanExtView struct {
	PlanId          int     `json:"plan_id"`
	PlanTitle       string  `json:"plan_title,omitempty"`
	GiftQuotaAmount float64 `json:"gift_quota_amount"`
	UpdatedAt       int64   `json:"updated_at"`
}

func ListSubscriptionPlanExts() ([]*SubscriptionPlanExtView, error) {
	views := make([]*SubscriptionPlanExtView, 0)
	err := modelDB().Table("subscription_plans AS sp").
		Select("sp.id AS plan_id, sp.title AS plan_title, COALESCE(e.gift_quota_amount, 0) AS gift_quota_amount, COALESCE(e.updated_at, 0) AS updated_at").
		Joins("LEFT JOIN ext_subscription_plan_ext AS e ON e.plan_id = sp.id").
		Order("sp.id asc").
		Scan(&views).Error
	return views, err
}
