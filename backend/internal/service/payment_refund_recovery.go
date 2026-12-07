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

const (
	refundPreparationAudit       = "REFUND_PREP:"
	refundReplayAudit            = "REFUND_REPLAY:"
	refundObservedAudit          = "REFUND_SEEN:"
	refundSubmissionTimeout      = 45 * time.Second
	refundSubmissionRecoveryWait = 2 * time.Minute
)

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
	// Status 保持为首字段，供 admin_user.go 识别历史旧订阅单退款前的 COMPLETED 状态快照。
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

func refundReplayBinding(prov payment.Provider) string {
	if replay, ok := prov.(payment.RefundReplayProvider); ok {
		binding, _ := replay.RefundReplayPolicy()
		return binding
	}
	return ""
}

func refundReplayDeadline(prov payment.Provider, sent refundPendingAuditDetail) (time.Time, bool) {
	if replay, ok := prov.(payment.RefundReplayProvider); ok {
		binding, window := replay.RefundReplayPolicy()
		if sent.ReplayBinding != "" && !sent.requestedAt.IsZero() && window > 0 {
			return sent.requestedAt.Add(window), binding == sent.ReplayBinding
		}
	}
	return time.Time{}, false
}

func (s *PaymentService) replayPendingRefund(ctx context.Context, p *RefundPlan, prov payment.Provider) (*RefundResult, error) {
	pending := &RefundResult{Warning: "gateway refund is still pending confirmation"}
	if _, ok := prov.(payment.RefundReplayProvider); !ok {
		return pending, nil
	}
	sent, err := s.loadRefundAttemptDetail(ctx, p.Order, refundSubmissionAudit+p.refundAttemptID)
	if err != nil {
		return nil, err
	}
	if err := verifyRefundAttemptAmounts(p.Order, p, sent); err != nil {
		return nil, err
	}
	deadline, matchingCredential := refundReplayDeadline(prov, sent)
	if sent.RefundID != "" || !matchingCredential || !time.Now().Before(deadline) {
		return pending, nil
	}
	claimed, err := s.claimRefundReplay(ctx, p, deadline)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return pending, nil
	}
	lookup, err := s.beginRefundLookup(ctx, p)
	if err != nil {
		return nil, err
	}
	request := paymentRefundRequest(p)
	request.Amount = sent.GatewayAmount
	request.Reason = sent.Reason
	if sendDeadline := time.Now().Add(refundSubmissionTimeout); sendDeadline.Before(deadline) {
		deadline = sendDeadline
	}
	sendCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	resp, err := sendGatewayRefund(sendCtx, p, prov, request, "")
	finalCtx, cancelFinal := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelFinal()
	if resp != nil && resp.EvidenceConflict != nil {
		return nil, s.saveConflictingRefundEvidence(finalCtx, p, lookup, resp.EvidenceConflict)
	}
	// A request error does not establish what happened to the first request.
	if err != nil || resp == nil || resp.RefundID == "" {
		if err := s.saveRefundLookupReceipt(finalCtx, p, lookup, OrderStatusRefundPending, nil); err != nil {
			return nil, err
		}
		return pending, s.finishRefundLookup(finalCtx, p, lookup)
	}
	if err := s.saveRefundLookupResult(finalCtx, p, lookup, resp); err != nil {
		return nil, err
	}
	if status := refundTerminalStatus(resp); status != "" {
		return s.settleKnownRefund(finalCtx, p, status)
	}
	return pending, nil
}

func (s *PaymentService) claimRefundReplay(ctx context.Context, p *RefundPlan, deadline time.Time) (bool, error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.PaymentOrder.UpdateOneID(p.OrderID).Where(pendingRefundAttempt(p)).SetStatus(OrderStatusRefundPending).Save(ctx)
	if dbent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	claimed, err := tx.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(p.OrderID, 10)),
		paymentauditlog.ActionIn(refundReplayAudit+p.refundAttemptID, refundObservedAudit+p.refundAttemptID, refundTerminalAudit+p.refundAttemptID),
	).Exist(ctx)
	if err != nil || claimed || !time.Now().Before(deadline) {
		return false, err
	}
	evidence, err := readRefundLookupEvidence(ctx, tx.Client(), p)
	if err != nil {
		return false, err
	}
	if evidence.conflicting {
		return false, refundEvidenceConflictError()
	}
	if evidence.unverifiedLookup {
		return false, nil
	}
	if err := createPaymentAuditLogTx(ctx, tx.Client(), p.OrderID, refundReplayAudit+p.refundAttemptID, map[string]any{
		"attemptID": p.refundAttemptID, "gatewayAmount": formatGatewayRefundAmount(p.GatewayAmount, p.Order),
		"currency": PaymentOrderCurrency(p.Order), "deadline": deadline,
	}); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func refundObservedID(ctx context.Context, client *dbent.Client, p *RefundPlan) (string, error) {
	audit, err := client.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(p.OrderID, 10)),
		paymentauditlog.ActionEQ(refundObservedAudit+p.refundAttemptID),
	).Only(ctx)
	if dbent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var detail struct{ RefundID string }
	if err := json.Unmarshal([]byte(audit.Detail), &detail); err != nil {
		return "", err
	}
	return detail.RefundID, nil
}

func (s *PaymentService) recordObservedRefund(ctx context.Context, p *RefundPlan, refundID string) error {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.PaymentOrder.UpdateOneID(p.OrderID).Where(pendingRefundAttempt(p)).SetStatus(OrderStatusRefundPending).Save(ctx)
	if dbent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	observed, err := refundObservedID(ctx, tx.Client(), p)
	if err != nil {
		return err
	}
	if observed != "" {
		if observed != refundID {
			return infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "gateway returned a different refund identifier")
		}
		return nil
	}
	if err := createPaymentAuditLogTx(ctx, tx.Client(), p.OrderID, refundObservedAudit+p.refundAttemptID, map[string]any{"refundID": refundID}); err != nil {
		return err
	}
	return tx.Commit()
}
