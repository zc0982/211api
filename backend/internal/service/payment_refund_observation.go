package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
)

const (
	refundTerminalAudit    = "REFUND_FINAL:"
	refundLookupStartAudit = "RFCHK:"
	refundLookupDoneAudit  = "RFDON:"
)

type refundTerminalObservation struct {
	RefundID      string `json:"refundID"`
	Status        string `json:"status"`
	GatewayAmount string `json:"gatewayAmount"`
	Currency      string `json:"currency"`
	TradeNo       string `json:"tradeNo"`
}

func refundTerminalStatus(resp *payment.RefundResponse) string {
	switch strings.TrimSpace(resp.Status) {
	case payment.ProviderStatusSuccess, payment.ProviderStatusRefunded:
		return payment.ProviderStatusSuccess
	case payment.ProviderStatusFailed:
		return payment.ProviderStatusFailed
	default:
		return ""
	}
}

func refundTerminalAuditLookup(ctx context.Context, client *dbent.Client, p *RefundPlan) (*refundTerminalObservation, error) {
	audit, err := client.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(p.OrderID, 10)),
		paymentauditlog.ActionEQ(refundTerminalAudit+p.refundAttemptID),
	).Only(ctx)
	if dbent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var terminal refundTerminalObservation
	if err := json.Unmarshal([]byte(audit.Detail), &terminal); err != nil {
		return nil, err
	}
	if terminal.GatewayAmount != formatGatewayRefundAmount(p.GatewayAmount, p.Order) ||
		terminal.Currency != PaymentOrderCurrency(p.Order) || terminal.TradeNo != p.Order.PaymentTradeNo ||
		(terminal.Status != payment.ProviderStatusSuccess && terminal.Status != payment.ProviderStatusFailed) {
		return nil, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "recorded gateway outcome does not match the refund attempt")
	}
	return &terminal, nil
}

func (s *PaymentService) recordRefundTerminal(ctx context.Context, p *RefundPlan, resp *payment.RefundResponse, orderStatus string) error {
	status := refundTerminalStatus(resp)
	if status == "" || !p.durablePreparation {
		return nil
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockRefundObservation(ctx, tx.Client(), p, orderStatus); err != nil {
		return err
	}
	existing, err := refundTerminalAuditLookup(ctx, tx.Client(), p)
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.Status != status || existing.RefundID != resp.RefundID {
			return infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "gateway returned a conflicting refund outcome")
		}
		return nil
	}
	seen, err := refundObservedID(ctx, tx.Client(), p)
	if err != nil {
		return err
	}
	if seen != "" && resp.RefundID != seen {
		return infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "gateway returned a different refund identifier")
	}
	if err := createPaymentAuditLogTx(ctx, tx.Client(), p.OrderID, refundTerminalAudit+p.refundAttemptID, map[string]any{
		"refundID": resp.RefundID, "status": status, "tradeNo": p.Order.PaymentTradeNo,
		"gatewayAmount": formatGatewayRefundAmount(p.GatewayAmount, p.Order), "currency": PaymentOrderCurrency(p.Order),
	}); err != nil {
		return err
	}
	return tx.Commit()
}

// Use the same refund row lock as terminal settlement and the replay claim.
func lockRefundObservation(ctx context.Context, client *dbent.Client, p *RefundPlan, status string) error {
	current := pendingRefundAttempt(p)
	if status == OrderStatusRefunding {
		current = refundingAttempt(p)
	}
	_, err := client.PaymentOrder.UpdateOneID(p.OrderID).Where(current).SetStatus(status).Save(ctx)
	if dbent.IsNotFound(err) {
		return infraerrors.Conflict("CONFLICT", "order status changed")
	}
	return err
}

// Only Airwallex and Stripe permit manual reconciliation alongside a gateway lookup.
func refundLookupCanRaceManual(prov payment.Provider) bool {
	return prov.ProviderKey() == payment.TypeAirwallex || prov.ProviderKey() == payment.TypeStripe
}

func (s *PaymentService) beginRefundLookup(ctx context.Context, p *RefundPlan) (string, error) {
	nonce, err := GenerateRedeemCode()
	if err != nil {
		return "", err
	}
	lookup := p.refundAttemptID + ":" + nonce[:10]
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockRefundObservation(ctx, tx.Client(), p, OrderStatusRefundPending); err != nil {
		return "", err
	}
	if err := createPaymentAuditLogTx(ctx, tx.Client(), p.OrderID, refundLookupStartAudit+lookup, nil); err != nil {
		return "", err
	}
	return lookup, tx.Commit()
}

func (s *PaymentService) finishRefundLookup(ctx context.Context, p *RefundPlan, lookup string) error {
	if lookup == "" {
		return nil
	}
	return createPaymentAuditLogTx(ctx, s.entClient, p.OrderID, refundLookupDoneAudit+lookup, nil)
}

func hasIncompleteRefundLookup(ctx context.Context, client *dbent.Client, p *RefundPlan) (bool, error) {
	prefix := p.refundAttemptID + ":"
	actions, err := client.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(p.OrderID, 10)),
		paymentauditlog.Or(paymentauditlog.ActionHasPrefix(refundLookupStartAudit+prefix), paymentauditlog.ActionHasPrefix(refundLookupDoneAudit+prefix)),
	).Select(paymentauditlog.FieldAction).Strings(ctx)
	if err != nil {
		return false, err
	}
	open := 0
	for _, action := range actions {
		if strings.HasPrefix(action, refundLookupStartAudit) {
			open++
		} else {
			open--
		}
	}
	return open != 0, nil
}

func (s *PaymentService) queryRefundAttempt(ctx context.Context, p *RefundPlan, prov payment.RefundQueryProvider, lookupID string, requestedAt time.Time) (*payment.RefundResponse, error) {
	var lookup string
	if p.durablePreparation && lookupID == "" && refundLookupCanRaceManual(prov) {
		var err error
		lookup, err = s.beginRefundLookup(ctx, p)
		if err != nil {
			return nil, err
		}
	}
	finishProviderCall := servertiming.ObserveDependency(ctx, "payment")
	resp, err := prov.QueryRefund(ctx, payment.RefundQueryRequest{
		TradeNo: p.Order.PaymentTradeNo, OrderID: p.Order.OutTradeNo,
		RefundID: lookupID, Amount: formatGatewayRefundAmount(p.GatewayAmount, p.Order),
		AttemptID: p.refundAttemptID, RequestedAt: requestedAt,
	})
	finishProviderCall()
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		if finishErr := s.finishRefundLookup(finalCtx, p, lookup); finishErr != nil {
			return nil, finishErr
		}
		return nil, fmt.Errorf("query refund: %w", err)
	}
	if resp == nil {
		return nil, fmt.Errorf("payment refund query response missing")
	}
	if p.refundAttemptID != "" && resp.RefundID != "" && lookupID != "" && resp.RefundID != lookupID {
		return nil, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "gateway returned a different refund identifier")
	}
	if err := s.saveRefundLookupResult(finalCtx, p, lookup, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (s *PaymentService) saveRefundLookupResult(ctx context.Context, p *RefundPlan, lookup string, resp *payment.RefundResponse) error {
	if err := s.recordRefundTerminal(ctx, p, resp, OrderStatusRefundPending); err != nil {
		return err
	}
	if lookup != "" && resp.RefundID != "" && refundTerminalStatus(resp) == "" {
		if err := s.recordObservedRefund(ctx, p, resp.RefundID); err != nil {
			return err
		}
	}
	return s.finishRefundLookup(ctx, p, lookup)
}

func (s *PaymentService) settleKnownRefund(ctx context.Context, p *RefundPlan, status string) (*RefundResult, error) {
	if status == payment.ProviderStatusSuccess {
		return s.finalizePendingRefundSuccess(ctx, p)
	}
	return s.finalizeRefundFailed(ctx, p, validateRefundProviderResponse(&payment.RefundResponse{Status: status}))
}
