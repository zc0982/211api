package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const refundPreparationAudit = "REFUND_PREP:"

var errRefundSubmissionClaimed = errors.New("refund submission already claimed")

type refundAttemptOrigin struct {
	OrderNo       string  `json:"orderNo"`
	TradeNo       string  `json:"tradeNo"`
	Currency      string  `json:"currency"`
	BalanceStatus string  `json:"balanceStatus"`
	SettledAmount float64 `json:"settledAmount"`
	WalletRefund  float64 `json:"walletRefund"`
}

func snapshotRefundOrigin(p *RefundPlan) refundAttemptOrigin {
	return refundAttemptOrigin{
		OrderNo: p.Order.OutTradeNo, TradeNo: p.Order.PaymentTradeNo, Currency: PaymentOrderCurrency(p.Order),
		BalanceStatus: p.Order.BalanceStatus, SettledAmount: p.Order.SettledRefundAmount, WalletRefund: p.WalletRefund,
	}
}

type refundOrderSnapshot struct {
	Status       string     `json:"status"`
	RefundAmount float64    `json:"refundAmount"`
	RefundReason *string    `json:"refundReason,omitempty"`
	RefundAt     *time.Time `json:"refundAt,omitempty"`
	FailedAt     *time.Time `json:"failedAt,omitempty"`
	FailedReason *string    `json:"failedReason,omitempty"`
	ForceRefund  bool       `json:"forceRefund,omitempty"`
}

func snapshotRefundOrder(o *dbent.PaymentOrder) *refundOrderSnapshot {
	return &refundOrderSnapshot{
		Status: o.Status, RefundAmount: o.RefundAmount, RefundReason: o.RefundReason,
		RefundAt: o.RefundAt, ForceRefund: o.ForceRefund, FailedAt: o.FailedAt, FailedReason: o.FailedReason,
	}
}

func (v *refundOrderSnapshot) restore(m *dbent.PaymentOrderMutation) {
	m.SetStatus(v.Status)
	m.SetRefundAmount(v.RefundAmount)
	m.SetForceRefund(v.ForceRefund)
	m.ClearRefundReason()
	if v.RefundReason != nil {
		m.SetRefundReason(*v.RefundReason)
	}
	m.ClearRefundAt()
	if v.RefundAt != nil {
		m.SetRefundAt(*v.RefundAt)
	}
	m.ClearFailedAt()
	if v.FailedAt != nil {
		m.SetFailedAt(*v.FailedAt)
	}
	m.ClearFailedReason()
	if v.FailedReason != nil {
		m.SetFailedReason(*v.FailedReason)
	}
}

func (s *PaymentService) prepareSubscriptionRefund(ctx context.Context, p *RefundPlan) error {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := claimRefundOrder(ctx, tx.Client(), p); err != nil {
		return err
	}
	p.deferSubscriptionDeduction = true
	if err := recordPreparedRefund(ctx, tx.Client(), p); err != nil {
		return err
	}
	return tx.Commit()
}

func recordPreparedRefund(ctx context.Context, client *dbent.Client, p *RefundPlan) error {
	p.priorOrder = snapshotRefundOrder(p.Order)
	p.durablePreparation = true
	if _, err := client.PaymentOrder.UpdateOneID(p.OrderID).Where(refundingAttempt(p)).
		SetRefundAmount(p.RefundAmount).SetRefundReason(p.Reason).SetForceRefund(p.Force).Save(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(refundAttemptDetail(p, ""))
	if err != nil {
		return err
	}
	_, err = client.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(p.OrderID, 10)).
		SetAction(refundPreparationAudit + p.refundAttemptID).SetOperator("admin").SetDetail(string(data)).Save(ctx)
	return err
}

func (s *PaymentService) executePreparedRefund(ctx context.Context, p *RefundPlan) (*RefundResult, error) {
	resp, err := s.gwRefund(ctx, p)
	switch {
	case errors.Is(err, errRefundSubmissionClaimed):
		return &RefundResult{Warning: "refund submission is still in progress"}, nil
	case errors.Is(err, payment.ErrRefundRejected):
		return s.rollbackPreparedRefundAttempt(ctx, p, err)
	case err != nil:
		// A different process may own dispatch, or the dispatch transaction
		// may have committed without an acknowledgement. Preserve the attempt.
		return nil, err
	default:
		return s.finishRefund(ctx, p, resp)
	}
}

func (s *PaymentService) refundWasSubmitted(ctx context.Context, o *dbent.PaymentOrder) (bool, error) {
	return s.entClient.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(o.ID, 10)),
		paymentauditlog.ActionEQ(refundSubmissionAudit+o.RefundAttemptID),
	).Exist(ctx)
}

func (s *PaymentService) preparedRefundPlan(ctx context.Context, o *dbent.PaymentOrder) (*RefundPlan, error) {
	detail, err := s.loadRefundAttemptDetail(ctx, o, refundPreparationAudit+o.RefundAttemptID)
	if err != nil {
		return nil, fmt.Errorf("load recoverable refund preparation: %w", err)
	}
	plan := s.refundFinalizePlan(o)
	if err := verifyRefundAttemptAmounts(o, plan, detail); err != nil {
		return nil, err
	}
	if detail.PriorOrder == nil || !detail.DurablePreparation {
		return nil, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund preparation is incomplete")
	}
	detail.applyTo(plan)
	return plan, nil
}

func verifyRefundAttemptAmounts(o *dbent.PaymentOrder, p *RefundPlan, detail refundPendingAuditDetail) error {
	if detail.DurablePreparation && (detail.Origin == nil || *detail.Origin != snapshotRefundOrigin(p)) {
		return infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund source snapshot and order differ")
	}
	if o.RefundAttemptID != "" && detail.GatewayAmount != formatGatewayRefundAmount(p.GatewayAmount, o) {
		return infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund audit and gateway amounts differ")
	}
	return nil
}
