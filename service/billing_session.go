package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/desktopgrant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// BillingSession — 统一计费会话
// ---------------------------------------------------------------------------

// 测试 seam：生产路径与直接调用 model 等价，仅供确定性故障注入/调用计数。
var (
	refundRelayPreConsumedTokenForSession  = model.RefundRelayPreConsumedToken
	rebindRelayBillingSettlementForSession = model.RebindRelayBillingSettlementToSubscription
)

// BillingSession 封装单次请求的预扣费/结算/退款生命周期。
// 实现 relaycommon.BillingSettler 接口。
type BillingSession struct {
	relayInfo                  *relaycommon.RelayInfo
	funding                    FundingSource
	preConsumedQuota           int    // 实际预扣额度（信任用户可能为 0）
	tokenConsumed              int    // 令牌额度实际扣减量
	extraReserved              int    // 发送前补充预扣的额度（订阅退款时需要单独回滚）
	trusted                    bool   // 是否命中信任额度旁路
	fundingSettled             bool   // funding.Settle 已成功，资金来源已提交
	settleTargetSet            bool   // settle 的 actualQuota/delta 已冻结，重试不得改变目标
	settleActual               int    // 首次 Settle 使用的实际额度
	settleDelta                int    // 首次 Settle 计算出的资金/令牌差额
	consumeEventID             string // durable wallet consume event ID
	tokenSettled               bool   // 令牌额度调整已成功（或无需调整）
	consumedRecorded           bool   // wallet consumed/affiliate bookkeeping 已成功
	settled                    bool   // Settle 全部完成（资金 + 令牌）
	fundingRefunded            bool   // 资金来源退款已成功
	extraRefunded              bool   // 订阅额外预留退款已成功
	tokenRefunded              bool   // 令牌额度退款已成功（或无需退款）
	refunded                   bool   // 所有必要的 Refund 步骤均已成功
	reserveRollbackPending     bool
	reserveRollbackTarget      int
	reserveRollbackFundingDone bool
	reserveRollbackTokenDone   bool
	relayReleaseGeneration     int64
	mu                         sync.Mutex
}

// Settle 根据实际消耗额度进行结算。
// 资金来源和令牌额度分两步提交：若资金来源已提交但令牌调整失败，
// 保留 fundingSettled=true、settled=false，让后续同一 session 只重试令牌步骤。
func (s *BillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled {
		return nil
	}
	if actualQuota < 0 || actualQuota > common.MaxQuota {
		return fmt.Errorf("billing settle actual quota is outside billing bounds: %d", actualQuota)
	}
	if s.preConsumedQuota < 0 || s.preConsumedQuota > common.MaxQuota {
		return fmt.Errorf("billing pre-consumed quota is outside billing bounds: %d", s.preConsumedQuota)
	}
	if s.settleTargetSet && actualQuota != s.settleActual {
		return fmt.Errorf("billing settle target changed from %d to %d after settlement started", s.settleActual, actualQuota)
	}
	if !s.settleTargetSet {
		s.settleTargetSet = true
		s.settleActual = actualQuota
		s.settleDelta = actualQuota - s.preConsumedQuota
	}
	delta := s.settleDelta
	var consumedErr error
	// 1) 调整资金来源（仅在尚未提交时执行，防止重复调用）。
	// delta==0 时 Wallet/Subscription 的 Settle 是 no-op，但 DesktopFunding
	// 仍必须把 durable charge 从 reserved 推进到 settled，否则收据会卡住。
	if !s.fundingSettled {
		if wallet, ok := s.funding.(*WalletFunding); ok {
			eventID := s.consumeEventID
			if eventID == "" {
				eventID = walletConsumeEventID(wallet.requestId)
			}
			if eventID == "" && s.relayInfo != nil {
				eventID = walletConsumeEventID(s.relayInfo.RequestId)
			}
			if err := wallet.SettleWithConsumed(delta, s.settleActual, eventID); err != nil {
				return err
			}
			s.consumeEventID = eventID
			s.consumedRecorded = true
		} else if subscription, ok := s.funding.(*SubscriptionFunding); ok && subscription.subscriptionId > 0 && subscription.requestId != "" {
			var err error
			hasExtension := false
			if s.relayInfo != nil && strings.TrimSpace(s.relayInfo.RequestId) != "" {
				hasExtension, err = model.HasActiveRelayBillingReservationExtension(s.relayInfo.RequestId, s.preConsumedQuota)
			}
			if err == nil && hasExtension {
				err = model.ApplyRelayBillingFinalSubscriptionDeltaWithReceipt(
					subscription.requestId,
					subscription.userId,
					subscription.subscriptionId,
					s.settleActual-s.preConsumedQuota,
				)
			} else if err == nil {
				err = model.SettleSubscriptionWithReceipt(
					subscription.requestId,
					subscription.userId,
					subscription.subscriptionId,
					int64(s.preConsumedQuota),
					int64(s.settleActual),
				)
			}
			if err != nil {
				return err
			}
			s.consumedRecorded = true
		} else if err := s.funding.Settle(delta); err != nil {
			return err
		}
		s.fundingSettled = true
	}
	// This fallback covers sessions created by older code or a funding
	// implementation that committed before the durable consume receipt was
	// written. It must not block token adjustment; the session remains retryable.
	if !s.consumedRecorded {
		if err := s.recordWalletConsumed(s.settleActual); err != nil {
			consumedErr = err
			userId := 0
			if s.relayInfo != nil {
				userId = s.relayInfo.UserId
			}
			common.SysError(fmt.Sprintf(
				"recordWalletConsumed failed after funding settled (userId=%d, actualQuota=%d): %s",
				userId, s.settleActual, err.Error(),
			))
		} else {
			s.consumedRecorded = true
		}
	}
	// 2) 调整令牌额度。资金已成功时，失败只留下 tokenSettled=false，
	// 下一次 Settle 会跳过资金步骤，避免重复扣款。
	var tokenErr error
	if !s.tokenSettled {
		if err := s.adjustTokenQuota(delta); err != nil {
			tokenErr = err
			userId := 0
			tokenId := 0
			if s.relayInfo != nil {
				userId = s.relayInfo.UserId
				tokenId = s.relayInfo.TokenId
			}
			common.SysError(fmt.Sprintf(
				"CRITICAL: token quota adjust failed after funding settled (userId=%d, tokenId=%d, preConsumed=%d, actualQuota=%d, delta=%d, funding=%s): %s",
				userId, tokenId, s.preConsumedQuota, s.settleActual, delta, s.funding.Source(), err.Error(),
			))
		} else {
			s.tokenSettled = true
		}
	}
	if consumedErr != nil || tokenErr != nil {
		return errors.Join(consumedErr, tokenErr)
	}
	// 3) 更新 relayInfo 上的订阅 PostDelta（用于日志）
	if s.funding.Source() == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta += int64(delta)
	}
	s.settled = true
	return nil
}

func (s *BillingSession) adjustTokenQuota(delta int) error {
	if delta == 0 || s.relayInfo == nil || s.relayInfo.IsPlayground {
		if s.relayInfo == nil || s.relayInfo.IsPlayground || s.relayInfo.TokenId <= 0 {
			return nil
		}
	}
	if s.relayInfo.TokenId > 0 && strings.TrimSpace(s.relayInfo.RequestId) != "" && s.settleTargetSet {
		receiptID := model.RelayBillingSettlementTokenReceiptID(s.relayInfo.RequestId)
		if receiptID == "" {
			return fmt.Errorf("relay token settlement receipt id is empty")
		}
		return model.ApplyTaskTokenDeltaWithReceipt(
			receiptID,
			s.relayInfo.UserId,
			s.relayInfo.TokenId,
			s.relayInfo.TokenKey,
			int64(s.preConsumedQuota),
			int64(s.settleActual),
			delta,
		)
	}
	if delta > 0 {
		return model.DecreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, delta)
	}
	return model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, -delta)
}

func (s *BillingSession) recordWalletConsumed(actualQuota int) error {
	if actualQuota <= 0 || s.funding.Source() != BillingSourceWallet {
		return nil
	}
	wallet, ok := s.funding.(*WalletFunding)
	if !ok {
		return nil
	}
	eventID := s.consumeEventID
	if eventID == "" && s.relayInfo != nil {
		eventID = walletConsumeEventID(s.relayInfo.RequestId)
	}
	return wallet.RecordConsumedWithEvent(actualQuota, eventID)
}

// SetConsumedEventID binds a durable event to a task after its public task ID
// is known. Normal relay requests use the request ID initialized at creation.
func (s *BillingSession) SetConsumedEventID(eventID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consumeEventID = strings.TrimSpace(eventID)
}

func (s *BillingSession) IsConsumedRecorded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.consumedRecorded
}

func (s *BillingSession) IsTokenSettled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokenSettled
}

func (s *BillingSession) ConsumeEventID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.consumeEventID
}

// Refund 退还所有预扣费，幂等安全，同步执行（失败路径优先正确性，不用 fire-and-forget）。
// 顺序：资金来源 → 订阅额外预留 → 令牌；每个步骤成功后单独记账，
// 任一步失败仍尽量继续后续步骤，下一次调用只重试失败步骤。
func (s *BillingSession) Refund(c *gin.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refundLocked(c); err != nil {
		common.SysError("billing session refund incomplete: " + err.Error())
	}
}

// RollbackPreConsume is used when the durable relay reservation cannot be
// written. It is synchronous and returns the first-class error so the caller
// cannot report a successful pre-consume with no recoverable row.
func (s *BillingSession) RollbackPreConsume(c *gin.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refundLocked(c)
}

func (s *BillingSession) refundLocked(c *gin.Context) error {
	if s.settled || s.refunded || s.fundingSettled || (!s.needsRefundLocked() && !s.hasPreparedRelayBillingReleaseLocked()) {
		return nil
	}
	if err := s.beginRelayBillingReleaseLocked(); err != nil {
		return err
	}
	if err := s.rollbackDurableRelayBillingExtensionsLocked(); err != nil {
		return err
	}
	userId := 0
	tokenId := 0
	tokenKey := ""
	isPlayground := false
	tokenConsumed := s.tokenConsumed
	extraReserved := s.extraReserved
	subscriptionId := 0
	funding := s.funding
	if s.relayInfo != nil {
		userId = s.relayInfo.UserId
		tokenId = s.relayInfo.TokenId
		tokenKey = s.relayInfo.TokenKey
		isPlayground = s.relayInfo.IsPlayground
		subscriptionId = s.relayInfo.SubscriptionId
	}

	logger.LogInfo(c, fmt.Sprintf("用户 %d 请求失败, 返还预扣费（token_quota=%s, funding=%s）",
		userId,
		logger.FormatQuota(tokenConsumed),
		funding.Source(),
	))
	var refundErrs []error

	// 1) 退还资金来源
	if !s.fundingRefunded {
		if err := funding.Refund(); err != nil {
			refundErrs = append(refundErrs, fmt.Errorf("funding refund: %w", err))
			common.SysError(fmt.Sprintf(
				"error refunding billing source (userId=%d, tokenId=%d, tokenConsumed=%d, extraReserved=%d, funding=%s): %s",
				userId, tokenId, tokenConsumed, extraReserved, funding.Source(), err.Error(),
			))
		} else {
			s.fundingRefunded = true
		}
	}

	// 2) 退还订阅发送前补充的额外预留
	if !s.extraRefunded {
		if extraReserved <= 0 || funding.Source() != BillingSourceSubscription || subscriptionId <= 0 {
			s.extraRefunded = true
		} else if err := model.PostConsumeUserSubscriptionDelta(subscriptionId, -int64(extraReserved)); err != nil {
			refundErrs = append(refundErrs, fmt.Errorf("subscription extra refund: %w", err))
			common.SysError(fmt.Sprintf(
				"error refunding subscription extra reserved quota (userId=%d, subscriptionId=%d, extraReserved=%d): %s",
				userId, subscriptionId, extraReserved, err.Error(),
			))
		} else {
			s.extraRefunded = true
		}
	}

	// 3) 退还令牌额度（资金侧无论成败都尝试，避免资金已退但 token 卡死）
	if !s.tokenRefunded {
		if tokenConsumed <= 0 || isPlayground {
			s.tokenRefunded = true
		} else {
			var err error
			if s.relayInfo != nil && s.relayInfo.RelayBillingSettlementPrepared && strings.TrimSpace(s.relayInfo.RequestId) != "" {
				// source-aware durable refund：只有对应 debit receipt 存在才退款，
				// debit 查询错误 fail-closed（不得静默回退 legacy receipt 族造成
				// 双重退款窗口），退款成功后把原 debit 标记为 refunded（防 wallet_first
				// rebind 对同一 debit 二次扣减）。session 与 recovery 共用同一 helper，
				// receipt 族一致，至多退款一次。
				err = refundRelayPreConsumedTokenForSession(
					s.relayInfo.RequestId,
					s.funding.Source(),
					userId,
					tokenId,
					tokenKey,
					tokenConsumed,
				)
			} else {
				err = model.IncreaseTokenQuota(tokenId, tokenKey, tokenConsumed)
			}
			if err != nil {
				refundErrs = append(refundErrs, fmt.Errorf("token refund: %w", err))
				common.SysError(fmt.Sprintf(
					"error refunding token quota (userId=%d, tokenId=%d, amount=%d): %s",
					userId, tokenId, tokenConsumed, err.Error(),
				))
			} else {
				s.tokenRefunded = true
			}
		}
	}
	if s.fundingRefunded && s.extraRefunded && s.tokenRefunded {
		if err := s.completeRelayBillingReleaseLocked(); err != nil {
			refundErrs = append(refundErrs, err)
		} else {
			s.refunded = true
		}
	}
	return errors.Join(refundErrs...)
}

func (s *BillingSession) rollbackDurableRelayBillingExtensionsLocked() error {
	if !durableRealtimeReservationEnabled(s) {
		return nil
	}
	rows, err := model.ListRelayBillingReservationExtensionsForRollback(s.relayInfo.RequestId)
	if err != nil {
		return err
	}
	baseQuota := s.preConsumedQuota
	rolledBack := 0
	for i := 0; i < len(rows); i++ {
		row := rows[i]
		if row.Status == model.RelayBillingReservationExtensionReleased {
			continue
		}
		if err := rollbackRelayBillingReservationExtension(context.Background(), row); err != nil {
			return err
		}
		if row.BaseQuota < baseQuota {
			baseQuota = row.BaseQuota
		}
		rolledBack += row.Delta
	}
	if rolledBack > 0 {
		s.preConsumedQuota = baseQuota
		s.tokenConsumed -= rolledBack
		s.extraReserved -= rolledBack
		if s.tokenConsumed < 0 {
			s.tokenConsumed = 0
		}
		if s.extraReserved < 0 {
			s.extraReserved = 0
		}
		if desktop, ok := fundingDesktopSession(s); ok {
			desktop.reservation.Units = int64(baseQuota)
			desktop.reservation.AlreadyDone = false
		}
		s.syncRelayInfo()
	}
	return nil
}

func (s *BillingSession) hasPreparedRelayBillingReleaseLocked() bool {
	return s.relayInfo != nil && s.relayInfo.RelayBillingSettlementPrepared &&
		strings.TrimSpace(s.relayInfo.RequestId) != ""
}

// beginRelayBillingReleaseLocked acquires the durable release intent before
// any external balance or token side effect. A session that already owns a
// releasing generation may renew and retry only that generation; a fresh
// session must defer to the recovery worker instead of racing its side effects.
func (s *BillingSession) beginRelayBillingReleaseLocked() error {
	if !s.hasPreparedRelayBillingReleaseLocked() {
		return nil
	}
	requestID := strings.TrimSpace(s.relayInfo.RequestId)
	releaseUntil := time.Now().Add(relayBillingSettleClaimLease).Unix()
	if s.relayReleaseGeneration > 0 {
		resumed, err := model.ResumeRelayBillingSettlementRelease(requestID, s.relayReleaseGeneration, releaseUntil)
		if err != nil {
			return fmt.Errorf("renew relay billing release: %w", err)
		}
		if !resumed {
			return errors.New("relay billing release is no longer owned by this session")
		}
		return nil
	}
	generation, started, err := model.BeginRelayBillingSettlementRelease(requestID, releaseUntil)
	if err != nil {
		return fmt.Errorf("begin relay billing release: %w", err)
	}
	if !started {
		return errors.New("relay billing release is owned by durable recovery")
	}
	s.relayReleaseGeneration = generation
	return nil
}

func (s *BillingSession) completeRelayBillingReleaseLocked() error {
	if !s.hasPreparedRelayBillingReleaseLocked() {
		return nil
	}
	if s.relayReleaseGeneration <= 0 {
		return errors.New("relay billing release generation is missing")
	}
	released, err := model.CompleteRelayBillingSettlementRelease(
		s.relayInfo.RequestId,
		s.relayReleaseGeneration,
	)
	if err != nil {
		return fmt.Errorf("complete relay billing release: %w", err)
	}
	if !released {
		return errors.New("relay billing release was fenced before completion")
	}
	s.relayReleaseGeneration = 0
	return nil
}

// NeedsRefund 返回是否存在需要退还的预扣状态。
func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needsRefundLocked()
}

func (s *BillingSession) needsRefundLocked() bool {
	if s.settled || s.refunded || s.fundingSettled {
		// fundingSettled 时资金来源已提交结算，不能再退预扣费
		return false
	}
	if s.tokenConsumed > 0 {
		return true
	}
	// 订阅可能在 tokenConsumed=0 时仍预扣了额度
	if sub, ok := s.funding.(*SubscriptionFunding); ok && sub.preConsumed > 0 {
		return true
	}
	// Desktop direct reserves against the operation ledger even when playground
	// tokenConsumed remains 0; do not rely solely on token side effects.
	if desktop, ok := s.funding.(*DesktopFunding); ok {
		if desktop.reservation.Units > 0 && !desktop.reservation.AlreadyDone {
			return true
		}
	}
	if s.relayInfo != nil && s.relayInfo.IsDesktopDirect && s.preConsumedQuota > 0 {
		return true
	}
	return false
}

// GetPreConsumedQuota 返回实际预扣的额度。
func (s *BillingSession) GetPreConsumedQuota() int {
	return s.preConsumedQuota
}

// IsFundingSettled reports whether funding.Settle has committed for this session.
// Used by async task compensation to avoid double-applying funding deltas.
func (s *BillingSession) IsFundingSettled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fundingSettled
}

// IsFullySettled reports whether Settle completed (funding + token path finished).
func (s *BillingSession) IsFullySettled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settled
}

func (s *BillingSession) Reserve(targetQuota int) error {
	return s.reserve(targetQuota, false)
}

// ReserveBeforeSubmit 在发起上游请求前补扣，钱包余额必须覆盖差额。
func (s *BillingSession) ReserveBeforeSubmit(targetQuota int) error {
	return s.reserve(targetQuota, true)
}

func (s *BillingSession) reserve(targetQuota int, requireAvailableQuota bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.reserveRollbackPending {
		return errors.New("billing session has an incomplete reservation rollback")
	}
	if s.settled || s.refunded || s.settleTargetSet || targetQuota <= s.preConsumedQuota {
		return nil
	}
	// LOCAL-ADAPT: upstream 55e2ae54d —— 图片请求的数量补扣必须做余额检查，
	// trusted（钱包信任旁路）不得豁免；本地 reserve() 结构分叉，手工移植该 hunk。
	if s.relayInfo != nil {
		_, imageRequest := s.relayInfo.Request.(*dto.ImageRequest)
		requireAvailableQuota = requireAvailableQuota || imageRequest || s.relayInfo.ImageRequestCount > 0
	}
	if s.trusted && !requireAvailableQuota {
		return nil
	}

	delta := targetQuota - s.preConsumedQuota
	if delta <= 0 {
		return nil
	}
	if durableRealtimeReservationEnabled(s) {
		if err := s.reserveDurableRelayBillingExtension(targetQuota, delta); err != nil {
			return err
		}
		s.preConsumedQuota = targetQuota
		s.tokenConsumed += delta
		s.extraReserved += delta
		s.syncRelayInfo()
		return nil
	}

	// Reserve the token side first.  DesktopFunding is an authoritative
	// operation ledger and deliberately has no "undo partial reserve" API;
	// rolling the token side back keeps a failed extension atomic for every
	// funding implementation.
	if err := s.reserveToken(delta); err != nil {
		return err
	}
	if err := s.reserveFunding(delta); err != nil {
		s.rollbackTokenReserve(delta)
		return err
	}

	s.preConsumedQuota += delta
	s.tokenConsumed += delta
	s.extraReserved += delta
	if requireAvailableQuota {
		s.trusted = false
	}
	s.syncRelayInfo()
	return nil
}

// RollbackReserveTo compensates only the incremental reservation made after
// targetQuota. Each funding/token side uses an idempotent receipt so a failure
// halfway through compensation can be retried without double crediting.
func (s *BillingSession) RollbackReserveTo(targetQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if targetQuota < 0 || targetQuota > common.MaxQuota {
		return fmt.Errorf("billing reservation rollback target is outside bounds: %d", targetQuota)
	}
	if targetQuota >= s.preConsumedQuota {
		return nil
	}
	if s.settled || s.refunded || s.settleTargetSet {
		return errors.New("billing reservation rollback is no longer allowed")
	}
	if s.reserveRollbackPending && s.reserveRollbackTarget != targetQuota {
		return fmt.Errorf("billing reservation rollback target changed from %d to %d", s.reserveRollbackTarget, targetQuota)
	}
	if !s.reserveRollbackPending {
		s.reserveRollbackPending = true
		s.reserveRollbackTarget = targetQuota
		s.reserveRollbackFundingDone = false
		s.reserveRollbackTokenDone = false
	}
	delta := s.preConsumedQuota - targetQuota
	var rollbackErrs []error
	if !s.reserveRollbackFundingDone {
		if err := s.rollbackReserveFunding(delta, targetQuota); err != nil {
			rollbackErrs = append(rollbackErrs, fmt.Errorf("funding reservation rollback: %w", err))
		} else {
			s.reserveRollbackFundingDone = true
		}
	}
	if !s.reserveRollbackTokenDone {
		if err := s.rollbackReserveToken(delta, targetQuota); err != nil {
			rollbackErrs = append(rollbackErrs, fmt.Errorf("token reservation rollback: %w", err))
		} else {
			s.reserveRollbackTokenDone = true
		}
	}
	if len(rollbackErrs) > 0 {
		return errors.Join(rollbackErrs...)
	}
	s.preConsumedQuota = targetQuota
	s.tokenConsumed -= delta
	if s.tokenConsumed < 0 {
		s.tokenConsumed = 0
	}
	s.extraReserved -= delta
	if s.extraReserved < 0 {
		s.extraReserved = 0
	}
	s.reserveRollbackPending = false
	s.reserveRollbackTarget = 0
	s.reserveRollbackFundingDone = false
	s.reserveRollbackTokenDone = false
	s.syncRelayInfo()
	return nil
}

func (s *BillingSession) rollbackReserveFunding(delta, targetQuota int) error {
	if delta <= 0 || s.funding == nil {
		return nil
	}
	requestID := ""
	userID := 0
	if s.relayInfo != nil {
		requestID = strings.TrimSpace(s.relayInfo.RequestId)
		userID = s.relayInfo.UserId
	}
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if requestID == "" {
			if err := model.IncreaseUserQuota(funding.userId, delta, false); err != nil {
				return err
			}
		} else if err := model.IdempotentIncreaseUserQuota(
			model.RelayBillingSettlementReservationRollbackReceiptID(requestID, targetQuota),
			userID,
			delta,
		); err != nil {
			return err
		}
		funding.consumed -= delta
		if funding.consumed < 0 {
			funding.consumed = 0
		}
		return nil
	case *SubscriptionFunding:
		if funding.subscriptionId <= 0 {
			return errors.New("subscription reservation rollback id is missing")
		}
		if requestID == "" {
			return model.PostConsumeUserSubscriptionDelta(funding.subscriptionId, -int64(delta))
		}
		return model.RollbackSubscriptionReservationDelta(
			model.RelayBillingSettlementReservationRollbackReceiptID(requestID, targetQuota),
			userID,
			funding.subscriptionId,
			int64(delta),
		)
	case *DesktopFunding:
		return funding.RollbackAdditional(delta)
	default:
		return fmt.Errorf("unsupported funding source for reservation rollback: %s", s.funding.Source())
	}
}

func (s *BillingSession) rollbackReserveToken(delta, targetQuota int) error {
	if delta <= 0 || s.relayInfo == nil || s.relayInfo.IsPlayground || s.relayInfo.TokenId <= 0 {
		return nil
	}
	requestID := strings.TrimSpace(s.relayInfo.RequestId)
	if requestID == "" {
		return model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, delta)
	}
	return model.ApplyTaskTokenDeltaWithReceipt(
		model.RelayBillingSettlementReservationRollbackTokenReceiptID(requestID, targetQuota),
		s.relayInfo.UserId,
		s.relayInfo.TokenId,
		s.relayInfo.TokenKey,
		int64(delta),
		0,
		-delta,
	)
}

// ---------------------------------------------------------------------------
// PreConsume — 统一预扣费入口（含信任额度旁路）
// ---------------------------------------------------------------------------

// preConsume 执行预扣费：信任检查 -> 令牌预扣 -> 资金来源预扣。
// 任一步骤失败时原子回滚已完成的步骤。
func (s *BillingSession) preConsume(c *gin.Context, quota int) *types.NewAPIError {
	effectiveQuota := quota

	// ---- 信任额度旁路 ----
	if s.shouldTrust(c) {
		s.trusted = true
		effectiveQuota = 0
		logger.LogInfo(c, fmt.Sprintf("用户 %d 额度充足, 信任且不需要预扣费 (funding=%s)", s.relayInfo.UserId, s.funding.Source()))
	} else if effectiveQuota > 0 {
		logger.LogInfo(c, fmt.Sprintf("用户 %d 需要预扣费 %s (funding=%s)", s.relayInfo.UserId, logger.FormatQuota(effectiveQuota), s.funding.Source()))
	}

	// ---- 1) 预扣令牌额度 ----
	if effectiveQuota > 0 {
		if err := s.applyInitialTokenPreConsume(effectiveQuota); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		s.tokenConsumed = effectiveQuota
	}

	// ---- 2) 预扣资金来源 ----
	if err := s.funding.PreConsume(effectiveQuota); err != nil {
		// 预扣费失败，回滚令牌额度。token 退款失败必须 fail-closed：
		//   - token 预扣仍在账（durable debit receipt 保持 settled），不允许继续
		//     进入 wallet_first 订阅回退/rebind（订阅会再次预扣 token 形成双扣）；
		//   - 不允许把 tokenConsumed 当作已归还而直接清零；
		//   - durable settlement 行与 token receipt 保留，recovery worker 或
		//     下一次同 session 重试可以继续完成退款；
		//   - 返回明确的系统错误，绝不返回会触发 wallet_first fallback 的
		//     ErrorCodeInsufficientUserQuota。
		var rollbackErr error
		if s.tokenConsumed > 0 && !s.relayInfo.IsPlayground {
			if s.relayInfo.RelayBillingSettlementPrepared && strings.TrimSpace(s.relayInfo.RequestId) != "" {
				rollbackErr = refundRelayPreConsumedTokenForSession(
					s.relayInfo.RequestId,
					s.funding.Source(),
					s.relayInfo.UserId,
					s.relayInfo.TokenId,
					s.relayInfo.TokenKey,
					s.tokenConsumed,
				)
			} else {
				rollbackErr = model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, s.tokenConsumed)
			}
		}
		if rollbackErr != nil {
			common.SysLog(fmt.Sprintf("CRITICAL: token pre-consume rollback failed, billing stays fail-closed (userId=%d, tokenId=%d, amount=%d, fundingErr=%s): %s",
				s.relayInfo.UserId, s.relayInfo.TokenId, s.tokenConsumed, err.Error(), rollbackErr.Error()))
			return types.NewError(fmt.Errorf("token pre-consume rollback failed: %w", rollbackErr), types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		s.tokenConsumed = 0
		var desktopErr *desktopgrant.Error
		if errors.As(err, &desktopErr) {
			return desktopFundingAPIError(desktopErr)
		}
		if errors.Is(err, model.ErrNoActiveSubscription) || errors.Is(err, model.ErrSubscriptionQuotaInsufficient) {
			return types.NewErrorWithStatusCode(fmt.Errorf("订阅额度不足或未配置订阅: %s", err.Error()), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if errors.Is(err, model.ErrUserQuotaInsufficient) {
			// wallet 预扣被 DB 权威拒绝（余额不足/用户不存在）：映射为 403 +
			// skip-retry + no-record-error-log，与历史预读 gate 的错误语义一致，
			// 并恢复 wallet_first 的订阅回退（newBillingSession 只认
			// ErrorCodeInsufficientUserQuota）。竞态败者不再被当作系统故障(500)。
			return types.NewErrorWithStatusCode(fmt.Errorf("用户额度不足: %s", err.Error()), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if errors.Is(err, model.ErrRelayBillingSourceClaimLost) {
			// 资金来源 claim 已输（rebind/释放/他方 debit 获胜）：fail-closed 403，
			// 不得重试，不得再扣费。
			return types.NewErrorWithStatusCode(fmt.Errorf("资金源已被占用: %s", err.Error()), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}

	s.preConsumedQuota = effectiveQuota

	// ---- 同步 RelayInfo 兼容字段 ----
	s.syncRelayInfo()

	return nil
}

func (s *BillingSession) reserveFunding(delta int) error {
	switch funding := s.funding.(type) {
	case *DesktopFunding:
		if err := funding.ReserveAdditional(delta); err != nil {
			var desktopErr *desktopgrant.Error
			if errors.As(err, &desktopErr) {
				return desktopFundingAPIError(desktopErr)
			}
			return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		return nil
	case *WalletFunding:
		// LOCAL-ADAPT: 恢复上游 reserveFunding 的 requireAvailableQuota 语义 ——
		// 图片数量等提交前预留必须原子扣减(不得允许钱包欠费),余额不足映射为
		// 403 InsufficientUserQuota(与初始预扣 preConsume 的映射一致),而不是把
		// 客户可见的"余额不足"当作系统故障 update_data_error(500)。
		reserved, err := model.TryReserveUserQuota(funding.userId, delta)
		if err != nil {
			return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		if !reserved {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("用户额度不足: %s", model.ErrUserQuotaInsufficient.Error()),
				types.ErrorCodeInsufficientUserQuota,
				http.StatusForbidden,
				types.ErrOptionWithSkipRetry(),
				types.ErrOptionWithNoRecordErrorLog(),
			)
		}
		funding.consumed += delta
		return nil
	case *SubscriptionFunding:
		if err := model.PostConsumeUserSubscriptionDelta(funding.subscriptionId, int64(delta)); err != nil {
			return types.NewErrorWithStatusCode(
				fmt.Errorf("订阅额度不足或未配置订阅: %s", err.Error()),
				types.ErrorCodeInsufficientUserQuota,
				http.StatusForbidden,
				types.ErrOptionWithSkipRetry(),
				types.ErrOptionWithNoRecordErrorLog(),
			)
		}
		return nil
	default:
		return types.NewError(fmt.Errorf("unsupported funding source: %s", s.funding.Source()), types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
}

func desktopFundingAPIError(err *desktopgrant.Error) *types.NewAPIError {
	if err == nil {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("desktop funding failed"), types.ErrorCodeUpdateDataError,
			http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry(),
		)
	}
	code := types.ErrorCodeUpdateDataError
	status := err.StatusCode
	switch err.Code {
	case desktopgrant.ErrQuotaExceeded.Code:
		code = types.ErrorCodeInsufficientUserQuota
		status = http.StatusTooManyRequests
	case desktopgrant.ErrIdempotencyConflict.Code:
		code = types.ErrorCodeInvalidRequest
		status = http.StatusConflict
	case desktopgrant.ErrRevokedGrant.Code, desktopgrant.ErrExpiredGrant.Code,
		desktopgrant.ErrDeviceMismatch.Code:
		code = types.ErrorCodeAccessDenied
		if status == 0 {
			status = http.StatusForbidden
		}
	}
	if status == 0 {
		status = http.StatusServiceUnavailable
	}
	message := strings.TrimSpace(err.Message)
	if message == "" {
		message = "桌面 AI 资金校验失败。"
	}
	return types.NewErrorWithStatusCode(errors.New(message), code, status, types.ErrOptionWithSkipRetry())
}

func (s *BillingSession) rollbackTokenReserve(delta int) {
	if delta <= 0 || s.relayInfo.IsPlayground {
		return
	}
	if err := model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, delta); err != nil {
		common.SysLog("error rolling back token quota reserve: " + err.Error())
	}
}

func (s *BillingSession) applyInitialTokenPreConsume(amount int) error {
	if amount <= 0 || s.relayInfo == nil || s.relayInfo.IsPlayground {
		return nil
	}
	requestID := strings.TrimSpace(s.relayInfo.RequestId)
	if s.relayInfo.RelayBillingSettlementPrepared && requestID != "" {
		return model.ApplyTaskTokenDeltaWithReceipt(
			model.RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, s.funding.Source()),
			s.relayInfo.UserId,
			s.relayInfo.TokenId,
			s.relayInfo.TokenKey,
			0,
			int64(amount),
			amount,
		)
	}
	return PreConsumeTokenQuota(s.relayInfo, amount)
}

func (s *BillingSession) rollbackFundingReserve(delta int) {
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if err := model.IncreaseUserQuota(funding.userId, delta, false); err != nil {
			common.SysLog("error rolling back wallet funding reserve: " + err.Error())
		} else {
			funding.consumed -= delta
		}
	case *SubscriptionFunding:
		if err := model.PostConsumeUserSubscriptionDelta(funding.subscriptionId, -int64(delta)); err != nil {
			common.SysLog("error rolling back subscription funding reserve: " + err.Error())
		}
	}
}

func (s *BillingSession) reserveToken(delta int) error {
	if delta <= 0 || s.relayInfo.IsPlayground {
		return nil
	}
	if err := PreConsumeTokenQuota(s.relayInfo, delta); err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return nil
}

// shouldTrust 统一信任额度检查，适用于钱包和订阅。
func (s *BillingSession) shouldTrust(c *gin.Context) bool {
	// Desktop grants must always reserve against NewAPI's authoritative ledger;
	// a local or cached quota snapshot can never activate the trust bypass.
	if s.relayInfo.IsDesktopDirect {
		return false
	}
	// 异步任务（ForcePreConsume=true）必须预扣全额，不允许信任旁路
	if s.relayInfo.ForcePreConsume {
		return false
	}

	// LOCAL-ADAPT: 信任门槛读可配置项 TrustQuotaUSD，USD→quota 直接乘
	// common.QuotaPerUnit 并保持 float 比较（与上游语义一致，修复双源断连：
	// 原先 common.GetTrustQuota() 硬编码导致管理员改 trust_quota_usd 不生效）。
	// 保留 float 比较是为了避免 common.QuotaFromFloat（int(value)）把 USD 当
	// quota 换算的错误，以及 int32 饱和/截断带来的边界差。0/NaN/±Inf 表示禁用。
	trustQuota := operation_setting.GetQuotaSetting().TrustQuotaUSD * common.QuotaPerUnit
	if trustQuota <= 0 || math.IsNaN(trustQuota) || math.IsInf(trustQuota, 0) {
		return false
	}

	// 检查令牌是否充足
	tokenTrusted := s.relayInfo.TokenUnlimited
	if !tokenTrusted {
		tokenQuota := c.GetInt("token_quota")
		tokenTrusted = float64(tokenQuota) > trustQuota
	}
	if !tokenTrusted {
		return false
	}

	switch s.funding.Source() {
	case BillingSourceWallet:
		return float64(s.relayInfo.UserQuota) > trustQuota
	case BillingSourceSubscription:
		// 订阅不能启用信任旁路。原因：
		// 1. PreConsumeUserSubscription 要求 amount>0 来创建预扣记录并锁定订阅
		// 2. SubscriptionFunding.PreConsume 忽略参数，始终用 s.amount 预扣
		// 3. 若信任旁路将 effectiveQuota 设为 0，会导致 preConsumedQuota 与实际订阅预扣不一致
		return false
	default:
		return false
	}
}

// syncRelayInfo 将 BillingSession 的状态同步到 RelayInfo 的兼容字段上。
func (s *BillingSession) syncRelayInfo() {
	info := s.relayInfo
	info.FinalPreConsumedQuota = s.preConsumedQuota
	info.BillingSource = s.funding.Source()

	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		info.SubscriptionId = sub.subscriptionId
		info.SubscriptionPreConsumed = sub.preConsumed + int64(s.extraReserved)
		info.SubscriptionPostDelta = 0
		info.SubscriptionAmountTotal = sub.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter + int64(s.extraReserved)
		info.SubscriptionPlanId = sub.PlanId
		info.SubscriptionPlanTitle = sub.PlanTitle
	} else {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
	}
}

// ---------------------------------------------------------------------------
// NewBillingSession 工厂 — 根据计费偏好创建会话并处理回退
// ---------------------------------------------------------------------------

type billingSessionPrepare func(session *BillingSession, plannedQuota int) *types.NewAPIError

// NewBillingSession 根据用户计费偏好创建 BillingSession，处理 subscription_first / wallet_first 的回退。
// Direct callers retain the historical behavior; durable relay callers use the
// internal hook to persist their intent before any quota side effect.
func NewBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int) (*BillingSession, *types.NewAPIError) {
	return newBillingSession(c, relayInfo, preConsumedQuota, nil)
}

func newBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int, prepare billingSessionPrepare) (*BillingSession, *types.NewAPIError) {
	if relayInfo == nil {
		return nil, types.NewError(fmt.Errorf("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	if relayInfo.IsDesktopDirect {
		if strings.TrimSpace(relayInfo.DesktopGrantJTI) == "" || strings.TrimSpace(relayInfo.DesktopOperationID) == "" || strings.TrimSpace(relayInfo.DesktopDeviceID) == "" || strings.TrimSpace(relayInfo.DesktopInstallationID) == "" || strings.TrimSpace(relayInfo.DesktopClientType) == "" || relayInfo.UserId <= 0 {
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("desktop grant billing context is incomplete"),
				types.ErrorCodeInvalidRequest, http.StatusBadRequest,
				types.ErrOptionWithSkipRetry(),
			)
		}
		session := &BillingSession{
			relayInfo: relayInfo,
			funding: NewDesktopFunding(
				relayInfo.UserId,
				relayInfo.DesktopGrantJTI,
				relayInfo.DesktopOperationID,
				relayInfo.DesktopDeviceID,
				relayInfo.DesktopInstallationID,
				relayInfo.DesktopClientType,
			),
		}
		if prepare != nil {
			if apiErr := prepare(session, preConsumedQuota); apiErr != nil {
				return nil, apiErr
			}
		}
		if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	pref := common.NormalizeBillingPreference(relayInfo.UserSetting.BillingPreference)

	// 钱包路径需要先检查用户额度
	tryWallet := func() (*BillingSession, *types.NewAPIError) {
		// 预读改为 fromDB=true（DB 权威）：仅用于 relayInfo.UserQuota 展示与信任
		// 旁路决策，杜绝异步 cache 虚高触发 trust；余额的最终裁决由 DB-first 的
		// TryReserveUserQuota 条件更新给出——竞态败者在 preConsume 的错误映射中
		// 归一为 403 InsufficientUserQuota，不再是 500。
		// 预读仍在 DB 已确认不足时提前拒绝：durable 场景下绝不为注定失败的 wallet
		// 尝试落 durable reservation 行，否则 wallet_first 的订阅回退会因同一 event
		// 已被 wallet payload 绑定而冲突（CreateRelayBillingSettlement 拒绝不同
		// billing source 的 replay），回退变成 500。
		userQuota, err := model.GetUserQuota(relayInfo.UserId, true)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if userQuota <= 0 {
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("用户额度不足, 剩余额度: %s", logger.FormatQuota(userQuota)),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if userQuota-preConsumedQuota < 0 {
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("预扣费额度失败, 用户剩余额度: %s, 需要预扣费额度: %s", logger.FormatQuota(userQuota), logger.FormatQuota(preConsumedQuota)),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		relayInfo.UserQuota = userQuota

		session := &BillingSession{
			relayInfo:      relayInfo,
			funding:        &WalletFunding{userId: relayInfo.UserId, requestId: relayInfo.RequestId, durable: prepare != nil && CanUseRelayBillingSettlement(relayInfo)},
			consumeEventID: walletConsumeEventID(relayInfo.RequestId),
		}
		if prepare != nil {
			if apiErr := prepare(session, preConsumedQuota); apiErr != nil {
				return nil, apiErr
			}
		}
		if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	trySubscription := func() (*BillingSession, *types.NewAPIError) {
		subConsume := int64(preConsumedQuota)
		if subConsume <= 0 {
			subConsume = 1
		}
		session := &BillingSession{
			relayInfo: relayInfo,
			funding: &SubscriptionFunding{
				requestId: relayInfo.RequestId,
				userId:    relayInfo.UserId,
				modelName: relayInfo.OriginModelName,
				amount:    subConsume,
			},
		}
		// 必须传 subConsume 而非 preConsumedQuota，保证 SubscriptionFunding.amount、
		// preConsume 参数和 FinalPreConsumedQuota 三者一致，避免订阅多扣费。
		if prepare != nil {
			if apiErr := prepare(session, int(subConsume)); apiErr != nil {
				return nil, apiErr
			}
		}
		if apiErr := session.preConsume(c, int(subConsume)); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	switch pref {
	case "subscription_only":
		return trySubscription()
	case "wallet_only":
		return tryWallet()
	case "wallet_first":
		session, err := tryWallet()
		if err != nil {
			if err.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				// durable wallet 预扣失败：wallet debit receipt 不存在（条件预扣
				// 失败事务整体回滚），若同一 event 的 wallet reservation 仍处于
				// 可重绑状态（无 wallet debit receipt、无已提交副作用），安全重绑
				// 为 subscription 后回退到订阅；否则保持 403（reservation 由
				// recovery worker 无副作用地释放，或 wallet 预扣已真实发生）。
				if relayInfo.RelayBillingSettlementPrepared && CanUseRelayBillingSettlement(relayInfo) {
					hasSub, subErr := model.HasActiveUserSubscription(relayInfo.UserId)
					if subErr != nil {
						return nil, types.NewError(subErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
					}
					if hasSub {
						rebound, rebindErr := rebindRelayBillingSettlementForSession(
							relayInfo.RequestId, relayInfo.UserId, relayInfo.TokenId, preConsumedQuota)
						if rebindErr != nil {
							return nil, types.NewErrorWithStatusCode(rebindErr, types.ErrorCodeUpdateDataError, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
						}
						if rebound {
							return trySubscription()
						}
					}
					return nil, err
				}
				// 非 durable 或无 prepared 行：保持历史回退语义（订阅回退不会
				// 撞 payload 冲突，因为没有 durable 行绑定 wallet payload）。
				return trySubscription()
			}
			return nil, err
		}
		return session, nil
	case "subscription_first":
		fallthrough
	default:
		hasSub, subCheckErr := model.HasActiveUserSubscription(relayInfo.UserId)
		if subCheckErr != nil {
			return nil, types.NewError(subCheckErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !hasSub {
			return tryWallet()
		}
		session, apiErr := trySubscription()
		if apiErr != nil {
			if apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
				// 仅当用户的活跃订阅允许钱包回退时才回退到钱包，否则返回订阅额度不足错误
				allowOverflow, overflowErr := model.UserActiveSubscriptionsAllowWalletOverflow(relayInfo.UserId)
				if overflowErr != nil {
					return nil, types.NewError(overflowErr, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
				}
				if allowOverflow {
					return tryWallet()
				}
				return nil, apiErr
			}
			return nil, apiErr
		}
		return session, nil
	}
}
