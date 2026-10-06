package service

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖 P1-A 收口契约：
//   - preConsume 的 token 回滚失败必须 fail-closed：不进入 wallet_first 订阅回退、
//     不调用 RebindRelayBillingSettlementToSubscription、不把 tokenConsumed 清零、
//     保留可恢复的 durable settlement / token receipt，且绝不返回会触发 fallback
//     的 ErrorCodeInsufficientUserQuota；
//   - session refund 与 recovery 共用 source-aware helper，token 至多退款一次。

// TestPreConsumeBillingTokenRollbackFailureBlocksWalletFirstFallback（P1-A 测试 A1）
// wallet-first + durable settlement 已准备 + wallet 族 token debit 已提交 + 资金
// 预扣失败（settlement 行活跃 claim → claim-lost）+ 强制 token 退款失败：
//   - PreConsumeBilling 返回系统错误（UpdateDataError），绝不是 InsufficientUserQuota；
//   - rebind 不被调用；settlement 保持 wallet/pending 可恢复；
//   - wallet token debit receipt 保持 settled（可被 recovery 识别）；
//   - 无订阅副作用（无 subscription 族 token debit）；
//   - 不产生第二次 token 扣减；
//   - 故障恢复后同一 refund helper 幂等完成退款。
func TestPreConsumeBillingTokenRollbackFailureBlocksWalletFirstFallback(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.WalletRefundRecord{}))
	seedUser(t, 7201, 1000)
	seedToken(t, 7201, 7201, "rollback-fail-token", 1000)

	const requestID = "wf-rollback-fail"
	now := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.RelayBillingSettlement{
		EventID:         model.RelayBillingSettlementEventID(requestID),
		RequestID:       requestID,
		UserID:          7201,
		TokenID:         7201,
		ChannelID:       1401,
		BillingSource:   BillingSourceWallet,
		PreConsumed:     100,
		PreConsumeState: model.RelayBillingPreConsumePending,
		TargetState:     model.RelayBillingTargetReserved,
		Status:          model.RelayBillingSettlementPending,
		ClaimUntil:      now + 3600,
		NextAt:          now + 3600,
		CreatedAt:       now,
		UpdatedAt:       now,
	}).Error)

	// 确定性故障注入：token 退款失败 + rebind 调用计数。
	originalRefund := refundRelayPreConsumedTokenForSession
	refundRelayPreConsumedTokenForSession = func(requestID, source string, userID, tokenID int, tokenKey string, amount int) error {
		return errors.New("injected token refund failure")
	}
	t.Cleanup(func() { refundRelayPreConsumedTokenForSession = originalRefund })
	rebindCalls := 0
	originalRebind := rebindRelayBillingSettlementForSession
	rebindRelayBillingSettlementForSession = func(requestID string, userID, tokenID, preConsumed int) (bool, error) {
		rebindCalls++
		return originalRebind(requestID, userID, tokenID, preConsumed)
	}
	t.Cleanup(func() { rebindRelayBillingSettlementForSession = originalRebind })

	info := walletFundingPreConsumeRelayInfo(7201, 7201, requestID, "wallet_first")
	info.Billing = &BillingSession{relayInfo: info}
	apiErr := PreConsumeBilling(newBillingSessionTestContext(), 100, info)
	require.Error(t, apiErr)
	assert.Equal(t, types.ErrorCodeUpdateDataError, apiErr.GetErrorCode(),
		"token 退款失败必须 fail-closed 为系统错误，不得返回触发 wallet_first fallback 的 InsufficientUserQuota")
	assert.NotEqual(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
	assert.Zero(t, rebindCalls, "token 退款失败时不得调用 rebind")

	// settlement 保持 wallet + pending（可恢复），未被重绑。
	row := settlementRowByRequestID(t, requestID)
	assert.Equal(t, BillingSourceWallet, row.BillingSource)
	assert.Equal(t, model.RelayBillingPreConsumePending, row.PreConsumeState)
	assert.Equal(t, model.RelayBillingTargetReserved, row.TargetState)

	// wallet 族 token debit 保持 settled（recovery 可识别），token 余额未归还。
	var debit model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("request_id = ?",
		model.RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, BillingSourceWallet)).
		First(&debit).Error)
	assert.Equal(t, "settled", debit.Status)
	var token model.Token
	require.NoError(t, model.DB.First(&token, 7201).Error)
	assert.EqualValues(t, 900, token.RemainQuota, "退款失败时 token 余额不得被当作已归还")
	assert.EqualValues(t, 100, token.UsedQuota)

	// 无订阅副作用：无 subscription 族 token debit、无任何 user_subscription 预扣。
	var subDebitCount int64
	require.NoError(t, model.DB.Model(&model.SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", model.RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, BillingSourceSubscription)).
		Count(&subDebitCount).Error)
	assert.Zero(t, subDebitCount, "不得产生 subscription 族 token debit receipt")
	var subPreConsumeCount int64
	require.NoError(t, model.DB.Model(&model.SubscriptionPreConsumeRecord{}).
		Where("user_subscription_id > ?", 0).Count(&subPreConsumeCount).Error)
	assert.Zero(t, subPreConsumeCount, "不得产生任何订阅预扣记录")
	assertUserQuota(t, 7201, 1000, "wallet 预扣 claim-lost 未扣款")

	// 故障恢复后（recovery worker 视角）同一 helper 幂等完成退款。
	refundRelayPreConsumedTokenForSession = originalRefund
	require.NoError(t, model.RefundRelayPreConsumedToken(requestID, BillingSourceWallet, 7201, 7201, "wallet-preconsume-token", 100))
	require.NoError(t, model.DB.First(&token, 7201).Error)
	assert.EqualValues(t, 1000, token.RemainQuota, "恢复后退款必须恰好一次")
	assert.Zero(t, token.UsedQuota)
	require.NoError(t, model.DB.Where("request_id = ?",
		model.RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, BillingSourceWallet)).
		First(&debit).Error)
	assert.Equal(t, "refunded", debit.Status)
}

// LOCAL-ADAPT: 以下 helpers 与 backup 分支 billing_wallet_preconsume_test.go 同源，
// 随本测试一并取回（基线未恢复该测试文件）。

// walletFundingPreConsumeRelayInfo builds a wallet-first pre-consume RelayInfo.
func walletFundingPreConsumeRelayInfo(userID, tokenID int, requestID string, pref string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RequestId:   requestID,
		UserId:      userID,
		TokenId:     tokenID,
		TokenKey:    "wallet-preconsume-token",
		UserSetting: kitdto.UserSetting{BillingPreference: pref},
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1401},
	}
}

func assertUserQuota(t *testing.T, userID int, want int, msgAndArgs ...interface{}) {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.First(&user, userID).Error)
	assert.Equal(t, want, user.Quota, msgAndArgs...)
}

func settlementRowByRequestID(t *testing.T, requestID string) *model.RelayBillingSettlement {
	t.Helper()
	var row model.RelayBillingSettlement
	require.NoError(t, model.DB.Where("request_id = ?", requestID).First(&row).Error)
	return &row
}
