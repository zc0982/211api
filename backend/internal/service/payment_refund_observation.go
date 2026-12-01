package service

import (
	"context"
	"encoding/json"
	"errors"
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
	refundTerminalAudit     = "REFUND_FINAL:"
	refundLookupStartAudit  = "RFCHK:"
	refundLookupResultAudit = "RFRES:"
	refundLookupDoneAudit   = "RFDON:"
)

func refundInitialSubmissionLookup(attemptID string) string { return attemptID + ":send" }

type refundTerminalObservation struct {
	RefundID         string                          `json:"refundID"`
	Status           string                          `json:"status"`
	GatewayAmount    string                          `json:"gatewayAmount"`
	Currency         string                          `json:"currency"`
	TradeNo          string                          `json:"tradeNo"`
	EvidenceConflict *payment.RefundEvidenceConflict `json:"evidenceConflict,omitempty"`
}

func refundTerminalStatus(resp *payment.RefundResponse) string {
	if resp.EvidenceConflict != nil {
		return ""
	}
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

type refundLookupEvidence struct {
	terminal         *refundTerminalObservation
	pendingID        string
	active           bool
	interrupted      bool
	conflicting      bool
	unverifiedLookup bool
}

func refundEvidenceConflictError() error {
	return infraerrors.Conflict("REFUND_EVIDENCE_CONFLICT", "the gateway returned conflicting evidence for the original refund attempt")
}

func readRefundLookupEvidence(ctx context.Context, client *dbent.Client, p *RefundPlan) (refundLookupEvidence, error) {
	var evidence refundLookupEvidence
	prefix := p.refundAttemptID + ":"
	entries, err := client.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(p.OrderID, 10)),
		paymentauditlog.Or(paymentauditlog.ActionHasPrefix(refundLookupStartAudit+prefix),
			paymentauditlog.ActionHasPrefix(refundLookupResultAudit+prefix), paymentauditlog.ActionHasPrefix(refundLookupDoneAudit+prefix)),
	).All(ctx)
	if err != nil {
		return evidence, err
	}
	completed := make(map[string]bool)
	for _, entry := range entries {
		if id, ok := strings.CutPrefix(entry.Action, refundLookupDoneAudit); ok {
			completed[id] = true
		}
		id, ok := strings.CutPrefix(entry.Action, refundLookupResultAudit)
		if !ok {
			continue
		}
		completed[id] = true
		var receipt refundTerminalObservation
		if err := json.Unmarshal([]byte(entry.Detail), &receipt); err != nil {
			return evidence, err
		}
		if receipt.GatewayAmount != formatGatewayRefundAmount(p.GatewayAmount, p.Order) ||
			receipt.Currency != PaymentOrderCurrency(p.Order) || receipt.TradeNo != p.Order.PaymentTradeNo {
			return evidence, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "recorded gateway result belongs to a different refund")
		}
		switch receipt.Status {
		case "conflict":
			evidence.conflicting = true
		case payment.ProviderStatusSuccess, payment.ProviderStatusFailed:
			if evidence.terminal != nil && *evidence.terminal != receipt {
				return evidence, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "gateway returned conflicting refund outcomes")
			}
			evidence.terminal = &receipt
		case payment.ProviderStatusPending:
			if receipt.RefundID != "" && evidence.pendingID != "" && receipt.RefundID != evidence.pendingID {
				return evidence, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "gateway returned conflicting refund identifiers")
			}
			if receipt.RefundID != "" {
				evidence.pendingID = receipt.RefundID
			}
		}
	}
	for _, entry := range entries {
		if id, ok := strings.CutPrefix(entry.Action, refundLookupStartAudit); ok && !completed[id] {
			if id != refundInitialSubmissionLookup(p.refundAttemptID) {
				evidence.unverifiedLookup = true
			}
			if time.Since(entry.CreatedAt) < refundSubmissionRecoveryWait {
				evidence.active = true
			} else {
				evidence.interrupted = true
			}
		}
	}
	return evidence, nil
}

// Store the exact reply before writing ancillary audit entries or ledger rows.
// A missing reply remains ambiguous, while a missing completion audit is recoverable.
func (s *PaymentService) saveRefundLookupReceipt(ctx context.Context, p *RefundPlan, lookup, orderStatus string, resp *payment.RefundResponse) error {
	if lookup == "" {
		return nil
	}
	receipt := refundTerminalObservation{
		Status: "unknown", TradeNo: p.Order.PaymentTradeNo, Currency: PaymentOrderCurrency(p.Order),
		GatewayAmount: formatGatewayRefundAmount(p.GatewayAmount, p.Order),
	}
	if resp != nil {
		receipt.Status, receipt.RefundID = strings.TrimSpace(resp.Status), resp.RefundID
		if resp.EvidenceConflict != nil {
			receipt.Status, receipt.RefundID, receipt.EvidenceConflict = "conflict", "", resp.EvidenceConflict
		} else if terminal := refundTerminalStatus(resp); terminal != "" {
			receipt.Status = terminal
		} else if resp.AttemptNotFound {
			receipt.Status, receipt.RefundID = "absent", ""
		}
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockRefundObservation(ctx, tx.Client(), p, orderStatus); err != nil {
		return err
	}
	if receipt.Status == payment.ProviderStatusSuccess || receipt.Status == payment.ProviderStatusFailed {
		evidence, err := readRefundLookupEvidence(ctx, tx.Client(), p)
		if err != nil {
			return err
		}
		if evidence.terminal != nil && *evidence.terminal != receipt ||
			evidence.pendingID != "" && evidence.pendingID != receipt.RefundID {
			return infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "gateway returned a conflicting refund outcome")
		}
		if evidence.conflicting && receipt.Status == payment.ProviderStatusFailed {
			return refundEvidenceConflictError()
		}
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	if _, err := tx.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(p.OrderID, 10)).SetOperator("admin").
		SetAction(refundLookupResultAudit + lookup).SetDetail(string(data)).Save(ctx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PaymentService) queryRefundAttempt(ctx context.Context, p *RefundPlan, prov payment.RefundQueryProvider, lookupID string, requestedAt time.Time, manualReference bool) (*payment.RefundResponse, error) {
	var lookup string
	if p.durablePreparation {
		var err error
		lookup, err = s.beginRefundLookup(ctx, p)
		if err != nil {
			return nil, err
		}
	}
	lookupCtx, cancelLookup := context.WithTimeout(ctx, refundSubmissionTimeout)
	defer cancelLookup()
	finishProviderCall := servertiming.ObserveDependency(lookupCtx, "payment")
	resp, err := prov.QueryRefund(lookupCtx, payment.RefundQueryRequest{
		TradeNo: p.Order.PaymentTradeNo, OrderID: p.Order.OutTradeNo,
		RefundID: lookupID, Amount: formatGatewayRefundAmount(p.GatewayAmount, p.Order),
		AttemptID: p.refundAttemptID, RequestedAt: requestedAt,
	})
	finishProviderCall()
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		var evidenceConflict *payment.RefundEvidenceConflict
		if errors.As(err, &evidenceConflict) {
			if manualReference && !gatewayEvidenceBelongsToRefund(prov, p, evidenceConflict) {
				if err := s.saveRefundLookupReceipt(finalCtx, p, lookup, OrderStatusRefundPending, nil); err != nil {
					return nil, err
				}
				return nil, infraerrors.Conflict("REFUND_GATEWAY_PROOF_REQUIRED", "the specified gateway refund belongs to a different attempt")
			}
			return nil, s.saveConflictingRefundEvidence(finalCtx, p, lookup, evidenceConflict)
		}
		if !manualReference && !errors.Is(err, payment.ErrRefundLookupUnavailable) {
			return nil, err
		}
		if evidenceErr := s.saveRefundLookupReceipt(finalCtx, p, lookup, OrderStatusRefundPending, nil); evidenceErr != nil {
			return nil, evidenceErr
		}
		if finishErr := s.finishRefundLookup(finalCtx, p, lookup); finishErr != nil {
			return nil, finishErr
		}
		return nil, fmt.Errorf("query refund: %w", err)
	}
	if resp == nil {
		return nil, fmt.Errorf("payment refund query response missing")
	}
	if resp.EvidenceConflict != nil {
		return nil, s.saveConflictingRefundEvidence(finalCtx, p, lookup, resp.EvidenceConflict)
	}
	if p.refundAttemptID != "" && resp.RefundID != "" && lookupID != "" && resp.RefundID != lookupID {
		return nil, s.saveConflictingRefundEvidence(finalCtx, p, lookup, &payment.RefundEvidenceConflict{
			Provider: prov.ProviderKey(), RefundID: resp.RefundID, TradeNo: p.Order.PaymentTradeNo, Status: resp.Status,
		})
	}
	if err := s.saveRefundLookupResult(finalCtx, p, lookup, resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func gatewayEvidenceBelongsToRefund(prov payment.Provider, p *RefundPlan, conflict *payment.RefundEvidenceConflict) bool {
	if conflict.RequestID == p.refundAttemptID {
		return true
	}
	ref, ok := prov.(payment.RefundMerchantReference)
	return ok && conflict.RequestID == ref.MerchantRefundReference(paymentRefundRequest(p))
}

func (s *PaymentService) saveConflictingRefundEvidence(ctx context.Context, p *RefundPlan, lookup string, conflict *payment.RefundEvidenceConflict) error {
	receipt := &payment.RefundResponse{EvidenceConflict: conflict}
	if err := s.saveRefundLookupReceipt(ctx, p, lookup, OrderStatusRefundPending, receipt); err != nil {
		return err
	}
	return refundEvidenceConflictError()
}

func (s *PaymentService) saveRefundLookupResult(ctx context.Context, p *RefundPlan, lookup string, resp *payment.RefundResponse) error {
	if err := s.saveRefundLookupReceipt(ctx, p, lookup, OrderStatusRefundPending, resp); err != nil {
		return err
	}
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
