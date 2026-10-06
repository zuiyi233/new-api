package service

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/logger"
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
	RedeemCodeActionGrantProduct        = "grant_product_entitlement"
)

var (
	findSubscriptionCodeByCodeFn = model.FindSubscriptionCodeByCode
	getSubscriptionPlanByIdFn    = model.GetSubscriptionPlanById
	consumeSubscriptionCodeFn    = func(code *model.SubscriptionCode, userId int, clientIP string, notes string) (*model.UserSubscription, int, error) {
		return code.ConsumeForUser(userId, clientIP, notes)
	}
	redeemWithDetailFn           = model.RedeemWithDetail
	getUserConcurrencySnapshotFn = GetUserConcurrencySnapshot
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

type RedeemCodeResult struct {
	CodeType     string                        `json:"code_type"`
	Action       string                        `json:"action"`
	Message      string                        `json:"message"`
	Quota        int                           `json:"quota,omitempty"`
	Concurrency  *RedeemCodeConcurrencyResult  `json:"concurrency,omitempty"`
	Subscription *RedeemCodeSubscriptionResult `json:"subscription,omitempty"`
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

func RedeemUnifiedCode(userId int, rawCode string, clientIP string) (*RedeemCodeResult, error) {
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return nil, errors.New("交付码不能为空")
	}
	if userId <= 0 {
		return nil, errors.New("无效的用户 ID")
	}

	subscriptionCode, err := findSubscriptionCodeByCodeFn(code)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if subscriptionCode != nil && subscriptionCode.Id > 0 {
		return redeemSubscriptionCode(userId, code, clientIP)
	}

	quota, redemption, err := redeemWithDetailFn(code, userId)
	if err != nil {
		return nil, err
	}
	benefitType := normalizeRedemptionBenefitType(redemption.BenefitType)
	includesQuota := redemptionIncludesQuotaBenefit(benefitType)
	includesConcurrency := redemptionIncludesConcurrencyBenefit(benefitType)
	includesProduct := redemptionIncludesProductEntitlementBenefit(benefitType)

	result := &RedeemCodeResult{
		CodeType: RedeemCodeTypeRedemption,
		Action:   RedeemCodeActionQuotaTopUp,
		Message:  "兑换成功，额度已到账",
		Quota:    quota,
	}

	concurrencySnapshotWarning := ""
	if includesConcurrency {
		mode := strings.TrimSpace(redemption.ConcurrencyMode)
		if mode == "" {
			if benefitType == model.RedemptionBenefitTypeConcurrencyOverride {
				mode = model.ConcurrencyGrantModeOverride
			} else {
				mode = model.ConcurrencyGrantModeStack
			}
		}
		concurrency := &RedeemCodeConcurrencyResult{
			Mode:              mode,
			Value:             redemption.ConcurrencyValue,
			GlobalDefault:     0,
			EffectiveLimit:    0,
			CodeStackTotal:    0,
			CodeOverrideValue: 0,
			ExpiresAt:         redemption.BenefitExpiresAt,
		}
		snapshot, snapErr := getUserConcurrencySnapshotFn(userId)
		if snapErr == nil && snapshot != nil {
			concurrency.EffectiveLimit = snapshot.EffectiveLimit
			concurrency.GlobalDefault = snapshot.GlobalDefault
			concurrency.UserOverride = snapshot.UserOverride
			concurrency.CodeStackTotal = snapshot.CodeStackTotal
			concurrency.CodeOverrideValue = snapshot.CodeOverrideValue
		} else if snapErr != nil {
			concurrencySnapshotWarning = "并发快照暂不可用，请稍后刷新并发上限，但并发权益已生效"
		}
		result.Concurrency = concurrency
	}

	switch {
	case includesProduct:
		result.Action = RedeemCodeActionGrantProduct
		result.Message = "兑换成功，产品权益已生效"
		result.Quota = 0
	case includesQuota && includesConcurrency:
		result.Action = RedeemCodeActionQuotaAndConcurrency
		result.Message = "兑换成功，额度和并发权益已生效"
	case includesConcurrency:
		result.Action = RedeemCodeActionGrantConcurrency
		result.Message = "兑换成功，并发权益已生效"
		result.Quota = 0
	default:
		result.Action = RedeemCodeActionQuotaTopUp
		result.Message = "兑换成功，额度已到账"
	}
	if concurrencySnapshotWarning != "" {
		result.Message = fmt.Sprintf("%s；%s", result.Message, concurrencySnapshotWarning)
	}

	return result, nil
}

func redeemSubscriptionCode(userId int, rawCode string, clientIP string) (*RedeemCodeResult, error) {
	var logTitle string
	subscriptionCode, err := findSubscriptionCodeByCodeFn(rawCode)
	if err != nil {
		return nil, err
	}
	plan, err := getSubscriptionPlanByIdFn(subscriptionCode.PlanId)
	if err != nil {
		return nil, err
	}
	subscription, giftQuota, err := consumeSubscriptionCodeFn(subscriptionCode, userId, clientIP, "redeem_code")
	if err != nil {
		return nil, err
	}
	logTitle = plan.Title
	logMsg := fmt.Sprintf("通过订阅码开通订阅，套餐: %s，订阅ID: %d", logTitle, subscription.Id)
	message := "订阅开通成功"
	if giftQuota > 0 {
		logMsg = fmt.Sprintf("%s，赠送额度: %s", logMsg, logger.FormatQuota(giftQuota))
		message = fmt.Sprintf("%s，赠送额度已到账", message)
	}
	model.RecordLog(userId, model.LogTypeTopup, logMsg)
	result := &RedeemCodeResult{
		CodeType: RedeemCodeTypeSubscription,
		Action:   RedeemCodeActionCreateSubscription,
		Message:  message,
		Subscription: &RedeemCodeSubscriptionResult{
			SubscriptionId: subscription.Id,
			PlanId:         plan.Id,
			PlanTitle:      plan.Title,
			StartTime:      subscription.StartTime,
			EndTime:        subscription.EndTime,
			Status:         subscription.Status,
			Source:         subscription.Source,
		},
	}
	return result, nil
}

func normalizeRedemptionBenefitType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case model.RedemptionBenefitTypeConcurrencyStack:
		return model.RedemptionBenefitTypeConcurrencyStack
	case model.RedemptionBenefitTypeConcurrencyOverride:
		return model.RedemptionBenefitTypeConcurrencyOverride
	case model.RedemptionBenefitTypeMixed:
		return model.RedemptionBenefitTypeMixed
	case model.RedemptionBenefitTypeProductEntitlement:
		return model.RedemptionBenefitTypeProductEntitlement
	default:
		return model.RedemptionBenefitTypeQuota
	}
}

func redemptionIncludesProductEntitlementBenefit(benefitType string) bool {
	return normalizeRedemptionBenefitType(benefitType) == model.RedemptionBenefitTypeProductEntitlement
}

func redemptionIncludesQuotaBenefit(benefitType string) bool {
	switch normalizeRedemptionBenefitType(benefitType) {
	case model.RedemptionBenefitTypeQuota, model.RedemptionBenefitTypeMixed:
		return true
	default:
		return false
	}
}

func redemptionIncludesConcurrencyBenefit(benefitType string) bool {
	switch normalizeRedemptionBenefitType(benefitType) {
	case model.RedemptionBenefitTypeConcurrencyStack, model.RedemptionBenefitTypeConcurrencyOverride, model.RedemptionBenefitTypeMixed:
		return true
	default:
		return false
	}
}
