package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/desktopgrant"
	"github.com/QuantumNous/new-api/model"
)

// ---------------------------------------------------------------------------
// FundingSource — 资金来源接口（钱包 or 订阅）
// ---------------------------------------------------------------------------

// FundingSource 抽象了预扣费的资金来源。
type FundingSource interface {
	// Source 返回资金来源标识："wallet" 或 "subscription"
	Source() string
	// PreConsume 从该资金来源预扣 amount 额度
	PreConsume(amount int) error
	// Settle 根据差额调整资金来源（正数补扣，负数退还）
	Settle(delta int) error
	// Refund 退还所有预扣费
	Refund() error
}

// ---------------------------------------------------------------------------
// WalletFunding — 钱包资金来源实现
// ---------------------------------------------------------------------------

type WalletFunding struct {
	userId    int
	requestId string
	consumed  int
	durable   bool
}

// DesktopFunding binds the existing BillingSession lifecycle to the
// desktop-grant operation ledger. Unlike WalletFunding, its reserve is
// idempotent on user+operation_id and never trusts a local balance snapshot.
type DesktopFunding struct {
	userID         int
	grantJTI       string
	operationID    string
	deviceID       string
	installationID string
	clientType     string
	reservation    desktopgrant.QuotaReservation
	ledger         desktopgrant.QuotaLedger
}

func NewDesktopFunding(userID int, grantJTI, operationID string, identity ...string) *DesktopFunding {
	var deviceID, installationID, clientType string
	if len(identity) > 0 {
		deviceID = identity[0]
	}
	if len(identity) > 1 {
		installationID = identity[1]
	}
	if len(identity) > 2 {
		clientType = identity[2]
	}
	return &DesktopFunding{
		userID: userID, grantJTI: grantJTI, operationID: operationID,
		deviceID: deviceID, installationID: installationID, clientType: clientType,
		ledger: desktopgrant.DatabaseQuotaLedger{},
	}
}

func (d *DesktopFunding) Source() string { return BillingSourceWallet }

func (d *DesktopFunding) PreConsume(amount int) error {
	if amount <= 0 {
		return nil
	}
	reservation, err := d.reserve(context.Background(), int64(amount))
	if err != nil {
		return err
	}
	// Same operation_id + same units is an idempotent success:
	//  - status reserved → reuse the open reservation (AlreadyDone=false) so
	//    Settle can still flip the durable receipt to settled;
	//  - status settled  → AlreadyDone=true, no double charge.
	// Conflicting grant/device identity still returns ErrIdempotencyConflict
	// from the ledger.
	d.reservation = reservation
	return nil
}

func (d *DesktopFunding) ReserveAdditional(amount int) error {
	if amount <= 0 || d.reservation.Units <= 0 {
		return nil
	}
	target := d.reservation.Units + int64(amount)
	reservation, err := d.reserve(context.Background(), target)
	if err != nil {
		return err
	}
	// A concurrent retry may have already extended the same operation to the
	// requested target.  The current BillingSession still owns the operation
	// lifecycle, so retain a settleable reservation rather than treating this
	// as a second charge.
	reservation.AlreadyDone = false
	d.reservation = reservation
	return nil
}

func (d *DesktopFunding) RollbackAdditional(amount int) error {
	if amount <= 0 || d.reservation.Units <= 0 {
		return nil
	}
	resizable, ok := d.ledger.(desktopgrant.ResizableQuotaLedger)
	if !ok {
		return fmt.Errorf("desktop funding ledger cannot roll back a reservation extension")
	}
	targetUnits := d.reservation.Units - int64(amount)
	reservation, err := resizable.RollbackReserve(context.Background(), d.reservation, targetUnits)
	if err != nil {
		return err
	}
	d.reservation = reservation
	return nil
}

func (d *DesktopFunding) reserve(ctx context.Context, units int64) (desktopgrant.QuotaReservation, error) {
	if ledger, ok := d.ledger.(desktopgrant.IdentityQuotaLedger); ok && d.deviceID != "" && d.installationID != "" && d.clientType != "" {
		return ledger.ReserveWithIdentity(ctx, strconv.Itoa(d.userID), d.grantJTI, d.operationID, d.deviceID, d.installationID, d.clientType, units)
	}
	return d.ledger.Reserve(ctx, strconv.Itoa(d.userID), d.grantJTI, d.operationID, units)
}

func (d *DesktopFunding) Settle(delta int) error {
	if d.reservation.Units <= 0 {
		return nil
	}
	actual := d.reservation.Units + int64(delta)
	if actual < 0 || actual > d.reservation.Units {
		return fmt.Errorf("desktop actual quota is outside reservation")
	}
	return d.ledger.Settle(context.Background(), d.reservation, actual)
}

func (d *DesktopFunding) Refund() error {
	if d.reservation.Units <= 0 {
		return nil
	}
	return d.ledger.Refund(context.Background(), d.reservation)
}

func (d *DesktopFunding) RecordConsumed(amount int) error {
	// Relay usage paths update used_quota/request_count before SettleBilling.
	// Repeating that update here would double-count desktop requests.  The
	// authoritative DesktopAICharge receipt already records the settled amount.
	return nil
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) PreConsume(amount int) error {
	if amount <= 0 {
		return nil
	}
	if w.durable {
		requestID := model.RelayBillingSettlementPreConsumeWalletReceiptID(w.requestId)
		if requestID == "" {
			return errors.New("wallet pre-consume request_id is empty")
		}
		if err := model.ApplyRelayBillingWalletDebitWithSettlementClaim(w.requestId, w.userId, amount); err != nil {
			if errors.Is(err, model.ErrUserQuotaInsufficient) {
				// 条件更新未命中行 = 余额不足/用户不存在，与 TryReserveUserQuota
				// 的 (false, nil) 同义；事务已回滚（无 receipt、无扣减），归一为
				// 哨兵错误供上层映射 403 InsufficientUserQuota。
				return model.ErrUserQuotaInsufficient
			}
			// ErrRelayBillingSourceClaimLost 与其余错误原样返回（不包装）：
			// 前者映射 403 且不得重试，后者保持系统故障语义。
			return err
		}
		// Keep the in-memory session state aligned with the durable debit. The
		// request-side rollback path uses consumed to decide whether it must
		// issue a refund after a later setup failure.
		w.consumed = amount
		return nil
	}
	// DB-first 权威预扣：TryReserveUserQuota 以 DB 条件更新（WHERE quota >= ?）
	// 为最终裁决，防超扣、防 cache 虚高放大余额。(false, nil) 表示 DB 权威拒绝
	// （余额不足或用户不存在，未发生任何扣减），归一为哨兵错误供上层映射
	// 403 InsufficientUserQuota；(false, err) 为系统故障，原样上抛。
	reserved, err := model.TryReserveUserQuota(w.userId, amount)
	if err != nil {
		return err
	}
	if !reserved {
		return model.ErrUserQuotaInsufficient
	}
	w.consumed = amount
	return nil
}

func (w *WalletFunding) RecordConsumed(amount int) error {
	return w.RecordConsumedWithEvent(amount, walletConsumeEventID(w.requestId))
}

func (w *WalletFunding) RecordConsumedWithEvent(amount int, eventId string) error {
	if amount <= 0 {
		return nil
	}
	return model.SettleAffiliateRebateOnConsumeWithEvent(eventId, w.userId, amount)
}

func (w *WalletFunding) SettleWithConsumed(delta int, actualQuota int, eventId string) error {
	return model.SettleWalletQuotaAndAffiliate(w.userId, delta, actualQuota, eventId)
}

func (w *WalletFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return model.DecreaseUserQuota(w.userId, delta, false)
	}
	return model.IncreaseUserQuota(w.userId, -delta, false)
}

func (w *WalletFunding) Refund() error {
	if w.consumed <= 0 {
		return nil
	}
	return refundWithRetry(func() error {
		requestID := strings.TrimSpace(w.requestId)
		if w.durable {
			requestID = model.RelayBillingSettlementRefundWalletReceiptID(requestID)
		}
		return model.IdempotentIncreaseUserQuota(requestID, w.userId, w.consumed)
	})
}

func walletConsumeEventID(requestId string) string {
	requestId = strings.TrimSpace(requestId)
	if requestId == "" {
		return ""
	}
	if strings.HasPrefix(requestId, "request:") {
		return requestId
	}
	return "request:" + requestId
}

// ---------------------------------------------------------------------------
// SubscriptionFunding — 订阅资金来源实现
// ---------------------------------------------------------------------------

type SubscriptionFunding struct {
	requestId      string
	userId         int
	modelName      string
	amount         int64 // 预扣的订阅额度（subConsume）
	subscriptionId int
	preConsumed    int64
	// 以下字段在 PreConsume 成功后填充，供 RelayInfo 同步使用
	AmountTotal     int64
	AmountUsedAfter int64
	PlanId          int
	PlanTitle       string
}

func (s *SubscriptionFunding) Source() string { return BillingSourceSubscription }

func (s *SubscriptionFunding) PreConsume(_ int) error {
	// amount 参数被忽略，使用内部 s.amount（已在构造时根据 preConsumedQuota 计算）
	res, err := model.PreConsumeUserSubscription(s.requestId, s.userId, s.modelName, 0, s.amount)
	if err != nil {
		return err
	}
	s.subscriptionId = res.UserSubscriptionId
	s.preConsumed = res.PreConsumed
	s.AmountTotal = res.AmountTotal
	s.AmountUsedAfter = res.AmountUsedAfter
	// 获取订阅计划信息
	if planInfo, err := model.GetSubscriptionPlanInfoByUserSubscriptionId(res.UserSubscriptionId); err == nil && planInfo != nil {
		s.PlanId = planInfo.PlanId
		s.PlanTitle = planInfo.PlanTitle
	}
	return nil
}

func (s *SubscriptionFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	return model.PostConsumeUserSubscriptionDelta(s.subscriptionId, int64(delta))
}

func (s *SubscriptionFunding) Refund() error {
	if s.preConsumed <= 0 {
		return nil
	}
	return refundWithRetry(func() error {
		return model.RefundSubscriptionPreConsume(s.requestId)
	})
}

// refundWithRetry 尝试多次执行退款操作以提高成功率，只能用于基于事务的退款函数！！！！！！
// try to refund with retries, only for refund functions based on transactions!!!
func refundWithRetry(fn func() error) error {
	if fn == nil {
		return nil
	}
	const maxAttempts = 3
	var lastErr error
	for i := 0; i < maxAttempts; i++ {
		if err := fn(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxAttempts-1 {
			time.Sleep(time.Duration(200*(i+1)) * time.Millisecond)
		}
	}
	return lastErr
}
