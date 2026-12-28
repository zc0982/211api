package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/ent/paymentproviderinstance"
	"github.com/Wei-Shaw/sub2api/ent/predicate"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/provider"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/shopspring/decimal"
)

// --- Refund Flow ---

var createPaymentProviderFromInstance = provider.CreateProvider

// getOrderProviderInstance looks up the provider instance that processed this order.
// For legacy orders without provider_instance_id, it resolves only when the
// historical instance is uniquely identifiable from the stored order fields.
func (s *PaymentService) getOrderProviderInstance(ctx context.Context, o *dbent.PaymentOrder) (*dbent.PaymentProviderInstance, error) {
	if s == nil || s.entClient == nil || o == nil {
		return nil, nil
	}

	if snapshot := psOrderProviderSnapshot(o); snapshot != nil {
		return s.resolveSnapshotOrderProviderInstance(ctx, o, snapshot)
	}

	instIDStr := strings.TrimSpace(psStringValue(o.ProviderInstanceID))
	if instIDStr == "" {
		return s.resolveUniqueLegacyOrderProviderInstance(ctx, o)
	}

	instID, err := strconv.ParseInt(instIDStr, 10, 64)
	if err != nil {
		return nil, nil
	}
	return s.entClient.PaymentProviderInstance.Get(ctx, instID)
}

// getRefundOrderProviderInstance resolves the provider instance for refund paths.
// Refunds must be pinned to an explicit historical binding, so legacy
// "best-effort" provider guessing is intentionally not allowed here.
func (s *PaymentService) getRefundOrderProviderInstance(ctx context.Context, o *dbent.PaymentOrder) (*dbent.PaymentProviderInstance, error) {
	if s == nil || s.entClient == nil || o == nil {
		return nil, nil
	}

	if snapshot := psOrderProviderSnapshot(o); snapshot != nil {
		return s.resolveSnapshotOrderProviderInstance(ctx, o, snapshot)
	}

	instIDStr := strings.TrimSpace(psStringValue(o.ProviderInstanceID))
	if instIDStr == "" {
		return nil, nil
	}

	instID, err := strconv.ParseInt(instIDStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("order %d refund provider instance id is invalid: %s", o.ID, instIDStr)
	}
	inst, err := s.entClient.PaymentProviderInstance.Get(ctx, instID)
	if err != nil {
		if dbent.IsNotFound(err) {
			return nil, fmt.Errorf("order %d refund provider instance %s is missing", o.ID, instIDStr)
		}
		return nil, err
	}
	return inst, nil
}

func (s *PaymentService) resolveUniqueLegacyOrderProviderInstance(ctx context.Context, o *dbent.PaymentOrder) (*dbent.PaymentProviderInstance, error) {
	paymentType := payment.GetBasePaymentType(strings.TrimSpace(o.PaymentType))
	providerKey := strings.TrimSpace(psStringValue(o.ProviderKey))
	if providerKey != "" {
		instances, err := s.entClient.PaymentProviderInstance.Query().
			Where(paymentproviderinstance.ProviderKeyEQ(providerKey)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		matched := psFilterLegacyOrderProviderInstances(paymentType, instances)
		if len(matched) == 1 {
			return matched[0], nil
		}
		return nil, nil
	}

	if paymentType == "" {
		return nil, nil
	}

	instances, err := s.entClient.PaymentProviderInstance.Query().
		All(ctx)
	if err != nil {
		return nil, err
	}

	matched := psFilterLegacyOrderProviderInstances(paymentType, instances)
	if len(matched) == 1 {
		return matched[0], nil
	}
	return nil, nil
}

func psFilterLegacyOrderProviderInstances(orderPaymentType string, instances []*dbent.PaymentProviderInstance) []*dbent.PaymentProviderInstance {
	if len(instances) == 0 {
		return nil
	}
	if strings.TrimSpace(orderPaymentType) == "" {
		return instances
	}
	var matched []*dbent.PaymentProviderInstance
	for _, inst := range instances {
		if psLegacyOrderMatchesInstance(orderPaymentType, inst) {
			matched = append(matched, inst)
		}
	}
	return matched
}

func psLegacyOrderMatchesInstance(orderPaymentType string, inst *dbent.PaymentProviderInstance) bool {
	if inst == nil {
		return false
	}

	baseType := payment.GetBasePaymentType(strings.TrimSpace(orderPaymentType))
	instanceProviderKey := strings.TrimSpace(inst.ProviderKey)
	if baseType == "" {
		return false
	}

	if baseType == payment.TypeStripe {
		return instanceProviderKey == payment.TypeStripe
	}
	if instanceProviderKey == payment.TypeStripe {
		return false
	}
	if instanceProviderKey == baseType {
		return true
	}
	return payment.InstanceSupportsType(inst.SupportedTypes, baseType)
}

func (s *PaymentService) RequestRefund(ctx context.Context, oid, uid int64, reason string) error {
	o, err := s.validateRefundRequest(ctx, oid, uid)
	if err != nil {
		return err
	}
	u, err := s.userRepo.GetByID(ctx, o.UserID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}
	if u.Balance < o.Amount {
		return infraerrors.BadRequest("BALANCE_NOT_ENOUGH", "refund amount exceeds balance")
	}
	nr := strings.TrimSpace(reason)
	now := time.Now()
	by := fmt.Sprintf("%d", uid)
	c, err := s.entClient.PaymentOrder.Update().Where(paymentorder.IDEQ(oid), paymentorder.UserIDEQ(uid), paymentorder.StatusEQ(OrderStatusCompleted), paymentorder.OrderTypeEQ(payment.OrderTypeBalance)).SetStatus(OrderStatusRefundRequested).SetRefundRequestedAt(now).SetRefundRequestReason(nr).SetRefundRequestedBy(by).SetRefundAmount(o.Amount).Save(ctx)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	if c == 0 {
		return infraerrors.Conflict("CONFLICT", "order status changed")
	}
	s.writeAuditLog(ctx, oid, "REFUND_REQUESTED", fmt.Sprintf("user:%d", uid), map[string]any{"amount": o.Amount, "reason": nr})
	return nil
}

func (s *PaymentService) validateRefundRequest(ctx context.Context, oid, uid int64) (*dbent.PaymentOrder, error) {
	o, err := s.entClient.PaymentOrder.Get(ctx, oid)
	if err != nil {
		return nil, infraerrors.NotFound("NOT_FOUND", "order not found")
	}
	if o.UserID != uid {
		return nil, infraerrors.Forbidden("FORBIDDEN", "no permission")
	}
	if o.OrderType != payment.OrderTypeBalance {
		return nil, infraerrors.BadRequest("INVALID_ORDER_TYPE", "only balance orders can request refund")
	}
	if o.Status != OrderStatusCompleted {
		return nil, infraerrors.BadRequest("INVALID_STATUS", "only completed orders can request refund")
	}
	// Check provider instance allows user refund
	inst, err := s.getRefundOrderProviderInstance(ctx, o)
	if err != nil || inst == nil {
		return nil, infraerrors.Forbidden("USER_REFUND_DISABLED", "refund is not available for this order")
	}
	if !inst.AllowUserRefund {
		return nil, infraerrors.Forbidden("USER_REFUND_DISABLED", "user refund is not enabled for this provider")
	}
	return o, nil
}

func (s *PaymentService) PrepareRefund(ctx context.Context, oid int64, amt float64, reason string, force, deduct bool) (*RefundPlan, *RefundResult, error) {
	o, err := s.entClient.PaymentOrder.Get(ctx, oid)
	if err != nil {
		return nil, nil, infraerrors.NotFound("NOT_FOUND", "order not found")
	}
	// REFUND_PENDING 只能通过 QueryAndFinalizeRefund 收敛：重新发起会重复扣减并向网关重复退款。
	ok := []string{OrderStatusCompleted, OrderStatusRefundRequested, OrderStatusRefundFailed}
	refundableFailedOrder := o.Status == OrderStatusFailed && (isUnfulfilledWalletOrder(o) || isCapturedWalletOrder(o))
	refundablePartialOrder := o.Status == OrderStatusPartiallyRefunded && o.OrderType == payment.OrderTypeSubscription &&
		(o.BalanceAmount > 0 || o.SettledRefundAmount > 0)
	if !psSliceContains(ok, o.Status) && !refundableFailedOrder && !refundablePartialOrder {
		return nil, nil, infraerrors.BadRequest("INVALID_STATUS", "order status does not allow refund")
	}
	// Check provider instance allows admin refund
	if math.IsNaN(amt) || math.IsInf(amt, 0) {
		return nil, nil, infraerrors.BadRequest("INVALID_AMOUNT", "invalid refund amount")
	}
	maximum := subscriptionExternalAmount(paymentRefundableAmount(o), o.SettledRefundAmount)
	if amt <= 0 {
		amt = maximum
	}
	if roundAmount(amt) != amt {
		return nil, nil, infraerrors.BadRequest("INVALID_AMOUNT", "refund amount must be in whole USD cents")
	}
	orderCurrency := PaymentOrderCurrency(o)
	if maximum <= 0 || paymentAmountExceedsByMoreThanTolerance(amt, maximum, orderCurrency) {
		return nil, nil, infraerrors.BadRequest("REFUND_AMOUNT_EXCEEDED", "refund amount exceeds recharge")
	}
	walletRefund, ga := splitPaymentRefund(o, amt)
	if o.OrderType == payment.OrderTypeSubscription {
		if err := validateSubscriptionRefundGatewayAmount(o, amt, walletRefund, ga); err != nil {
			return nil, nil, err
		}
	}
	if ga > 0 || o.BalanceAmount == 0 {
		inst, instErr := s.getRefundOrderProviderInstance(ctx, o)
		if instErr != nil {
			slog.Warn("refund: provider instance lookup failed", "orderID", oid, "error", instErr)
			return nil, nil, infraerrors.InternalServer("PROVIDER_LOOKUP_FAILED", "failed to look up payment provider for this order")
		}
		if inst == nil || !inst.RefundEnabled {
			return nil, nil, infraerrors.Forbidden("REFUND_DISABLED", "refund is not enabled for this order's provider")
		}
	}
	rr := strings.TrimSpace(reason)
	if rr == "" && o.RefundRequestReason != nil {
		rr = *o.RefundRequestReason
	}
	if rr == "" {
		rr = fmt.Sprintf("refund order:%d", o.ID)
	}
	p := &RefundPlan{OrderID: oid, Order: o, RefundAmount: amt, GatewayAmount: ga, WalletRefund: walletRefund, Reason: rr, Force: force, DeductBalance: deduct, DeductionType: payment.DeductionTypeNone}
	if deduct && !isUnfulfilledWalletOrder(o) && o.SettledRefundAmount == 0 {
		if er := s.prepDeduct(ctx, o, p, force); er != nil {
			return nil, er, nil
		}
	}
	return p, nil, nil
}

func isUnfulfilledWalletOrder(o *dbent.PaymentOrder) bool {
	return o != nil && o.OrderType == payment.OrderTypeSubscription && o.PaidAt != nil &&
		o.CompletedAt == nil && (o.BalanceStatus == walletStatusReleased || o.BalanceStatus == walletStatusFrozen)
}

func isCapturedWalletOrder(o *dbent.PaymentOrder) bool {
	return o.BalanceAmount > 0 && o.BalanceStatus == walletStatusCaptured &&
		o.OrderType == payment.OrderTypeSubscription && o.PaidAt != nil
}

func paymentRefundableAmount(o *dbent.PaymentOrder) float64 {
	if o.BalanceAmount > 0 && (o.BalanceStatus == walletStatusReleased || o.BalanceStatus == walletStatusFrozen) {
		return subscriptionExternalAmount(o.Amount, o.BalanceAmount)
	}
	return o.Amount
}

func splitPaymentRefund(o *dbent.PaymentOrder, amount float64) (wallet, gateway float64) {
	if o.BalanceAmount <= 0 {
		currency := PaymentOrderCurrency(o)
		if o.OrderType != payment.OrderTypeSubscription {
			return 0, calculateGatewayRefundAmount(o.Amount, o.PayAmount, amount, currency)
		}
		former := calculateGatewayRefundAmount(o.Amount, o.PayAmount, o.SettledRefundAmount, currency)
		cumulative := decimal.NewFromFloat(o.SettledRefundAmount).Add(decimal.NewFromFloat(amount)).InexactFloat64()
		later := calculateGatewayRefundAmount(o.Amount, o.PayAmount, cumulative, currency)
		return 0, subscriptionExternalAmount(later, former)
	}
	var formerWallet float64
	if o.BalanceStatus == walletStatusCaptured || o.BalanceStatus == walletStatusRefunded {
		formerWallet = math.Min(o.SettledRefundAmount, o.BalanceAmount)
		wallet = math.Min(amount, subscriptionExternalAmount(o.BalanceAmount, formerWallet))
	}
	external := subscriptionExternalAmount(o.Amount, o.BalanceAmount)
	formerExternal := subscriptionExternalAmount(o.SettledRefundAmount, formerWallet)
	laterExternal := decimal.NewFromFloat(formerExternal).Add(decimal.NewFromFloat(subscriptionExternalAmount(amount, wallet)))
	if external > 0 && o.PayAmount > 0 {
		// Consecutive partial refunds share currency rounding. Pay the
		// difference between the two cumulative refund totals.
		ratio := decimal.NewFromFloat(o.PayAmount).Div(decimal.NewFromFloat(external))
		digits := int32(payment.CurrencyMaxFractionDigits(PaymentOrderCurrency(o)))
		gateway = laterExternal.Mul(ratio).Round(digits).
			Sub(decimal.NewFromFloat(formerExternal).Mul(ratio).Round(digits)).InexactFloat64()
	}
	return
}

func validateSubscriptionRefundGatewayAmount(o *dbent.PaymentOrder, amount, wallet, gateway float64) error {
	if subscriptionExternalAmount(amount, wallet) == 0 {
		return nil
	}
	if gateway <= 0 {
		return infraerrors.BadRequest("REFUND_BELOW_GATEWAY_UNIT", "cash portion rounds to zero in the gateway currency")
	}
	remaining := subscriptionExternalAmount(paymentRefundableAmount(o), o.SettledRefundAmount)
	if amount < remaining {
		_, finalGateway := splitPaymentRefund(o, remaining)
		if gateway >= finalGateway {
			return infraerrors.BadRequest("REFUND_REQUIRES_FULL_AMOUNT", "submit a full refund to return all remaining gateway funds")
		}
	}
	if o.PaymentTradeNo == "" {
		return infraerrors.BadRequest("REFUND_DISABLED", "gateway transaction reference is missing")
	}
	return nil
}

func (s *PaymentService) prepDeduct(ctx context.Context, o *dbent.PaymentOrder, p *RefundPlan, force bool) *RefundResult {
	if o.OrderType == payment.OrderTypeSubscription {
		p.DeductionType = payment.DeductionTypeSubscription
		if o.SubscriptionGroupID != nil && o.SubscriptionDays != nil {
			p.SubDaysToDeduct = *o.SubscriptionDays
			sub, err := s.subscriptionSvc.GetActiveSubscription(ctx, o.UserID, *o.SubscriptionGroupID)
			if err == nil && sub != nil {
				p.SubscriptionID = sub.ID
			} else if !force {
				return &RefundResult{Success: false, Warning: "cannot find active subscription for deduction, use force", RequireForce: true}
			}
		}
		return nil
	}
	u, err := s.userRepo.GetByID(ctx, o.UserID)
	if err != nil {
		if !force {
			return &RefundResult{Success: false, Warning: "cannot fetch user balance, use force", RequireForce: true}
		}
		return nil
	}
	p.DeductionType = payment.DeductionTypeBalance
	if u.Balance < p.RefundAmount && !force {
		return &RefundResult{Success: false, Warning: "user balance is insufficient for deduction, use force", RequireForce: true}
	}
	p.BalanceToDeduct = math.Max(0, math.Min(p.RefundAmount, u.Balance))
	return nil
}

type availableBalanceDeductor interface {
	DeductAvailableBalance(ctx context.Context, id int64, amount float64) (float64, error)
}

var ErrRechargeRefundWalletHeld = infraerrors.Conflict("RECHARGE_REFUND_WALLET_HELD", "settle frozen funds or refund recoverable subscription balance before refunding this recharge")

type rechargeRefundDeductor interface {
	DeductAvailableBalanceForRechargeRefund(ctx context.Context, id int64, amount, principal float64, deduct bool) (float64, float64, error)
}

func (s *PaymentService) claimRechargeRefund(ctx context.Context, p *RefundPlan, repo rechargeRefundDeductor) error {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	if err := claimRefundOrder(txCtx, tx.Client(), p); err != nil {
		return err
	}
	unreconciled, err := tx.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(p.OrderID, 10)),
		paymentauditlog.ActionIn("REFUND_ROLLBACK_FAILED", refundRestoreFailureAction(p.Order.RefundAttemptID))).Exist(ctx)
	if err != nil {
		return err
	}
	if unreconciled {
		return infraerrors.Conflict("REFUND_DEDUCTION_UNRESOLVED", "previous refund deduction requires reconciliation")
	}
	deduct := p.DeductBalance || p.DeductionType == payment.DeductionTypeBalance
	principal := math.Min(p.RefundAmount, paymentOrderAmountWithoutBonus(p.Order))
	p.BalanceToDeduct, p.principalDeducted, err = repo.DeductAvailableBalanceForRechargeRefund(txCtx, p.Order.UserID, p.RefundAmount, principal, deduct)
	if errors.Is(err, ErrUserNotFound) && p.Force {
		// The user has no active wallet. Preserve the existing administrator
		// override for returning cash to users whose account was deleted.
		err = nil
	}
	if err != nil {
		return err
	}
	if !deduct {
		p.balanceToRestoreAsGift = p.BalanceToDeduct
	} else if !p.Force && p.BalanceToDeduct < p.RefundAmount {
		return infraerrors.Conflict("REFUND_BALANCE_CHANGED", "balance changed before the recharge deduction")
	}
	p.DeductionType = payment.DeductionTypeBalance
	if err := recordPreparedRefund(txCtx, tx.Client(), p); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if p.BalanceToDeduct > 0 {
		s.invalidatePaymentWallet(ctx, p.Order.UserID)
	}
	return nil
}

// The version on the prepared order also fences immediate requests that
// saw the same status before another refund was started and rolled back.
func claimRefundOrder(ctx context.Context, client *dbent.Client, p *RefundPlan) error {
	attempt, err := GenerateRedeemCode()
	if err != nil {
		return err
	}
	count, err := client.PaymentOrder.Update().Where(
		paymentorder.IDEQ(p.OrderID), paymentorder.StatusEQ(p.Order.Status),
		paymentorder.RefundAttemptIDEQ(p.Order.RefundAttemptID),
		paymentorder.PayAmountEQ(p.Order.PayAmount),
		paymentorder.PaymentTradeNoEQ(p.Order.PaymentTradeNo),
		paymentorder.BalanceStatusEQ(p.Order.BalanceStatus),
		paymentorder.SettledRefundAmountEQ(p.Order.SettledRefundAmount),
	).SetStatus(OrderStatusRefunding).SetRefundAttemptID(attempt).Save(ctx)
	if err != nil {
		return err
	}
	if count != 1 {
		return infraerrors.Conflict("CONFLICT", "order refund state changed")
	}
	p.refundAttemptID = attempt
	return nil
}

func pendingRefundAttempt(p *RefundPlan) predicate.PaymentOrder {
	order := p.Order
	return paymentorder.And(
		paymentorder.IDEQ(order.ID),
		paymentorder.StatusEQ(OrderStatusRefundPending),
		paymentorder.RefundAttemptIDEQ(order.RefundAttemptID),
		paymentorder.RefundAmountEQ(order.RefundAmount),
		paymentorder.PayAmountEQ(order.PayAmount),
		paymentorder.PaymentTradeNoEQ(order.PaymentTradeNo),
		paymentorder.BalanceAmountEQ(order.BalanceAmount),
		paymentorder.BalanceStatusEQ(order.BalanceStatus),
		paymentorder.SettledRefundAmountEQ(order.SettledRefundAmount),
	)
}

func refundingAttempt(p *RefundPlan) predicate.PaymentOrder {
	return paymentorder.And(paymentorder.StatusEQ(OrderStatusRefunding),
		paymentorder.RefundAttemptIDEQ(p.refundAttemptID),
		paymentorder.SettledRefundAmountEQ(p.Order.SettledRefundAmount))
}

func refundPendingAction(attemptID string) string {
	if attemptID == "" {
		return "REFUND_PENDING" // Legacy pending rows have no attempt identifier.
	}
	return "REFUND_PENDING:" + attemptID
}

func refundAttemptAction(action, attemptID string) string {
	if attemptID == "" {
		return action
	}
	return action + ":" + attemptID
}

func refundGatewayFailureAction(attemptID string) string {
	if attemptID == "" {
		return "REFUND_GATEWAY_FAILED"
	}
	return refundAttemptAction("REFUND_REJECTED", attemptID)
}

func refundRestoreFailureAction(attemptID string) string {
	if attemptID == "" {
		return "REFUND_ROLLBACK_FAILED"
	}
	return refundAttemptAction("REFUND_RESTORE", attemptID)
}

func (s *PaymentService) hasUnreconciledRefundDeduction(ctx context.Context, p *RefundPlan) bool {
	return s.hasAuditLog(ctx, p.OrderID, "REFUND_ROLLBACK_FAILED") ||
		(p.Order.RefundAttemptID != "" && s.hasAuditLog(ctx, p.OrderID, refundRestoreFailureAction(p.Order.RefundAttemptID)))
}

func (s *PaymentService) deductAvailableBalance(ctx context.Context, userID int64, amount float64) (float64, error) {
	repo, ok := s.userRepo.(availableBalanceDeductor)
	if !ok {
		return 0, errors.New("user repository does not support available balance deduction")
	}
	return repo.DeductAvailableBalance(ctx, userID, amount)
}

// invalidateRefundBalanceCache 退款扣减或归还余额后失效计费缓存，否则网关在缓存 TTL 内仍按旧余额放行。
func (s *PaymentService) invalidateRefundBalanceCache(ctx context.Context, userID int64) {
	if s.redeemService == nil {
		return
	}
	s.redeemService.invalidateRedeemCaches(ctx, userID, &RedeemCode{Type: RedeemTypeBalance})
}

func (s *PaymentService) ExecuteRefund(ctx context.Context, p *RefundPlan) (*RefundResult, error) {
	if repo, ok := s.userRepo.(rechargeRefundDeductor); ok && p.Order.OrderType == payment.OrderTypeBalance {
		if err := s.claimRechargeRefund(ctx, p, repo); err != nil {
			return nil, err
		}
		return s.executePreparedRefund(ctx, p)
	}
	if p.Order.OrderType == payment.OrderTypeSubscription {
		return s.executeSubscriptionWalletRefund(ctx, p)
	}
	if err := claimRefundOrder(ctx, s.entClient, p); err != nil {
		return nil, err
	}
	if p.DeductionType == payment.DeductionTypeBalance && p.BalanceToDeduct > 0 {
		// Skip balance deduction on retry if previous attempt already deducted
		// but failed to roll back (REFUND_ROLLBACK_FAILED in audit log).
		if !s.hasUnreconciledRefundDeduction(ctx, p) {
			deducted, err := s.deductAvailableBalance(ctx, p.Order.UserID, p.BalanceToDeduct)
			if err != nil {
				s.restoreStatus(ctx, p)
				return nil, fmt.Errorf("deduction: %w", err)
			}
			p.BalanceToDeduct = deducted
			s.invalidateRefundBalanceCache(ctx, p.Order.UserID)
		} else {
			slog.Warn("skipping balance deduction on retry (previous rollback failed)", "orderID", p.OrderID)
			p.BalanceToDeduct = 0
		}
	}
	if p.DeductionType == payment.DeductionTypeSubscription && p.SubDaysToDeduct > 0 && p.SubscriptionID > 0 {
		if !s.hasUnreconciledRefundDeduction(ctx, p) {
			_, err := s.subscriptionSvc.ExtendSubscription(ctx, p.SubscriptionID, -p.SubDaysToDeduct)
			if err != nil {
				if errors.Is(err, ErrAdjustWouldExpire) {
					// Deduction would expire the subscription — revoke it entirely
					slog.Info("subscription deduction would expire, revoking", "orderID", p.OrderID, "subID", p.SubscriptionID, "days", p.SubDaysToDeduct)
					if revokeErr := s.subscriptionSvc.RevokeSubscription(ctx, p.SubscriptionID); revokeErr != nil {
						s.restoreStatus(ctx, p)
						return nil, fmt.Errorf("revoke subscription: %w", revokeErr)
					}
				} else {
					// Other errors (DB failure, not found) — abort refund
					s.restoreStatus(ctx, p)
					return nil, fmt.Errorf("deduct subscription days: %w", err)
				}
			}
		} else {
			slog.Warn("skipping subscription deduction on retry (previous rollback failed)", "orderID", p.OrderID)
			p.SubDaysToDeduct = 0
		}
	}
	resp, err := s.gwRefund(ctx, p)
	if err != nil {
		return s.handleGwFail(ctx, p, err)
	}
	return s.finishRefund(ctx, p, resp)
}

func (s *PaymentService) executeSubscriptionWalletRefund(ctx context.Context, p *RefundPlan) (*RefundResult, error) {
	if err := validateSubscriptionRefundGatewayAmount(p.Order, p.RefundAmount, p.WalletRefund, p.GatewayAmount); err != nil {
		return nil, err
	}
	if p.GatewayAmount > 0 {
		if err := s.prepareSubscriptionRefund(ctx, p); err != nil {
			return nil, err
		}
		return s.executePreparedRefund(ctx, p)
	}

	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := claimRefundOrder(ctx, tx.Client(), p); err != nil {
		return nil, err
	}
	result, err := s.markRefundOkTx(dbent.NewTxContext(ctx, tx), tx.Client(), p)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidateWalletRefundCaches(ctx, p)
	return result, nil
}

func (s *PaymentService) invalidateWalletRefundCaches(ctx context.Context, p *RefundPlan) {
	s.invalidatePaymentWallet(ctx, p.Order.UserID)
	if s.subscriptionSvc != nil && p.SubDaysToDeduct > 0 && p.Order.SubscriptionGroupID != nil {
		if err := s.subscriptionSvc.invalidateSubscriptionCaches(p.Order.UserID, *p.Order.SubscriptionGroupID); err != nil {
			slog.Error("invalidate wallet refund subscription", "orderID", p.OrderID, "error", err)
		}
	}
}

func (s *PaymentService) gwRefund(ctx context.Context, p *RefundPlan) (*payment.RefundResponse, error) {
	if p.Order.BalanceAmount > 0 && p.GatewayAmount <= 0 {
		return &payment.RefundResponse{Status: payment.ProviderStatusSuccess}, nil
	}
	if p.Order.PaymentTradeNo == "" {
		s.writeAuditLog(ctx, p.Order.ID, "REFUND_NO_TRADE_NO", "admin", map[string]any{"detail": "skipped"})
		return &payment.RefundResponse{Status: payment.ProviderStatusSuccess}, nil
	}

	// Use the exact provider instance that created this order, not a random one
	// from the registry. Each instance has its own merchant credentials.
	prov, err := s.getRefundProvider(ctx, p.Order)
	if err != nil {
		return nil, fmt.Errorf("get refund provider: %w", err)
	}
	if err := validateProviderSnapshotMetadata(p.Order, prov.ProviderKey(), providerMerchantIdentityMetadata(prov)); err != nil {
		s.writeAuditLog(ctx, p.Order.ID, "REFUND_PROVIDER_METADATA_MISMATCH", "admin", map[string]any{
			"detail": err.Error(),
		})
		return nil, err
	}
	request := paymentRefundRequest(p)
	lookupID := ""
	if identifier, ok := prov.(payment.RefundRequestIdentifier); ok {
		lookupID = identifier.RefundRequestID(request)
	}
	sentAt, err := s.recordRefundSubmission(ctx, p, lookupID, refundReplayBinding(prov))
	if err != nil {
		return nil, err
	}

	sendCtx, cancel := context.WithDeadline(ctx, sentAt.Add(refundSubmissionTimeout))
	defer cancel()
	return sendGatewayRefund(sendCtx, p, prov, request, lookupID)
}

func paymentRefundRequest(p *RefundPlan) payment.RefundRequest {
	return payment.RefundRequest{
		TradeNo: p.Order.PaymentTradeNo, OrderID: p.Order.OutTradeNo,
		Amount: formatGatewayRefundAmount(p.GatewayAmount, p.Order),
		Reason: p.Reason, Sequence: refundPaymentSequence(p.Order), AttemptID: p.refundAttemptID,
	}
}

func sendGatewayRefund(ctx context.Context, p *RefundPlan, prov payment.Provider, request payment.RefundRequest, lookupID string) (*payment.RefundResponse, error) {
	if ctx.Err() != nil {
		p.gatewayOutcomeUnknown = true
		return &payment.RefundResponse{Status: payment.ProviderStatusPending, RefundID: lookupID}, nil
	}
	finishProviderCall := servertiming.ObserveDependency(ctx, "payment")
	resp, refundErr := prov.Refund(ctx, request)
	finishProviderCall()
	var evidenceConflict *payment.RefundEvidenceConflict
	if errors.As(refundErr, &evidenceConflict) {
		p.gatewayOutcomeUnknown = true
		return &payment.RefundResponse{Status: payment.ProviderStatusPending, EvidenceConflict: evidenceConflict}, nil
	}
	if resp != nil {
		switch strings.TrimSpace(resp.Status) {
		case payment.ProviderStatusSuccess, payment.ProviderStatusRefunded, payment.ProviderStatusFailed, payment.ProviderStatusPending:
			if lookupID == "" || resp.RefundID == "" || resp.RefundID == lookupID {
				if resp.RefundID == "" {
					resp.RefundID = lookupID
				}
				return resp, nil
			}
			p.gatewayOutcomeUnknown = true
			return &payment.RefundResponse{Status: payment.ProviderStatusPending, EvidenceConflict: &payment.RefundEvidenceConflict{
				Provider: prov.ProviderKey(), RefundID: resp.RefundID, TradeNo: request.TradeNo, Status: resp.Status,
			}}, nil
		}
	}
	if errors.Is(refundErr, payment.ErrRefundRejected) {
		return nil, refundErr
	}
	p.gatewayOutcomeUnknown = true
	slog.Warn("gateway refund outcome unknown", "orderID", p.OrderID, "attempt", p.refundAttemptID)
	return &payment.RefundResponse{Status: payment.ProviderStatusPending, RefundID: lookupID}, nil
}

const refundSubmissionAudit = "REFUND_SENT:"

func (s *PaymentService) recordRefundSubmission(ctx context.Context, p *RefundPlan, refundID, replayBinding string) (time.Time, error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.PaymentOrder.UpdateOneID(p.OrderID).Where(refundingAttempt(p)).
		SetRefundAmount(p.RefundAmount).SetRefundReason(p.Reason).SetForceRefund(p.Force).Save(ctx); err != nil {
		if dbent.IsNotFound(err) {
			return time.Time{}, errRefundSubmissionClaimed
		}
		return time.Time{}, err
	}
	sent, err := tx.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(p.OrderID, 10)),
		paymentauditlog.ActionEQ(refundSubmissionAudit+p.refundAttemptID)).Exist(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if sent {
		return time.Time{}, errRefundSubmissionClaimed
	}
	detail := refundAttemptDetail(p, refundID)
	detail.ReplayBinding = replayBinding
	data, err := json.Marshal(detail)
	if err != nil {
		return time.Time{}, err
	}
	sentLog, err := tx.PaymentAuditLog.Create().SetOrderID(strconv.FormatInt(p.OrderID, 10)).
		SetOperator("admin").SetAction(refundSubmissionAudit + p.refundAttemptID).SetDetail(string(data)).Save(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if p.durablePreparation {
		if err := createPaymentAuditLogTx(ctx, tx.Client(), p.OrderID,
			refundLookupStartAudit+refundInitialSubmissionLookup(p.refundAttemptID), nil); err != nil {
			return time.Time{}, err
		}
	}
	return sentLog.CreatedAt, tx.Commit()
}

func refundPaymentSequence(o *dbent.PaymentOrder) string {
	if o.BalanceAmount == 0 || o.SettledRefundAmount == 0 {
		return ""
	}
	return strconv.FormatFloat(o.SettledRefundAmount*100, 'f', 0, 64)
}

func formatGatewayRefundAmount(amount float64, order *dbent.PaymentOrder) string {
	return payment.FormatAmountForCurrency(amount, PaymentOrderCurrency(order))
}

func validateRefundProviderResponse(resp *payment.RefundResponse) error {
	if resp == nil {
		return fmt.Errorf("payment refund response missing")
	}
	status := strings.TrimSpace(resp.Status)
	switch status {
	case payment.ProviderStatusSuccess, payment.ProviderStatusRefunded, payment.ProviderStatusPending:
		return nil
	case payment.ProviderStatusFailed:
		return fmt.Errorf("payment refund failed: status %s", status)
	default:
		return fmt.Errorf("payment refund returned unknown status: %s", status)
	}
}

func (s *PaymentService) finishRefund(ctx context.Context, p *RefundPlan, resp *payment.RefundResponse) (*RefundResult, error) {
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if p.durablePreparation && p.Order.PaymentTradeNo != "" {
		lookup := refundInitialSubmissionLookup(p.refundAttemptID)
		receipt := resp
		if p.gatewayOutcomeUnknown && (resp == nil || resp.EvidenceConflict == nil) {
			receipt = nil
		}
		if err := s.saveRefundLookupReceipt(finalCtx, p, lookup, OrderStatusRefunding, receipt); err != nil {
			return nil, err
		}
	}
	if resp != nil {
		if err := s.recordRefundTerminal(finalCtx, p, resp, OrderStatusRefunding); err != nil {
			return nil, err
		}
	}
	if err := validateRefundProviderResponse(resp); err != nil {
		return s.handleGwFail(finalCtx, p, err)
	}
	switch strings.TrimSpace(resp.Status) {
	case payment.ProviderStatusSuccess, payment.ProviderStatusRefunded:
		return s.markRefundOk(finalCtx, p)
	case payment.ProviderStatusPending:
		result, err := s.markRefundPending(finalCtx, p, resp)
		if err == nil && resp.EvidenceConflict != nil {
			return nil, refundEvidenceConflictError()
		}
		return result, err
	default:
		return s.handleGwFail(finalCtx, p, fmt.Errorf("payment refund returned unknown status: %s", strings.TrimSpace(resp.Status)))
	}
}

func (s *PaymentService) QueryAndFinalizeRefund(ctx context.Context, oid int64) (*RefundResult, error) {
	o, err := s.entClient.PaymentOrder.Get(ctx, oid)
	if err != nil {
		return nil, infraerrors.NotFound("NOT_FOUND", "order not found")
	}
	if o.Status == OrderStatusRefunding && o.RefundAttemptID != "" {
		submitted, err := s.refundWasSubmitted(ctx, o)
		if err != nil {
			return nil, err
		}
		if !submitted {
			plan, err := s.preparedRefundPlan(ctx, o)
			if err != nil {
				return nil, err
			}
			return s.executePreparedRefund(ctx, plan)
		}
		sent, err := s.loadRefundAttemptDetail(ctx, o, refundSubmissionAudit+o.RefundAttemptID)
		if err != nil {
			return nil, err
		}
		if time.Since(sent.requestedAt) < refundSubmissionRecoveryWait {
			return &RefundResult{Warning: "refund submission is still in progress"}, nil
		}
		o, err = s.recoverSubmittedRefund(ctx, o, sent)
		if err != nil {
			return nil, err
		}
	}
	if o.Status != OrderStatusRefundPending {
		return nil, infraerrors.BadRequest("INVALID_STATUS", "only refund pending orders can be finalized")
	}

	pendingDetail, err := s.latestRefundPendingDetail(ctx, o)
	if err != nil {
		return nil, err
	}
	plan := s.refundFinalizePlan(o)
	if err := verifyRefundAttemptAmounts(o, plan, pendingDetail); err != nil {
		return nil, err
	}
	switch {
	case pendingDetail.DeductionHeld:
		pendingDetail.applyTo(plan)
	case !pendingDetail.DeductionRollbackOK:
		plan.BalanceToDeduct = 0
		plan.SubDaysToDeduct = 0
	case o.OrderType == payment.OrderTypeSubscription:
		if early := s.prepDeduct(ctx, o, plan, true); early != nil {
			return early, nil
		}
	}
	var evidence refundLookupEvidence
	if pendingDetail.DurablePreparation {
		terminal, err := refundTerminalAuditLookup(ctx, s.entClient, plan)
		if err != nil {
			return nil, err
		}
		if terminal != nil {
			return s.settleKnownRefund(ctx, plan, terminal.Status)
		}
		evidence, err = readRefundLookupEvidence(ctx, s.entClient, plan)
		if err != nil {
			return nil, err
		}
		if evidence.terminal != nil {
			observed := &payment.RefundResponse{Status: evidence.terminal.Status, RefundID: evidence.terminal.RefundID}
			if err := s.recordRefundTerminal(ctx, plan, observed, OrderStatusRefundPending); err != nil {
				return nil, err
			}
			return s.settleKnownRefund(ctx, plan, observed.Status)
		}
	}

	prov, err := s.getRefundProvider(ctx, o)
	if err != nil {
		return nil, fmt.Errorf("get refund provider: %w", err)
	}
	if err := validateProviderSnapshotMetadata(o, prov.ProviderKey(), providerMerchantIdentityMetadata(prov)); err != nil {
		return nil, err
	}
	queryProvider, ok := prov.(payment.RefundQueryProvider)
	if !ok {
		return nil, infraerrors.BadRequest("REFUND_QUERY_UNSUPPORTED", "this payment provider does not support refund status query; please verify manually")
	}

	lookupID := pendingDetail.RefundID
	if lookupID == "" {
		lookupID = evidence.pendingID
	}
	if pendingDetail.OutcomeUnknown && lookupID == "" {
		lookupID, err = refundObservedID(ctx, s.entClient, plan)
		if err != nil {
			return nil, err
		}
	}
	resp, err := s.queryRefundAttempt(ctx, plan, queryProvider, lookupID, pendingDetail.requestedAt, false)
	if err != nil {
		return nil, err
	}
	if status := refundTerminalStatus(resp); status != "" {
		return s.settleKnownRefund(ctx, plan, status)
	}
	if strings.TrimSpace(resp.Status) != payment.ProviderStatusPending {
		return nil, fmt.Errorf("payment refund query returned unknown status: %s", strings.TrimSpace(resp.Status))
	}
	if evidence.conflicting {
		return nil, refundEvidenceConflictError()
	}
	if pendingDetail.OutcomeUnknown && pendingDetail.DurablePreparation && lookupID == "" && resp.AttemptNotFound {
		return s.replayPendingRefund(ctx, plan, prov)
	}
	return &RefundResult{Warning: "gateway refund is still pending confirmation"}, nil
}

func (s *PaymentService) finalizePendingRefundSuccess(ctx context.Context, p *RefundPlan) (_ *RefundResult, err error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin refund finalization: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	txCtx := dbent.NewTxContext(ctx, tx)

	claimed, err := tx.PaymentOrder.Update().
		Where(pendingRefundAttempt(p)).
		SetStatus(OrderStatusRefunding).
		Save(txCtx)
	if err != nil {
		return nil, fmt.Errorf("claim pending refund: %w", err)
	}
	if claimed == 0 {
		return nil, infraerrors.Conflict("CONFLICT", "order status changed")
	}

	if err := s.applyRefundFinalDeduction(txCtx, p); err != nil {
		return nil, err
	}
	result, err := s.markRefundOkTx(txCtx, tx.Client(), p)
	if err != nil {
		return nil, err
	}
	if err := writeManualRefundAudit(txCtx, tx.Client(), p); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit refund finalization: %w", err)
	}
	if !p.deductionHeld && p.DeductionType == payment.DeductionTypeBalance && p.BalanceToDeduct > 0 {
		s.invalidateRefundBalanceCache(ctx, p.Order.UserID)
	}
	if p.durablePreparation || p.Order.BalanceAmount > 0 {
		s.invalidateWalletRefundCaches(ctx, p)
	}
	return result, nil
}

func (s *PaymentService) refundFinalizePlan(o *dbent.PaymentOrder) *RefundPlan {
	refundAmount := o.RefundAmount
	walletRefund, gatewayAmount := splitPaymentRefund(o, refundAmount)
	reason := strings.TrimSpace(psStringValue(o.RefundReason))
	if reason == "" {
		reason = fmt.Sprintf("refund order:%d", o.ID)
	}
	return &RefundPlan{
		OrderID:         o.ID,
		Order:           o,
		RefundAmount:    refundAmount,
		GatewayAmount:   gatewayAmount,
		WalletRefund:    walletRefund,
		refundAttemptID: o.RefundAttemptID,
		Reason:          reason,
		Force:           o.ForceRefund,
		DeductBalance:   true,
		DeductionType:   payment.DeductionTypeBalance,
		BalanceToDeduct: func() float64 {
			if o.OrderType == payment.OrderTypeBalance {
				return refundAmount
			}
			return 0
		}(),
	}
}

func (s *PaymentService) applyRefundFinalDeduction(ctx context.Context, p *RefundPlan) error {
	if p.deductionHeld || p.Order.BalanceAmount > 0 {
		// 进入 pending 时扣减已保留，终态成功无需再扣。
		return nil
	}
	if p.DeductionType == payment.DeductionTypeBalance && p.BalanceToDeduct > 0 {
		var deducted float64
		var err error
		if repo, ok := s.userRepo.(rechargeRefundDeductor); ok && p.Order.OrderType == payment.OrderTypeBalance {
			principal := math.Min(p.RefundAmount, paymentOrderAmountWithoutBonus(p.Order))
			deducted, _, err = repo.DeductAvailableBalanceForRechargeRefund(ctx, p.Order.UserID, p.BalanceToDeduct, principal, true)
		} else {
			deducted, err = s.deductAvailableBalance(ctx, p.Order.UserID, p.BalanceToDeduct)
		}
		if err != nil {
			return fmt.Errorf("deduction: %w", err)
		}
		p.BalanceToDeduct = deducted
	}
	if p.Order.BalanceAmount == 0 && p.DeductionType == payment.DeductionTypeSubscription && p.SubDaysToDeduct > 0 && p.SubscriptionID > 0 {
		if _, err := s.subscriptionSvc.ExtendSubscription(ctx, p.SubscriptionID, -p.SubDaysToDeduct); err != nil {
			if errors.Is(err, ErrAdjustWouldExpire) {
				if revokeErr := s.subscriptionSvc.RevokeSubscription(ctx, p.SubscriptionID); revokeErr != nil {
					return fmt.Errorf("revoke subscription: %w", revokeErr)
				}
			} else {
				return fmt.Errorf("deduct subscription days: %w", err)
			}
		}
	}
	return nil
}

// finalizeRefundFailed 将 REFUND_PENDING 收敛为 REFUND_FAILED，并归还进入 pending 时保留的扣减。
// 认领状态、归还扣减与审计在同一事务内完成：两者分开提交时，进程在中间退出会留下
// 已失败但扣减未归还、且没有 REFUND_ROLLBACK_FAILED 标记的订单，重试退款会再扣一次。
func (s *PaymentService) finalizeRefundFailed(ctx context.Context, p *RefundPlan, gErr error) (*RefundResult, error) {
	warning := "gateway refund failed: " + psErrMsg(gErr)
	returnErr, err := s.finalizeRefundFailedTx(ctx, p, gErr, nil)
	if err != nil {
		return nil, err
	}
	if returnErr == nil {
		if p.deductionHeld && p.DeductionType == payment.DeductionTypeBalance && p.BalanceToDeduct > 0 {
			s.invalidateRefundBalanceCache(ctx, p.Order.UserID)
		}
		return &RefundResult{Success: false, Warning: warning}, nil
	}

	if p.manualVerification != nil {
		return nil, fmt.Errorf("restore manually rejected refund: %w", returnErr)
	}
	// 归还失败（整个事务已回滚，订单仍为 REFUND_PENDING）：仍收敛为 REFUND_FAILED，
	// 并同事务写入 REFUND_ROLLBACK_FAILED，使重试退款跳过扣减，避免二次扣减。
	slog.Error("[CRITICAL] refund failed but held deduction could not be returned", "orderID", p.OrderID, "error", returnErr)
	if _, err := s.finalizeRefundFailedTx(ctx, p, gErr, returnErr); err != nil {
		return nil, err
	}
	return &RefundResult{Success: false, Warning: warning + "; refund deduction rollback failed"}, nil
}

// finalizeRefundFailedTx 在单个事务内认领 REFUND_PENDING → REFUND_FAILED。rollbackErr 为 nil 时同事务
// 归还保留的扣减，归还失败则回滚整个事务并通过 returnErr 返回；rollbackErr 非 nil 时不再归还，
// 改为同事务记录 REFUND_ROLLBACK_FAILED。
func (s *PaymentService) finalizeRefundFailedTx(ctx context.Context, p *RefundPlan, gErr, rollbackErr error) (returnErr error, err error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin refund failure finalization: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	txCtx := dbent.NewTxContext(ctx, tx)

	update := tx.PaymentOrder.Update().Where(pendingRefundAttempt(p))
	if p.manualVerification != nil {
		p.priorOrder.restore(update.Mutation())
	} else {
		update.SetStatus(OrderStatusRefundFailed).SetFailedAt(time.Now()).SetFailedReason(psErrMsg(gErr))
	}
	claimed, err := update.Save(txCtx)
	if err != nil {
		return nil, fmt.Errorf("mark refund failed: %w", err)
	}
	if claimed == 0 {
		return nil, infraerrors.Conflict("CONFLICT", "order status changed")
	}

	if p.deductionHeld && rollbackErr == nil {
		if err := s.returnHeldRefundDeduction(txCtx, p); err != nil {
			return err, nil
		}
	}
	if rollbackErr != nil {
		if err := createPaymentAuditLogTx(txCtx, tx.Client(), p.OrderID, refundRestoreFailureAction(p.refundAttemptID), map[string]any{
			"gatewayError":    psErrMsg(gErr),
			"rollbackError":   psErrMsg(rollbackErr),
			"balanceDeducted": p.BalanceToDeduct,
			"subDaysDeducted": p.SubDaysToDeduct,
		}); err != nil {
			return nil, err
		}
	}
	failureAction := refundAttemptAction("REFUND_FAILED", p.refundAttemptID)
	if err := createPaymentAuditLogTx(txCtx, tx.Client(), p.OrderID, failureAction, map[string]any{"detail": psErrMsg(gErr), "attemptID": p.refundAttemptID, "refundAmount": p.RefundAmount, "gatewayRefund": p.GatewayAmount}); err != nil {
		return nil, err
	}
	if err := writeManualRefundAudit(txCtx, tx.Client(), p); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit refund failure finalization: %w", err)
	}
	committed = true
	return nil, nil
}

// returnHeldRefundDeduction 归还进入 REFUND_PENDING 时保留的扣减；ctx 携带事务时随事务提交或回滚。
func (s *PaymentService) returnHeldRefundDeduction(ctx context.Context, p *RefundPlan) error {
	if p.Order.BalanceAmount > 0 || p.deferSubscriptionDeduction {
		return nil
	}
	if p.DeductionType == payment.DeductionTypeBalance && p.BalanceToDeduct > 0 {
		if err := s.restoreRechargeRefundBalance(ctx, p); err != nil {
			return fmt.Errorf("return held balance deduction: %w", err)
		}
	}
	if p.DeductionType == payment.DeductionTypeSubscription && p.SubDaysToDeduct > 0 && p.SubscriptionID > 0 {
		if _, err := s.subscriptionSvc.ExtendSubscription(ctx, p.SubscriptionID, p.SubDaysToDeduct); err != nil {
			return fmt.Errorf("return held subscription deduction: %w", err)
		}
	}
	return nil
}

func (s *PaymentService) restoreRechargeRefundBalance(ctx context.Context, p *RefundPlan) error {
	if _, ok := s.userRepo.(rechargeRefundDeductor); !ok {
		return s.userRepo.UpdateBalance(ctx, p.Order.UserID, p.BalanceToDeduct)
	}
	client := s.entClient
	if tx := dbent.TxFromContext(ctx); tx != nil {
		client = tx.Client()
	}
	credited, err := dbent.CreditWallet(ctx, client, p.Order.UserID, p.BalanceToDeduct, p.principalDeducted, false)
	if err != nil {
		return err
	}
	if !credited {
		return ErrUserNotFound
	}
	return nil
}

func createPaymentAuditLogTx(ctx context.Context, client *dbent.Client, oid int64, action string, detail map[string]any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("marshal %s audit: %w", action, err)
	}
	if _, err := client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(oid, 10)).
		SetAction(action).
		SetDetail(string(raw)).
		SetOperator("admin").
		Save(ctx); err != nil {
		return fmt.Errorf("write %s audit: %w", action, err)
	}
	return nil
}

// refundPendingAuditDetail 记录在 REFUND_PENDING 审计日志中。DeductionHeld 为 true 表示
// 进入 pending 时扣减被保留；旧记录没有该字段，扣减已在 pending 时归还（DeductionRollbackOK）。
type refundPendingAuditDetail struct {
	Origin                     *refundAttemptOrigin `json:"origin,omitempty"`
	PriorOrder                 *refundOrderSnapshot `json:"priorOrder,omitempty"`
	DurablePreparation         bool                 `json:"durablePreparation,omitempty"`
	DeferSubscriptionDeduction bool                 `json:"deferSubscriptionDeduction,omitempty"`
	RefundID                   string               `json:"refundID"`
	ReplayBinding              string               `json:"replayBinding,omitempty"`
	RefundAmount               float64              `json:"refundAmount"`
	Reason                     string               `json:"reason"`
	Force                      bool                 `json:"force"`
	GatewayAmount              string               `json:"gatewayAmount,omitempty"`
	OutcomeUnknown             bool                 `json:"outcomeUnknown,omitempty"`
	DeductionRollbackOK        bool                 `json:"deductionRollbackOK,omitempty"`
	DeductionHeld              bool                 `json:"deductionHeld,omitempty"`
	DeductionType              string               `json:"deductionType,omitempty"`
	BalanceDeducted            float64              `json:"balanceDeducted"`
	PrincipalDeducted          float64              `json:"principalDeducted,omitempty"`
	RestoreAsGift              float64              `json:"restoreAsGift,omitempty"`
	SubDaysDeducted            int                  `json:"subDaysDeducted"`
	SubscriptionID             int64                `json:"subscriptionID,omitempty"`
	// requestedAt 取自审计记录的创建时间，不参与序列化。
	requestedAt time.Time
}

func (d refundPendingAuditDetail) applyTo(p *RefundPlan) {
	p.deductionHeld = true
	p.priorOrder = d.PriorOrder
	p.durablePreparation = d.DurablePreparation
	p.deferSubscriptionDeduction = d.DeferSubscriptionDeduction
	p.DeductionType = d.DeductionType
	if p.DeductionType == "" {
		p.DeductionType = payment.DeductionTypeNone
	}
	p.BalanceToDeduct = d.BalanceDeducted
	p.principalDeducted = d.PrincipalDeducted
	p.balanceToRestoreAsGift = d.RestoreAsGift
	p.SubDaysToDeduct = d.SubDaysDeducted
	p.SubscriptionID = d.SubscriptionID
}

// Recover only the recorded submission. A concurrent finalization can make this snapshot stale.
func (s *PaymentService) recoverSubmittedRefund(ctx context.Context, order *dbent.PaymentOrder, detail refundPendingAuditDetail) (*dbent.PaymentOrder, error) {
	plan := s.refundFinalizePlan(order)
	if err := verifyRefundAttemptAmounts(order, plan, detail); err != nil {
		return nil, err
	}
	detail.applyTo(plan)
	plan.gatewayOutcomeUnknown = true
	if _, err := s.markRefundPending(ctx, plan, &payment.RefundResponse{
		RefundID: detail.RefundID, Status: payment.ProviderStatusPending,
	}); err != nil && !dbent.IsNotFound(err) {
		return nil, err
	}
	current, err := s.entClient.PaymentOrder.Get(ctx, order.ID)
	if err != nil {
		return nil, err
	}
	if current.RefundAttemptID != order.RefundAttemptID || current.Status != OrderStatusRefundPending {
		return nil, infraerrors.Conflict("CONFLICT", "refund attempt changed during recovery")
	}
	return current, nil
}

func (s *PaymentService) latestRefundPendingDetail(ctx context.Context, order *dbent.PaymentOrder) (refundPendingAuditDetail, error) {
	return s.loadRefundAttemptDetail(ctx, order, refundPendingAction(order.RefundAttemptID))
}

func (s *PaymentService) loadRefundAttemptDetail(ctx context.Context, order *dbent.PaymentOrder, action string) (refundPendingAuditDetail, error) {
	detail := refundPendingAuditDetail{DeductionRollbackOK: true}
	logEntry, err := s.entClient.PaymentAuditLog.Query().
		Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)),
			paymentauditlog.ActionEQ(action)).
		Order(paymentauditlog.ByCreatedAt(sql.OrderDesc()), paymentauditlog.ByID(sql.OrderDesc())).
		First(ctx)
	if err != nil {
		if dbent.IsNotFound(err) && order.RefundAttemptID == "" {
			return detail, nil
		}
		return refundPendingAuditDetail{}, fmt.Errorf("load refund pending audit: %w", err)
	}
	if err := json.Unmarshal([]byte(logEntry.Detail), &detail); err != nil {
		return refundPendingAuditDetail{}, fmt.Errorf("parse refund pending audit: %w", err)
	}
	if order.RefundAttemptID != "" && detail.RefundAmount != order.RefundAmount {
		return refundPendingAuditDetail{}, infraerrors.Conflict("REFUND_ATTEMPT_MISMATCH", "refund audit and order amounts differ")
	}
	detail.RefundID = strings.TrimSpace(detail.RefundID)
	detail.requestedAt = logEntry.CreatedAt
	return detail, nil
}

// getRefundProvider creates a provider using the order's original instance config.
// Delegates to getOrderProvider which handles instance lookup and fallback.
func (s *PaymentService) getRefundProvider(ctx context.Context, o *dbent.PaymentOrder) (payment.Provider, error) {
	inst, err := s.getRefundOrderProviderInstance(ctx, o)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, fmt.Errorf("refund provider instance is unavailable for order %d", o.ID)
	}
	return s.createProviderFromInstance(ctx, inst)
}

func (s *PaymentService) handleGwFail(ctx context.Context, p *RefundPlan, gErr error) (*RefundResult, error) {
	if p.durablePreparation {
		return s.rollbackPreparedRefundAttempt(ctx, p, gErr)
	}
	if s.RollbackRefund(ctx, p, gErr) {
		s.restoreStatus(ctx, p)
		s.writeAuditLog(ctx, p.OrderID, refundGatewayFailureAction(p.refundAttemptID), "admin", map[string]any{"detail": psErrMsg(gErr)})
		return &RefundResult{Success: false, Warning: "gateway failed: " + psErrMsg(gErr) + ", rolled back"}, nil
	}
	now := time.Now()
	_, _ = s.entClient.PaymentOrder.UpdateOneID(p.OrderID).Where(refundingAttempt(p)).SetStatus(OrderStatusRefundFailed).SetFailedAt(now).SetFailedReason(psErrMsg(gErr)).Save(ctx)
	s.writeAuditLog(ctx, p.OrderID, refundAttemptAction("REFUND_FAILED", p.refundAttemptID), "admin", map[string]any{"detail": psErrMsg(gErr)})
	return nil, infraerrors.InternalServer("REFUND_FAILED", psErrMsg(gErr))
}

func (s *PaymentService) rollbackPreparedRefundAttempt(ctx context.Context, p *RefundPlan, gErr error) (*RefundResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	update := tx.PaymentOrder.UpdateOneID(p.OrderID).Where(refundingAttempt(p))
	p.priorOrder.restore(update.Mutation())
	if _, err := update.Save(ctx); err != nil {
		return nil, err
	}
	txCtx := dbent.NewTxContext(ctx, tx)
	if err := s.returnHeldRefundDeduction(txCtx, p); err != nil {
		return nil, err
	}
	if err := createPaymentAuditLogTx(txCtx, tx.Client(), p.OrderID, refundGatewayFailureAction(p.refundAttemptID),
		map[string]any{"detail": psErrMsg(gErr), "restoredPrincipal": p.principalDeducted, "restoredBalance": p.BalanceToDeduct}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidatePaymentWallet(ctx, p.Order.UserID)
	return &RefundResult{Success: false, Warning: "gateway failed: " + psErrMsg(gErr) + ", rolled back"}, nil
}

func (s *PaymentService) markRefundOk(ctx context.Context, p *RefundPlan) (*RefundResult, error) {
	if p.durablePreparation || p.Order.BalanceAmount > 0 || p.balanceToRestoreAsGift > 0 {
		tx, err := s.entClient.Tx(ctx)
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback() }()
		result, err := s.markRefundOkTx(dbent.NewTxContext(ctx, tx), tx.Client(), p)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		s.invalidateWalletRefundCaches(ctx, p)
		return result, nil
	}
	fs := OrderStatusRefunded
	if p.RefundAmount < p.Order.Amount {
		fs = OrderStatusPartiallyRefunded
	}
	now := time.Now()
	_, err := s.entClient.PaymentOrder.UpdateOneID(p.OrderID).Where(refundingAttempt(p)).SetStatus(fs).SetRefundAmount(p.RefundAmount).SetRefundReason(p.Reason).SetRefundAt(now).SetForceRefund(p.Force).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("mark refund: %w", err)
	}
	s.writeAuditLog(ctx, p.OrderID, refundAttemptAction("REFUND_SUCCESS", p.refundAttemptID), "admin", map[string]any{"refundAmount": p.RefundAmount, "reason": p.Reason, "balanceDeducted": p.BalanceToDeduct, "force": p.Force})
	return &RefundResult{Success: true, BalanceDeducted: p.BalanceToDeduct - p.balanceToRestoreAsGift, SubDaysDeducted: p.SubDaysToDeduct}, nil
}

func (s *PaymentService) markRefundOkTx(ctx context.Context, client *dbent.Client, p *RefundPlan) (*RefundResult, error) {
	fs := OrderStatusRefunded
	cumulative := decimal.NewFromFloat(p.Order.SettledRefundAmount).Add(decimal.NewFromFloat(p.RefundAmount)).InexactFloat64()
	if cumulative < paymentRefundableAmount(p.Order) {
		fs = OrderStatusPartiallyRefunded
	}
	now := time.Now()
	update := client.PaymentOrder.UpdateOneID(p.OrderID).Where(refundingAttempt(p)).
		SetStatus(fs).SetRefundAmount(cumulative).SetRefundReason(p.Reason).SetRefundAt(now).SetForceRefund(p.Force)
	if p.durablePreparation || p.Order.BalanceAmount > 0 {
		update.SetSettledRefundAmount(cumulative)
	}
	if cumulative >= p.Order.BalanceAmount && p.WalletRefund > 0 {
		update.SetBalanceStatus(walletStatusRefunded)
	} else if p.Order.BalanceStatus == walletStatusFrozen {
		update.SetBalanceStatus(walletStatusReleased)
	}
	_, err := update.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("mark refund: %w", err)
	}
	if p.WalletRefund > 0 {
		ok, err := dbent.CreditWallet(ctx, client, p.Order.UserID, p.WalletRefund, p.WalletRefund, false)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrUserNotFound
		}
		if err := writeSubscriptionWalletHistory(ctx, client, p.Order, p.WalletRefund, true); err != nil {
			return nil, err
		}
	} else if p.Order.BalanceStatus == walletStatusFrozen {
		if err := settleSubscriptionWallet(ctx, client, p.Order, true); err != nil {
			return nil, err
		}
	}
	if p.balanceToRestoreAsGift > 0 {
		ok, err := dbent.CreditWallet(ctx, client, p.Order.UserID, p.balanceToRestoreAsGift, 0, false)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrUserNotFound
		}
	}
	if (p.Order.BalanceAmount > 0 || p.deferSubscriptionDeduction) && p.DeductionType == payment.DeductionTypeSubscription &&
		p.SubDaysToDeduct > 0 && p.SubscriptionID > 0 {
		_, err := s.subscriptionSvc.extendSubscription(ctx, p.SubscriptionID, -p.SubDaysToDeduct, true)
		switch {
		case errors.Is(err, ErrAdjustWouldExpire):
			if err := s.subscriptionSvc.userSubRepo.Delete(ctx, p.SubscriptionID); err != nil {
				return nil, fmt.Errorf("revoke refunded subscription: %w", err)
			}
		case errors.Is(err, ErrSubscriptionNotFound), infraerrors.Reason(err) == "CANNOT_SHORTEN_EXPIRED":
			// The subscription ceased to be active while the gateway settled.
		case err != nil:
			return nil, fmt.Errorf("deduct refunded subscription days: %w", err)
		}
	}
	detail, err := json.Marshal(map[string]any{"attemptID": p.refundAttemptID, "refundAmount": p.RefundAmount, "walletRefund": p.WalletRefund, "gatewayRefund": p.GatewayAmount, "reason": p.Reason, "balanceDeducted": p.BalanceToDeduct, "force": p.Force})
	if err != nil {
		return nil, fmt.Errorf("marshal refund audit: %w", err)
	}
	action := refundAttemptAction("REFUND_SUCCESS", p.refundAttemptID)
	if _, err := client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(p.OrderID, 10)).
		SetAction(action).
		SetDetail(string(detail)).
		SetOperator("admin").
		Save(ctx); err != nil {
		return nil, fmt.Errorf("write refund audit: %w", err)
	}
	return &RefundResult{Success: true, BalanceDeducted: p.BalanceToDeduct - p.balanceToRestoreAsGift, SubDaysDeducted: p.SubDaysToDeduct}, nil
}

// markRefundPending 在网关未给出终态时保留已执行的扣减：若此时归还，用户可在 pending 期间
// 消费这部分余额，终态成功时只能扣到剩余余额。网关确认失败后由 finalizeRefundFailed 归还。
// 订单状态与审计记录同事务写入，确保终态收敛时能读到保留的扣减。
func refundAttemptDetail(p *RefundPlan, refundID string) refundPendingAuditDetail {
	detail := refundPendingAuditDetail{
		PriorOrder: p.priorOrder, DurablePreparation: p.durablePreparation,
		DeferSubscriptionDeduction: p.deferSubscriptionDeduction,
		RefundID:                   refundID, RefundAmount: p.RefundAmount, GatewayAmount: formatGatewayRefundAmount(p.GatewayAmount, p.Order),
		Reason: p.Reason, Force: p.Force, DeductionHeld: true, DeductionType: p.DeductionType,
		BalanceDeducted: p.BalanceToDeduct, PrincipalDeducted: p.principalDeducted,
		RestoreAsGift: p.balanceToRestoreAsGift, SubDaysDeducted: p.SubDaysToDeduct,
		SubscriptionID: p.SubscriptionID, OutcomeUnknown: p.gatewayOutcomeUnknown,
	}
	if p.durablePreparation {
		origin := snapshotRefundOrigin(p)
		detail.Origin = &origin
	}
	return detail
}

func (s *PaymentService) markRefundPending(ctx context.Context, p *RefundPlan, resp *payment.RefundResponse) (_ *RefundResult, err error) {
	detail, err := json.Marshal(refundAttemptDetail(p, refundResponseID(resp)))
	if err != nil {
		return nil, fmt.Errorf("marshal refund pending audit: %w", err)
	}

	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin mark refund pending: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
			slog.Error("[CRITICAL] gateway refund pending but order not marked", "orderID", p.OrderID, "error", err)
		}
	}()
	_, err = tx.PaymentOrder.UpdateOneID(p.OrderID).
		Where(refundingAttempt(p)).
		SetStatus(OrderStatusRefundPending).
		SetRefundAmount(p.RefundAmount).
		SetRefundReason(p.Reason).
		ClearRefundAt().
		SetForceRefund(p.Force).
		ClearFailedAt().
		ClearFailedReason().
		Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("mark refund pending: %w", err)
	}
	if _, err = tx.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(p.OrderID, 10)).
		SetAction(refundPendingAction(p.refundAttemptID)).
		SetDetail(string(detail)).
		SetOperator("admin").
		Save(ctx); err != nil {
		return nil, fmt.Errorf("write refund pending audit: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit mark refund pending: %w", err)
	}
	warning := "gateway refund is pending confirmation"
	if p.gatewayOutcomeUnknown {
		warning = "gateway outcome is unknown; verify the original refund attempt"
	}
	return &RefundResult{Success: false, Warning: warning}, nil
}

func refundResponseID(resp *payment.RefundResponse) string {
	if resp == nil {
		return ""
	}
	return strings.TrimSpace(resp.RefundID)
}

func (s *PaymentService) RollbackRefund(ctx context.Context, p *RefundPlan, gErr error) bool {
	if p.DeductionType == payment.DeductionTypeBalance && p.BalanceToDeduct > 0 {
		if err := s.restoreRechargeRefundBalance(ctx, p); err != nil {
			slog.Error("[CRITICAL] rollback failed", "orderID", p.OrderID, "amount", p.BalanceToDeduct, "error", err)
			s.writeAuditLog(ctx, p.OrderID, refundRestoreFailureAction(p.refundAttemptID), "admin", map[string]any{"gatewayError": psErrMsg(gErr), "rollbackError": psErrMsg(err), "balanceDeducted": p.BalanceToDeduct})
			return false
		}
		s.invalidateRefundBalanceCache(ctx, p.Order.UserID)
	}
	if p.DeductionType == payment.DeductionTypeSubscription && p.SubDaysToDeduct > 0 && p.SubscriptionID > 0 {
		if _, err := s.subscriptionSvc.ExtendSubscription(ctx, p.SubscriptionID, p.SubDaysToDeduct); err != nil {
			slog.Error("[CRITICAL] subscription rollback failed", "orderID", p.OrderID, "subID", p.SubscriptionID, "days", p.SubDaysToDeduct, "error", err)
			s.writeAuditLog(ctx, p.OrderID, refundRestoreFailureAction(p.refundAttemptID), "admin", map[string]any{"gatewayError": psErrMsg(gErr), "rollbackError": psErrMsg(err), "subDaysDeducted": p.SubDaysToDeduct})
			return false
		}
	}
	return true
}

func (s *PaymentService) restoreStatus(ctx context.Context, p *RefundPlan) {
	rs := OrderStatusCompleted
	if p.Order.Status == OrderStatusRefundRequested {
		rs = OrderStatusRefundRequested
	}
	if isUnfulfilledWalletOrder(p.Order) || (p.Order.Status == OrderStatusFailed && isCapturedWalletOrder(p.Order)) {
		rs = OrderStatusFailed
	}
	if p.Order.SettledRefundAmount > 0 {
		rs = OrderStatusPartiallyRefunded
	}
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := restoreRefundFields(s.entClient, p, rs).Save(rollbackCtx); err != nil {
		slog.Error("restore refund attempt", "orderID", p.OrderID, "attempt", p.refundAttemptID, "error", err)
	}
}

func restoreRefundFields(client *dbent.Client, p *RefundPlan, status string) *dbent.PaymentOrderUpdateOne {
	update := client.PaymentOrder.UpdateOneID(p.OrderID).Where(refundingAttempt(p)).
		SetStatus(status).SetRefundAmount(p.Order.RefundAmount).SetForceRefund(p.Order.ForceRefund)
	if p.Order.RefundReason != nil {
		update.SetRefundReason(*p.Order.RefundReason)
	} else {
		update.ClearRefundReason()
	}
	return update
}
