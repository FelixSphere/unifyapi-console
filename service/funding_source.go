package service

import (
	"time"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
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
	userId   int
	consumed int // 实际预扣的用户额度
	// UNIFYAPI-FORK: the request each balance ledger row refers to.
	requestId string
}

// ledger names a wallet write on the shadow balance ledger. UNIFYAPI-FORK.
func (w *WalletFunding) ledger(reason model.LedgerReason) model.LedgerMeta {
	return model.LedgerFor(reason, "request", w.requestId)
}

// PromoFunding consumes two independent meters: the tenant's customer-facing
// grant at contract price and the pool's provider-facing inventory at cost.
type PromoFunding struct {
	relayInfo     *relaycommon.RelayInfo
	grantId       int
	poolId        int
	reservationId int
	preConsumed   int64
	customerRatio float64
	costRatio     float64
}

func (p *PromoFunding) Source() string { return BillingSourcePromotional }

func (p *PromoFunding) PreConsume(amount int) error {
	if amount <= 0 {
		return nil
	}
	poolQuota := model.CreditPoolCostQuota(int64(amount), p.customerRatio, p.costRatio)
	reservation, err := model.ReserveCreditPool(
		p.relayInfo.RequestId, p.relayInfo.UserId, p.grantId, p.poolId, p.relayInfo.ChannelId,
		int64(amount), poolQuota, p.customerRatio, p.costRatio,
	)
	if err != nil {
		return err
	}
	p.reservationId = reservation.Id
	p.preConsumed = int64(amount)
	p.relayInfo.CreditReservationId = reservation.Id
	return nil
}

func (p *PromoFunding) Settle(delta int) error {
	if p.reservationId <= 0 {
		return nil
	}
	actualCustomer := p.preConsumed + int64(delta)
	p.costRatio = ratio_setting.GetChannelCostRatio(p.relayInfo.ChannelId)
	actualPool := model.CreditPoolCostQuota(actualCustomer, p.customerRatio, p.costRatio)
	if err := model.SettleCreditPoolReservationAtCost(p.reservationId, p.relayInfo.ChannelId, actualCustomer, actualPool, p.costRatio); err != nil {
		return err
	}
	p.preConsumed = actualCustomer
	return nil
}

func (p *PromoFunding) Reserve(delta int) error {
	if delta <= 0 || p.reservationId <= 0 {
		return nil
	}
	targetCustomer := p.preConsumed + int64(delta)
	targetPool := model.CreditPoolCostQuota(targetCustomer, p.customerRatio, p.costRatio)
	if err := model.ResizePendingCreditPoolReservation(p.reservationId, targetCustomer, targetPool); err != nil {
		return err
	}
	p.preConsumed = targetCustomer
	return nil
}

func (p *PromoFunding) RollbackReserve(delta int) error {
	if delta <= 0 || p.reservationId <= 0 {
		return nil
	}
	targetCustomer := p.preConsumed - int64(delta)
	if targetCustomer <= 0 {
		return p.Refund()
	}
	targetPool := model.CreditPoolCostQuota(targetCustomer, p.customerRatio, p.costRatio)
	if err := model.ResizePendingCreditPoolReservation(p.reservationId, targetCustomer, targetPool); err != nil {
		return err
	}
	p.preConsumed = targetCustomer
	return nil
}

func (p *PromoFunding) Refund() error {
	if p.reservationId <= 0 {
		return nil
	}
	return model.RefundCreditPoolReservation(p.reservationId)
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) PreConsume(amount int) error {
	if amount <= 0 {
		return nil
	}
	if err := model.TryDecreaseUserQuotaFor(w.ledger(model.LedgerReasonConsumeReserve), w.userId, amount); err != nil { // UNIFYAPI-FORK: ledger reason
		return err
	}
	w.consumed = amount
	return nil
}

func (w *WalletFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return model.DecreaseUserQuotaFor(w.ledger(model.LedgerReasonConsumeSettle), w.userId, delta, false) // UNIFYAPI-FORK: ledger reason
	}
	return model.IncreaseUserQuotaFor(w.ledger(model.LedgerReasonConsumeSettle), w.userId, -delta, false)
}

func (w *WalletFunding) Refund() error {
	if w.consumed <= 0 {
		return nil
	}
	// IncreaseUserQuota 是 quota += N 的非幂等操作，不能重试，否则会多退额度。
	// 订阅的 RefundSubscriptionPreConsume 有 requestId 幂等保护所以可以重试。
	return model.IncreaseUserQuotaFor(w.ledger(model.LedgerReasonConsumeRefund), w.userId, w.consumed, false) // UNIFYAPI-FORK: ledger reason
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
