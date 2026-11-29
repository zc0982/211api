package service

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type ManualRefundDetails struct {
	OrderID                 int64     `json:"order_id"`
	OrderNo                 string    `json:"order_no"`
	TradeNo                 string    `json:"trade_no"`
	AttemptID               string    `json:"attempt_id"`
	GatewayAmount           string    `json:"gateway_amount"`
	Currency                string    `json:"currency"`
	Provider                string    `json:"provider"`
	SubmittedAt             time.Time `json:"submitted_at"`
	MerchantReference       string    `json:"merchant_reference,omitempty"`
	RequiresGatewayRefundID bool      `json:"requires_gateway_refund_id,omitempty"`
	gateway                 payment.RefundQueryProvider
	requestedAt             time.Time
}

type ManualRefundRequest struct {
	AttemptID                  string `json:"attempt_id" binding:"required"`
	Outcome                    string `json:"outcome" binding:"required,oneof=success failed"`
	Evidence                   string `json:"evidence" binding:"required"`
	MerchantVerificationRecord string `json:"merchant_verification_record"`
	GatewayRefundID            string `json:"gateway_refund_id"`
}

type manualRefundVerification struct {
	actorID                    int64
	outcome                    string
	evidence                   string
	merchantReference          string
	merchantVerificationRecord string
	gatewayRefundID            string
}

func (s *PaymentService) GetManualRefundDetails(ctx context.Context, orderID int64) (*ManualRefundDetails, error) {
	_, details, err := s.loadManualRefundPlan(ctx, orderID, "", false)
	return details, err
}

func (s *PaymentService) ResolveManualRefund(ctx context.Context, orderID, actorID int64, req ManualRefundRequest) error {
	evidence := strings.TrimSpace(req.Evidence)
	merchantRecord := strings.TrimSpace(req.MerchantVerificationRecord)
	if actorID <= 0 {
		return infraerrors.Forbidden("ADMIN_REQUIRED", "administrator identity is required")
	}
	if _, err := hex.DecodeString(req.AttemptID); err != nil || len(req.AttemptID) != 32 {
		return infraerrors.BadRequest("INVALID_REFUND_ATTEMPT", "valid refund attempt id is required")
	}
	if evidence == "" || utf8.RuneCountInString(evidence) > 500 {
		return infraerrors.BadRequest("INVALID_REFUND_EVIDENCE", "provide verification evidence of at most 500 characters")
	}
	if req.Outcome != "success" && req.Outcome != "failed" {
		return infraerrors.BadRequest("INVALID_REFUND_OUTCOME", "confirmed success or failure is required")
	}
	if count := utf8.RuneCountInString(merchantRecord); merchantRecord != "" && (count < 3 || count > 180) {
		return infraerrors.BadRequest("INVALID_MERCHANT_REFUND_RECORD", "provide the independent merchant record reference")
	}
	p, details, err := s.loadManualRefundPlan(ctx, orderID, req.AttemptID, true)
	if err != nil {
		return err
	}
	gatewayRefundID := strings.TrimSpace(req.GatewayRefundID)
	if details.gateway != nil {
		if !validGatewayRefundID(gatewayRefundID) {
			return infraerrors.Conflict("REFUND_GATEWAY_PROOF_REQUIRED", "provide the refund identifier from the original gateway")
		}
		result, err := s.queryRefundAttempt(ctx, p, details.gateway, gatewayRefundID, details.requestedAt, true)
		if err != nil {
			return err
		}
		if result.RefundID != gatewayRefundID || refundTerminalStatus(result) == "" {
			return infraerrors.Conflict("REFUND_GATEWAY_PROOF_REQUIRED", "the gateway has no confirmed result for that refund")
		}
		if refundTerminalStatus(result) != req.Outcome {
			return infraerrors.Conflict("REFUND_OUTCOME_MISMATCH", "the requested result differs from the verified gateway refund")
		}
	} else if gatewayRefundID != "" {
		return infraerrors.BadRequest("REFUND_QUERY_UNSUPPORTED", "this gateway cannot verify a refund identifier")
	}
	p.manualVerification = &manualRefundVerification{actorID: actorID, outcome: req.Outcome, evidence: evidence,
		merchantReference: details.MerchantReference, merchantVerificationRecord: merchantRecord, gatewayRefundID: gatewayRefundID}
	if req.Outcome == "success" {
		_, err := s.finalizePendingRefundSuccess(ctx, p)
		return err
	}
	_, err = s.finalizeRefundFailed(ctx, p, errors.New("gateway rejection verified by administrator"))
	return err
}

func validGatewayRefundID(id string) bool {
	return id != "" && len(id) <= 120 && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) == -1
}

func (s *PaymentService) loadManualRefundPlan(ctx context.Context, orderID int64, attemptID string, settle bool) (*RefundPlan, *ManualRefundDetails, error) {
	o, err := s.entClient.PaymentOrder.Get(ctx, orderID)
	if dbent.IsNotFound(err) {
		return nil, nil, infraerrors.NotFound("NOT_FOUND", "order not found")
	}
	if err != nil {
		return nil, nil, err
	}
	if o.RefundAttemptID == "" || (attemptID != "" && o.RefundAttemptID != attemptID) {
		return nil, nil, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund attempt no longer belongs to this order")
	}
	var auditAction string
	switch o.Status {
	case OrderStatusRefundPending:
		auditAction = refundPendingAction(o.RefundAttemptID)
	case OrderStatusRefunding:
		submitted, err := s.refundWasSubmitted(ctx, o)
		if err != nil {
			return nil, nil, err
		}
		if !submitted {
			return nil, nil, infraerrors.Conflict("REFUND_NOT_SUBMITTED", "resume the prepared refund before reconciliation")
		}
		auditAction = refundSubmissionAudit + o.RefundAttemptID
	default:
		return nil, nil, infraerrors.Conflict("REFUND_ALREADY_RESOLVED", "refund attempt is no longer pending")
	}
	prov, err := s.getRefundProvider(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	if _, ok := prov.(payment.RefundQueryProvider); ok && !refundLookupCanRaceManual(prov) {
		return nil, nil, infraerrors.BadRequest("REFUND_QUERY_AVAILABLE", "verify this refund using its gateway query")
	}
	if err := validateProviderSnapshotMetadata(o, prov.ProviderKey(), providerMerchantIdentityMetadata(prov)); err != nil {
		return nil, nil, err
	}
	sentAction := refundSubmissionAudit + o.RefundAttemptID
	sent, err := s.loadRefundAttemptDetail(ctx, o, sentAction)
	if err != nil {
		return nil, nil, err
	}
	detail := sent
	if auditAction != sentAction {
		detail, err = s.loadRefundAttemptDetail(ctx, o, auditAction)
		if err != nil {
			return nil, nil, err
		}
	} else if time.Since(sent.requestedAt) < refundSubmissionRecoveryWait {
		return nil, nil, infraerrors.Conflict("REFUND_IN_PROGRESS", "refund submission is still in progress")
	}
	if o.Status == OrderStatusRefundPending && !detail.OutcomeUnknown {
		return nil, nil, infraerrors.Conflict("REFUND_OUTCOME_NOT_UNKNOWN", "this refund cannot be reconciled manually")
	}
	if detail.PriorOrder == nil || !detail.DurablePreparation || !detail.DeductionHeld {
		return nil, nil, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund preparation is incomplete")
	}
	p := s.refundFinalizePlan(o)
	if err := verifyRefundAttemptAmounts(o, p, detail); err != nil {
		return nil, nil, err
	}
	if detail.RefundID != "" {
		return nil, nil, refundAlreadyObservedError()
	}
	gateway, _ := prov.(payment.RefundQueryProvider)
	unresolved, err := refundReconciliationHasUnresolvedEvidence(ctx, s.entClient, p)
	if err != nil {
		return nil, nil, err
	}
	if unresolved && gateway == nil {
		return nil, nil, refundLookupUnresolvedError()
	}
	// A credential rotation cannot open manual settlement while a process may
	// still hold the credentials that were used to claim an automatic replay.
	if deadline, _ := refundReplayDeadline(prov, sent); time.Now().Before(deadline) {
		return nil, nil, infraerrors.Conflict("REFUND_REPLAY_AVAILABLE", "query the original refund attempt while gateway replay is available")
	}
	if settle && o.Status == OrderStatusRefunding {
		o, err = s.recoverSubmittedRefund(ctx, o, sent)
		if err != nil {
			return nil, nil, err
		}
		p.Order = o
	}
	detail.applyTo(p)
	details := &ManualRefundDetails{
		OrderID: orderID, OrderNo: p.Order.OutTradeNo, TradeNo: p.Order.PaymentTradeNo,
		AttemptID: p.refundAttemptID, GatewayAmount: formatGatewayRefundAmount(p.GatewayAmount, p.Order),
		Currency: PaymentOrderCurrency(p.Order), Provider: prov.ProviderKey(), SubmittedAt: sent.requestedAt,
		RequiresGatewayRefundID: gateway != nil, gateway: gateway, requestedAt: detail.requestedAt,
	}
	if ref, ok := prov.(payment.RefundMerchantReference); ok {
		details.MerchantReference = ref.MerchantRefundReference(paymentRefundRequest(p))
	}
	return p, details, nil
}

func refundAlreadyObservedError() error {
	return infraerrors.Conflict("REFUND_OUTCOME_NOT_UNKNOWN", "the gateway reported a refund for this attempt; use the gateway query")
}

func refundLookupUnresolvedError() error {
	return infraerrors.Conflict("REFUND_LOOKUP_UNRESOLVED", "the original attempt has an unresolved gateway lookup")
}

func refundReconciliationHasUnresolvedEvidence(ctx context.Context, client *dbent.Client, p *RefundPlan) (bool, error) {
	terminal, err := refundTerminalAuditLookup(ctx, client, p)
	if err != nil {
		return false, err
	}
	if terminal != nil {
		return false, refundAlreadyObservedError()
	}
	observed, err := refundObservedID(ctx, client, p)
	if err != nil {
		return false, err
	}
	if observed != "" {
		return false, refundAlreadyObservedError()
	}
	evidence, err := readRefundLookupEvidence(ctx, client, p)
	if err != nil {
		return false, err
	}
	if evidence.terminal != nil || evidence.pendingID != "" {
		return false, refundAlreadyObservedError()
	}
	if evidence.conflicting {
		return false, refundEvidenceConflictError()
	}
	if evidence.active {
		return false, refundLookupUnresolvedError()
	}
	return evidence.interrupted, nil
}

func writeManualRefundAudit(ctx context.Context, client *dbent.Client, p *RefundPlan) error {
	if p.manualVerification == nil {
		return nil
	}
	// Use the same order lock as observation writes. Merchant notes never
	// override a gateway reply or allow closing an interrupted lookup.
	v := p.manualVerification
	if v.gatewayRefundID != "" {
		terminal, err := refundTerminalAuditLookup(ctx, client, p)
		if err != nil {
			return err
		}
		if terminal == nil || terminal.RefundID != v.gatewayRefundID || terminal.Status != v.outcome {
			return infraerrors.Conflict("REFUND_OUTCOME_MISMATCH", "the recorded gateway result does not match this settlement")
		}
	} else {
		unresolved, err := refundReconciliationHasUnresolvedEvidence(ctx, client, p)
		if err != nil {
			return err
		}
		if unresolved {
			return refundLookupUnresolvedError()
		}
	}

	value, err := json.Marshal(map[string]any{
		"attemptID": p.refundAttemptID, "outcome": v.outcome, "evidence": v.evidence, "authMethod": AuditAuthMethodJWT,
		"gatewayAmount": formatGatewayRefundAmount(p.GatewayAmount, p.Order), "currency": PaymentOrderCurrency(p.Order),
		"orderNo": p.Order.OutTradeNo, "tradeNo": p.Order.PaymentTradeNo, "merchantReference": v.merchantReference,
		"merchantVerificationRecord": v.merchantVerificationRecord, "gatewayRefundID": v.gatewayRefundID,
	})
	if err != nil {
		return err
	}
	_, err = client.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(p.OrderID, 10)).
		SetAction(refundAttemptAction("REFUND_MANUAL", p.refundAttemptID)).
		SetOperator(fmt.Sprintf("admin:%d", v.actorID)).SetDetail(string(value)).Save(ctx)
	return err
}
