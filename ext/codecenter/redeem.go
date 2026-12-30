package codecenter

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/checkin"
	"github.com/QuantumNous/new-api/ext/concurrency"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const (
	RedeemCodeTypeRedemption   = "redemption"
	RedeemCodeTypeSubscription = "subscription"

	RedeemCodeActionQuotaTopUp          = "quota_topup"
	RedeemCodeActionGrantConcurrency    = "grant_concurrency"
	RedeemCodeActionQuotaAndConcurrency = "quota_and_concurrency"
	RedeemCodeActionCreateSubscription  = "create_subscription"
	RedeemCodeActionGrantMakeupCard     = "grant_makeup_card"
)

type RedeemCodeSubscriptionResult struct {
	SubscriptionId int    `json:"subscription_id"`
	PlanId         int    `json:"plan_id"`
	PlanTitle      string `json:"plan_title"`
	StartTime      int64  `json:"start_time"`
	EndTime        int64  `json:"end_time"`
	Status         string `json:"status"`
	Source         string `json:"source"`
}

type RedeemCodeConcurrencyResult struct {
	Mode              string `json:"mode"`
	Value             int    `json:"value"`
	EffectiveLimit    int    `json:"effective_limit"`
	GlobalDefault     int    `json:"global_default"`
	UserOverride      *int   `json:"user_override,omitempty"`
	CodeStackTotal    int    `json:"code_stack_total"`
	CodeOverrideValue int    `json:"code_override_value"`
	ExpiresAt         int64  `json:"expires_at"`
}

type RedeemCodeResult struct {
	CodeType     string                        `json:"code_type"`
	Action       string                        `json:"action"`
	Message      string                        `json:"message"`
	Quota        int                           `json:"quota,omitempty"`
	MakeupCards  int                           `json:"makeup_cards,omitempty"`
	Concurrency  *RedeemCodeConcurrencyResult  `json:"concurrency,omitempty"`
	Subscription *RedeemCodeSubscriptionResult `json:"subscription,omitempty"`
}

func redemptionConcurrencyMode(benefitType string, raw string) string {
	switch normalizeRedemptionBenefitType(benefitType) {
	case RedemptionBenefitTypeConcurrencyOverride:
		return concurrency.ModeOverride
	case RedemptionBenefitTypeConcurrencyStack:
		return concurrency.ModeStack
	default:
		if strings.EqualFold(strings.TrimSpace(raw), concurrency.ModeOverride) {
			return concurrency.ModeOverride
		}
		return concurrency.ModeStack
	}
}

func grantRedemptionConcurrencyTx(tx *gorm.DB, userId int, redemption *model.Redemption, ext ExtRedemption, benefitType string) error {
	var count int64
	if err := tx.Model(&concurrency.UserConcurrencyGrant{}).
		Where("source_type = ? AND source_id = ?", concurrency.SourceRedemption, redemption.Id).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	grant := &concurrency.UserConcurrencyGrant{
		UserId:     userId,
		SourceType: concurrency.SourceRedemption,
		SourceId:   redemption.Id,
		Mode:       redemptionConcurrencyMode(benefitType, ext.ConcurrencyMode),
		Value:      ext.ConcurrencyValue,
		Status:     concurrency.StatusActive,
		StartsAt:   common.GetTimestamp(),
		ExpiresAt:  ext.BenefitExpiresAt,
		Notes:      fmt.Sprintf("Redemption code %s", redemption.Key),
	}
	return concurrency.CreateUserConcurrencyGrantTx(tx, grant)
}

func onRedeemExtraGrant(tx *gorm.DB, userId int, redemption *model.Redemption) error {
	if tx == nil || redemption == nil {
		return errors.New("invalid redemption hook arguments")
	}
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	var ext ExtRedemption
	err := tx.Where("redemption_id = ?", redemption.Id).First(&ext).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	benefitType := normalizeRedemptionBenefitType(ext.BenefitType)
	switch benefitType {
	case RedemptionBenefitTypeQuota:
		return nil
	case RedemptionBenefitTypeMixed:
		if redemption.Quota <= 0 {
			return errors.New("mixed redemption quota must be positive")
		}
		if ext.ConcurrencyValue <= 0 {
			return nil
		}
		return grantRedemptionConcurrencyTx(tx, userId, redemption, ext, benefitType)
	case RedemptionBenefitTypeConcurrencyStack, RedemptionBenefitTypeConcurrencyOverride:
		if ext.ConcurrencyValue <= 0 {
			return errors.New("redemption concurrency value must be positive")
		}
		if err := grantRedemptionConcurrencyTx(tx, userId, redemption, ext, benefitType); err != nil {
			return err
		}
		redemption.Quota = 0
		return nil
	case RedemptionBenefitTypeMakeupCard:
		if redemption.Quota <= 0 {
			return errors.New("redemption makeup card count must be positive")
		}
		if err := checkin.GrantUserMakeupCardsTx(tx, userId, redemption.Quota, "redemption", "", common.GetTimestamp()); err != nil {
			return err
		}
		redemption.Quota = 0
		return nil
	case RedemptionBenefitTypeProductEntitlement:
		common.SysLog(common.LogText("codecenter: product_entitlement redemption %d is retired, no product entitlement granted", redemption.Id))
		if redemption.Quota <= 0 {
			return errors.New("product entitlement redemption is no longer supported")
		}
		return nil
	default:
		return nil
	}
}

func ConsumeSubscriptionCodeForUser(userId int, rawCode string, clientIP string, notes string) (*model.UserSubscription, *model.SubscriptionPlan, error) {
	code := normalizeSubscriptionCode(rawCode)
	if code == "" {
		return nil, nil, errors.New("subscription code is required")
	}
	if userId <= 0 {
		return nil, nil, errors.New("invalid user id")
	}
	var snapshot SubscriptionCode
	if err := modelDB().Where("code = ?", code).First(&snapshot).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, errors.New("invalid subscription code")
		}
		return nil, nil, err
	}
	plan, err := model.GetSubscriptionPlanById(snapshot.PlanId)
	if err != nil {
		return nil, nil, errors.New("subscription plan not found")
	}
	var subscription *model.UserSubscription
	err = modelDB().Transaction(func(tx *gorm.DB) error {
		var txErr error
		subscription, txErr = consumeSubscriptionCodeTx(tx, userId, code, plan, clientIP, notes)
		return txErr
	})
	if err != nil {
		return nil, nil, err
	}
	invalidateUserCache(userId)
	model.RecordLog(userId, model.LogTypeTopup, common.NewMessage(
		"Subscription activated via subscription code: {{plan}}, subscription ID: {{id}}",
		map[string]any{"plan": plan.Title, "id": subscription.Id},
	))
	return subscription, plan, nil
}

func consumeSubscriptionCodeTx(tx *gorm.DB, userId int, code string, plan *model.SubscriptionPlan, clientIP string, notes string) (*model.UserSubscription, error) {
	locked := &SubscriptionCode{}
	if err := lockForUpdate(tx).Where("code = ?", code).First(locked).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("invalid subscription code")
		}
		return nil, err
	}
	if locked.Status != SubscriptionCodeStatusEnabled {
		return nil, errors.New("subscription code is disabled")
	}
	if locked.IsExpired() {
		return nil, errors.New("subscription code has expired")
	}
	if locked.IsExhausted() {
		return nil, errors.New("subscription code has been used up")
	}
	now := common.GetTimestamp()
	newUsed := locked.UsedCount + 1
	newStatus := SubscriptionCodeStatusEnabled
	if locked.MaxUses > 0 && newUsed >= locked.MaxUses {
		newStatus = SubscriptionCodeStatusUsed
	}
	result := tx.Model(&SubscriptionCode{}).
		Where("id = ? AND status = ? AND used_count = ? AND (max_uses = 0 OR used_count < max_uses)",
			locked.Id, SubscriptionCodeStatusEnabled, locked.UsedCount).
		Updates(map[string]any{
			"used_count": newUsed,
			"status":     newStatus,
			"updated_at": now,
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, errors.New("subscription code has been used up")
	}
	subscription, err := model.CreateUserSubscriptionFromPlanTx(tx, userId, plan, "subscription_code")
	if err != nil {
		return nil, err
	}
	usage := SubscriptionCodeUsage{
		SubscriptionCodeId: locked.Id,
		UserId:             userId,
		UserSubscriptionId: subscription.Id,
		PlanId:             plan.Id,
		UsedAt:             now,
		IP:                 strings.TrimSpace(clientIP),
		Notes:              notes,
	}
	if err := tx.Create(&usage).Error; err != nil {
		return nil, err
	}
	return subscription, nil
}

func redeemSubscriptionCodeUnified(userId int, rawCode string, clientIP string) (*RedeemCodeResult, error) {
	subscription, plan, err := ConsumeSubscriptionCodeForUser(userId, rawCode, clientIP, "redeem_code")
	if err != nil {
		return nil, err
	}
	return &RedeemCodeResult{
		CodeType: RedeemCodeTypeSubscription,
		Action:   RedeemCodeActionCreateSubscription,
		Message:  "Subscription activated successfully",
		Subscription: &RedeemCodeSubscriptionResult{
			SubscriptionId: subscription.Id,
			PlanId:         plan.Id,
			PlanTitle:      plan.Title,
			StartTime:      subscription.StartTime,
			EndTime:        subscription.EndTime,
			Status:         subscription.Status,
			Source:         subscription.Source,
		},
	}, nil
}

func findRedemptionForRedeem(rawCode string) (*model.Redemption, error) {
	keys := []string{rawCode}
	upper := normalizeRedemptionKey(rawCode)
	if upper != rawCode {
		keys = append(keys, upper)
	}
	redemption := &model.Redemption{}
	err := modelDB().Where(keyColumn()+" IN ?", keys).Order("id asc").First(redemption).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return redemption, nil
}

func buildRedemptionRedeemResult(userId int, quota int, redemption *model.Redemption, ext ExtRedemption) *RedeemCodeResult {
	benefitType := normalizeRedemptionBenefitType(ext.BenefitType)
	includesQuota := redemptionIncludesQuotaBenefit(benefitType)
	hasConcurrency := redemptionIncludesConcurrencyBenefit(benefitType) && ext.ConcurrencyValue > 0
	result := &RedeemCodeResult{
		CodeType: RedeemCodeTypeRedemption,
		Action:   RedeemCodeActionQuotaTopUp,
		Message:  "Redeemed successfully, quota credited",
		Quota:    quota,
	}
	switch {
	case benefitType == RedemptionBenefitTypeProductEntitlement:
		result.Action = RedeemCodeActionQuotaTopUp
		result.Message = "Redeemed successfully, quota credited"
		result.Quota = quota
	case benefitType == RedemptionBenefitTypeMakeupCard:
		result.Action = RedeemCodeActionGrantMakeupCard
		result.Message = "Redeemed successfully, makeup cards credited"
		result.Quota = 0
		result.MakeupCards = redemption.Quota
	case includesQuota && hasConcurrency:
		result.Action = RedeemCodeActionQuotaAndConcurrency
		result.Message = "Redeemed successfully, quota and concurrency benefits are active"
		result.Quota = quota
	case hasConcurrency:
		result.Action = RedeemCodeActionGrantConcurrency
		result.Message = "Redeemed successfully, concurrency benefit is active"
		result.Quota = 0
	default:
		result.Action = RedeemCodeActionQuotaTopUp
		result.Message = "Redeemed successfully, quota credited"
		result.Quota = quota
	}
	if hasConcurrency {
		conc := &RedeemCodeConcurrencyResult{
			Mode:      redemptionConcurrencyMode(benefitType, ext.ConcurrencyMode),
			Value:     ext.ConcurrencyValue,
			ExpiresAt: ext.BenefitExpiresAt,
		}
		snapshot, snapErr := concurrency.GetUserConcurrencySnapshot(userId)
		if snapErr == nil && snapshot != nil {
			conc.EffectiveLimit = snapshot.EffectiveLimit
			conc.GlobalDefault = snapshot.GlobalDefault
			conc.UserOverride = snapshot.UserOverride
			conc.CodeStackTotal = snapshot.CodeStackTotal
			conc.CodeOverrideValue = snapshot.CodeOverrideValue
		} else if snapErr != nil {
			result.Message = result.Message + "; concurrency snapshot is temporarily unavailable, refresh later to see the effective limit"
		}
		result.Concurrency = conc
	}
	return result
}

func redeemRedemptionUnified(userId int, rawCode string) (*RedeemCodeResult, error) {
	redemption, err := findRedemptionForRedeem(rawCode)
	if err != nil {
		return nil, err
	}
	if redemption == nil {
		return nil, errors.New("invalid redemption code")
	}
	quota, err := model.Redeem(redemption.Key, userId)
	if err != nil {
		return nil, err
	}
	var ext ExtRedemption
	err = modelDB().Where("redemption_id = ?", redemption.Id).First(&ext).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		common.SysError(common.LogText("codecenter: load redemption ext failed (id=%d): %s", redemption.Id, err.Error()))
		ext = ExtRedemption{BenefitType: RedemptionBenefitTypeQuota}
	} else if errors.Is(err, gorm.ErrRecordNotFound) {
		ext = ExtRedemption{BenefitType: RedemptionBenefitTypeQuota}
	}
	result := buildRedemptionRedeemResult(userId, quota, redemption, ext)
	if result.Action == RedeemCodeActionGrantConcurrency {
		model.RecordLog(userId, model.LogTypeTopup, common.NewMessage(
			"Redeemed concurrency benefit via redemption code: {{mode}} {{value}}, code ID {{id}}",
			map[string]any{"mode": result.Concurrency.Mode, "value": result.Concurrency.Value, "id": redemption.Id},
		))
	} else if result.Action == RedeemCodeActionGrantMakeupCard {
		model.RecordLog(userId, model.LogTypeTopup, common.NewMessage(
			"Redeemed makeup cards via redemption code: {{count}}, code ID {{id}}",
			map[string]any{"count": redemption.Quota, "id": redemption.Id},
		))
	}
	return result, nil
}

func RedeemUnifiedCode(userId int, rawCode string, clientIP string) (*RedeemCodeResult, error) {
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return nil, errors.New("Redeem code is required")
	}
	if userId <= 0 {
		return nil, errors.New("Invalid user ID")
	}
	subscriptionCode, err := FindSubscriptionCodeByCode(code)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err == nil && subscriptionCode != nil && subscriptionCode.Id > 0 {
		return redeemSubscriptionCodeUnified(userId, code, clientIP)
	}
	return redeemRedemptionUnified(userId, code)
}
