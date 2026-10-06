package service

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRedeemUnifiedCode_ConcurrencySnapshotFailureStillReturnsSuccess(t *testing.T) {
	originFind := findSubscriptionCodeByCodeFn
	originGetSubscriptionPlanById := getSubscriptionPlanByIdFn
	originConsumeSubscriptionCode := consumeSubscriptionCodeFn
	originRedeem := redeemWithDetailFn
	originSnapshot := getUserConcurrencySnapshotFn
	t.Cleanup(func() {
		findSubscriptionCodeByCodeFn = originFind
		getSubscriptionPlanByIdFn = originGetSubscriptionPlanById
		consumeSubscriptionCodeFn = originConsumeSubscriptionCode
		redeemWithDetailFn = originRedeem
		getUserConcurrencySnapshotFn = originSnapshot
	})

	findSubscriptionCodeByCodeFn = func(string) (*model.SubscriptionCode, error) {
		return nil, gorm.ErrRecordNotFound
	}
	redeemWithDetailFn = func(string, int) (int, *model.Redemption, error) {
		return 0, &model.Redemption{
			BenefitType:      model.RedemptionBenefitTypeConcurrencyStack,
			ConcurrencyMode:  model.ConcurrencyGrantModeStack,
			ConcurrencyValue: 4,
			BenefitExpiresAt: 1893456000,
		}, nil
	}
	getUserConcurrencySnapshotFn = func(int) (*UserConcurrencySnapshot, error) {
		return nil, errors.New("snapshot query timeout")
	}

	result, err := RedeemUnifiedCode(1001, "  test-code  ", "127.0.0.1")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, RedeemCodeActionGrantConcurrency, result.Action)
	require.Contains(t, result.Message, "并发快照暂不可用")
	require.Contains(t, result.Message, "并发权益已生效")
	require.NotNil(t, result.Concurrency)
	require.Equal(t, model.ConcurrencyGrantModeStack, result.Concurrency.Mode)
	require.Equal(t, 4, result.Concurrency.Value)
	require.Equal(t, int64(1893456000), result.Concurrency.ExpiresAt)
}

func TestRedeemUnifiedCode_ConcurrencySnapshotSuccessKeepsConcurrencyData(t *testing.T) {
	originFind := findSubscriptionCodeByCodeFn
	originGetSubscriptionPlanById := getSubscriptionPlanByIdFn
	originConsumeSubscriptionCode := consumeSubscriptionCodeFn
	originRedeem := redeemWithDetailFn
	originSnapshot := getUserConcurrencySnapshotFn
	t.Cleanup(func() {
		findSubscriptionCodeByCodeFn = originFind
		getSubscriptionPlanByIdFn = originGetSubscriptionPlanById
		consumeSubscriptionCodeFn = originConsumeSubscriptionCode
		redeemWithDetailFn = originRedeem
		getUserConcurrencySnapshotFn = originSnapshot
	})

	override := 9
	findSubscriptionCodeByCodeFn = func(string) (*model.SubscriptionCode, error) {
		return nil, gorm.ErrRecordNotFound
	}
	redeemWithDetailFn = func(string, int) (int, *model.Redemption, error) {
		return 1200, &model.Redemption{
			BenefitType:      model.RedemptionBenefitTypeMixed,
			ConcurrencyMode:  model.ConcurrencyGrantModeOverride,
			ConcurrencyValue: 6,
			BenefitExpiresAt: 1999999999,
		}, nil
	}
	getUserConcurrencySnapshotFn = func(int) (*UserConcurrencySnapshot, error) {
		return &UserConcurrencySnapshot{
			UserId:            1002,
			GlobalDefault:     3,
			UserOverride:      &override,
			CodeStackTotal:    2,
			CodeOverrideValue: 6,
			EffectiveLimit:    11,
		}, nil
	}

	result, err := RedeemUnifiedCode(1002, "MIXED-CODE", "127.0.0.1")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, RedeemCodeActionQuotaAndConcurrency, result.Action)
	require.Equal(t, "兑换成功，额度和并发权益已生效", result.Message)
	require.Equal(t, 1200, result.Quota)
	require.NotNil(t, result.Concurrency)
	require.Equal(t, model.ConcurrencyGrantModeOverride, result.Concurrency.Mode)
	require.Equal(t, 6, result.Concurrency.Value)
	require.Equal(t, 11, result.Concurrency.EffectiveLimit)
	require.Equal(t, 3, result.Concurrency.GlobalDefault)
	require.NotNil(t, result.Concurrency.UserOverride)
	require.Equal(t, 9, *result.Concurrency.UserOverride)
	require.Equal(t, 2, result.Concurrency.CodeStackTotal)
	require.Equal(t, 6, result.Concurrency.CodeOverrideValue)
}

func TestRedeemUnifiedCode_SubscriptionGiftQuotaMessage(t *testing.T) {
	originFind := findSubscriptionCodeByCodeFn
	originGetSubscriptionPlanById := getSubscriptionPlanByIdFn
	originConsumeSubscriptionCode := consumeSubscriptionCodeFn
	t.Cleanup(func() {
		findSubscriptionCodeByCodeFn = originFind
		getSubscriptionPlanByIdFn = originGetSubscriptionPlanById
		consumeSubscriptionCodeFn = originConsumeSubscriptionCode
	})

	findSubscriptionCodeByCodeFn = func(string) (*model.SubscriptionCode, error) {
		return &model.SubscriptionCode{
			Id:     1,
			Code:   "SUB-GIFT",
			PlanId: 10,
		}, nil
	}
	getSubscriptionPlanByIdFn = func(int) (*model.SubscriptionPlan, error) {
		return &model.SubscriptionPlan{
			Id:           10,
			Title:        "创作者版",
			UpgradeGroup: "domestic",
		}, nil
	}
	consumeSubscriptionCodeFn = func(*model.SubscriptionCode, int, string, string) (*model.UserSubscription, int, error) {
		return &model.UserSubscription{
			Id:        99,
			PlanId:    10,
			StartTime: 100,
			EndTime:   200,
			Status:    "active",
			Source:    "code",
		}, 12500000, nil
	}

	result, err := RedeemUnifiedCode(1003, "SUB-GIFT", "127.0.0.1")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, RedeemCodeTypeSubscription, result.CodeType)
	require.Equal(t, RedeemCodeActionCreateSubscription, result.Action)
	require.Contains(t, result.Message, "赠送额度已到账")
	require.NotNil(t, result.Subscription)
	require.Equal(t, 99, result.Subscription.SubscriptionId)
}
