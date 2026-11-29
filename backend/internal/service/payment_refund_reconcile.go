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
	OrderID       int64  `json:"order_id"`
	OrderNo       string `json:"order_no"`
	TradeNo       string `json:"trade_no"`
	AttemptID     string `json:"attempt_id"`
	GatewayAmount string `json:"gateway_amount"`
	Currency      string `json:"currency"`
}

type ManualRefundRequest struct {
	AttemptID string `json:"attempt_id" binding:"required"`
	Outcome   string `json:"outcome" binding:"required,oneof=success failed"`
	Evidence  string `json:"evidence" binding:"required"`
}

type manualRefundVerification struct {
	actorID  int64
	outcome  string
	evidence string
}

func (s *PaymentService) GetManualRefundDetails(ctx context.Context, orderID int64) (*ManualRefundDetails, error) {
	plan, err := s.loadManualRefundPlan(ctx, orderID, "", false)
	if err != nil {
		return nil, err
	}
	return &ManualRefundDetails{
		OrderID: orderID, OrderNo: plan.Order.OutTradeNo, TradeNo: plan.Order.PaymentTradeNo,
		AttemptID: plan.refundAttemptID, GatewayAmount: formatGatewayRefundAmount(plan.GatewayAmount, plan.Order),
		Currency: PaymentOrderCurrency(plan.Order),
	}, nil
}

func (s *PaymentService) ResolveManualRefund(ctx context.Context, orderID, actorID int64, req ManualRefundRequest) error {
	evidence := strings.TrimSpace(req.Evidence)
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
	p, err := s.loadManualRefundPlan(ctx, orderID, req.AttemptID, true)
	if err != nil {
		return err
	}
	p.manualVerification = &manualRefundVerification{actorID: actorID, outcome: req.Outcome, evidence: evidence}
	if req.Outcome == "success" {
		_, err := s.finalizePendingRefundSuccess(ctx, p)
		return err
	}
	_, err = s.finalizeRefundFailed(ctx, p, errors.New("gateway rejection verified by administrator"))
	return err
}

func (s *PaymentService) loadManualRefundPlan(ctx context.Context, orderID int64, attemptID string, settle bool) (*RefundPlan, error) {
	o, err := s.entClient.PaymentOrder.Get(ctx, orderID)
	if dbent.IsNotFound(err) {
		return nil, infraerrors.NotFound("NOT_FOUND", "order not found")
	}
	if err != nil {
		return nil, err
	}
	if o.RefundAttemptID == "" || (attemptID != "" && o.RefundAttemptID != attemptID) {
		return nil, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund attempt no longer belongs to this order")
	}
	var auditAction string
	switch o.Status {
	case OrderStatusRefundPending:
		auditAction = refundPendingAction(o.RefundAttemptID)
	case OrderStatusRefunding:
		if time.Since(o.UpdatedAt) < 2*time.Minute {
			return nil, infraerrors.Conflict("REFUND_IN_PROGRESS", "refund submission is still in progress")
		}
		submitted, err := s.refundWasSubmitted(ctx, o)
		if err != nil {
			return nil, err
		}
		if !submitted {
			return nil, infraerrors.Conflict("REFUND_NOT_SUBMITTED", "resume the prepared refund before reconciliation")
		}
		auditAction = refundSubmissionAudit + o.RefundAttemptID
	default:
		return nil, infraerrors.Conflict("REFUND_ALREADY_RESOLVED", "refund attempt is no longer pending")
	}
	prov, err := s.getRefundProvider(ctx, o)
	if err != nil {
		return nil, err
	}
	if _, ok := prov.(payment.RefundQueryProvider); ok {
		return nil, infraerrors.BadRequest("REFUND_QUERY_AVAILABLE", "verify this refund using its gateway query")
	}
	if err := validateProviderSnapshotMetadata(o, prov.ProviderKey(), providerMerchantIdentityMetadata(prov)); err != nil {
		return nil, err
	}
	detail, err := s.loadRefundAttemptDetail(ctx, o, auditAction)
	if err != nil {
		return nil, err
	}
	if o.Status == OrderStatusRefundPending && !detail.OutcomeUnknown {
		return nil, infraerrors.Conflict("REFUND_OUTCOME_NOT_UNKNOWN", "this refund cannot be reconciled manually")
	}
	if detail.PriorOrder == nil || !detail.DurablePreparation || !detail.DeductionHeld {
		return nil, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund preparation is incomplete")
	}
	if settle && o.Status == OrderStatusRefunding {
		o, err = s.recoverSubmittedRefund(ctx, o)
		if err != nil {
			return nil, err
		}
	}
	p := s.refundFinalizePlan(o)
	if err := verifyRefundAttemptAmounts(o, p, detail); err != nil {
		return nil, err
	}
	detail.applyTo(p)
	return p, nil
}

func writeManualRefundAudit(ctx context.Context, client *dbent.Client, p *RefundPlan) error {
	if p.manualVerification == nil {
		return nil
	}
	v := p.manualVerification
	value, err := json.Marshal(map[string]any{
		"attemptID": p.refundAttemptID, "outcome": v.outcome, "evidence": v.evidence,
		"gatewayAmount": formatGatewayRefundAmount(p.GatewayAmount, p.Order), "currency": PaymentOrderCurrency(p.Order),
		"orderNo": p.Order.OutTradeNo, "tradeNo": p.Order.PaymentTradeNo,
	})
	if err != nil {
		return err
	}
	_, err = client.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(p.OrderID, 10)).
		SetAction(refundAttemptAction("REFUND_MANUAL", p.refundAttemptID)).
		SetOperator(fmt.Sprintf("admin:%d", v.actorID)).SetDetail(string(value)).Save(ctx)
	return err
}
