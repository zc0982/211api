package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"time"

	"entgo.io/ent/dialect"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

const (
	subscriptionWalletMethod      = "balance"
	walletStatusNone              = "NONE"
	walletStatusFrozen            = "FROZEN"
	walletStatusCaptured          = "CAPTURED"
	walletStatusReleased          = "RELEASED"
	walletStatusRefunded          = "REFUNDED"
	RedeemTypeSubscriptionBalance = "subscription_balance"
)

var ErrRechargedBalanceNotEnough = infraerrors.BadRequest("RECHARGED_BALANCE_NOT_ENOUGH", "available recharged balance is insufficient")

func DeductibleRechargedBalance(balance, principal float64) float64 {
	return decimal.NewFromFloat(math.Max(0, math.Min(balance, principal))).Truncate(2).InexactFloat64()
}

func subscriptionExternalAmount(price, balance float64) float64 {
	return decimal.Max(decimal.Zero, decimal.NewFromFloat(price).Sub(decimal.NewFromFloat(balance))).InexactFloat64()
}

func (s *PaymentService) CheckoutWallet(ctx context.Context, userID int64) (total, deductible float64, err error) {
	u, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return 0, 0, err
	}
	return u.Balance, DeductibleRechargedBalance(u.Balance, u.RechargedBalance), nil
}

// Gateway minimums apply to the rounded, fee-inclusive amount in the
// gateway currency. Search in whole USD cents to keep the largest deduction
// without letting the external amount round to zero.
func maxSubscriptionWalletDeduction(price, available, minimum, feeRate, exchangeRate float64, currency string) float64 {
	if available >= price {
		return price
	}
	priceCents := decimal.NewFromFloat(price).Shift(2)
	hi := decimal.NewFromFloat(available).Shift(2)
	lo := decimal.Zero
	for lo.LessThan(hi) {
		mid := lo.Add(hi).Add(decimal.NewFromInt(1)).Div(decimal.NewFromInt(2)).Floor()
		external := priceCents.Sub(mid).Shift(-2).InexactFloat64()
		_, payable, err := calculateWalletGatewayAmount(external, feeRate, currency, exchangeRate)
		if err == nil && payable > 0 && payable >= minimum {
			lo = mid
		} else {
			hi = mid.Sub(decimal.NewFromInt(1))
		}
	}
	return lo.Shift(-2).InexactFloat64()
}

func quoteSubscriptionChannel(price, available, minimum, feeRate, exchangeRate float64, currency string) (payment.SubscriptionChannelQuote, error) {
	if available <= 0 {
		text, amount, err := calculateCreateOrderPayAmountForOrderType(price, feeRate, currency, payment.OrderTypeSubscription, exchangeRate)
		return payment.SubscriptionChannelQuote{GatewayText: text, GatewayAmount: amount}, err
	}
	deduction := maxSubscriptionWalletDeduction(price, available, minimum, feeRate, exchangeRate, currency)
	text, amount, err := calculateWalletGatewayAmount(subscriptionExternalAmount(price, deduction), feeRate, currency, exchangeRate)
	return payment.SubscriptionChannelQuote{WalletAmount: deduction, GatewayText: text, GatewayAmount: amount}, err
}

func calculateWalletGatewayAmount(amount, feeRate float64, currency string, exchangeRate float64) (string, float64, error) {
	base := calculateSubscriptionGatewayBaseAmount(amount, exchangeRate, currency)
	base = decimal.NewFromFloat(base).Round(int32(payment.CurrencyMaxFractionDigits(currency))).InexactFloat64()
	return calculateCreateOrderPayAmount(base, feeRate, currency)
}

func lockWalletUser(ctx context.Context, client *dbent.Client, userID int64) (*dbent.User, error) {
	query := client.User.Query().Where(user.IDEQ(userID))
	if client.Driver().Dialect() != dialect.SQLite {
		query.ForUpdate()
	}
	return query.Only(ctx)
}

func debitSubscriptionWallet(ctx context.Context, client *dbent.Client, userID int64, amount float64, freeze bool) error {
	frozen := 0.0
	if freeze {
		frozen = amount
	}
	result, err := client.ExecContext(ctx, dbent.WalletSQL(client, `
		UPDATE users
		SET balance = balance - $1,
		    recharged_balance = LEAST(recharged_balance, GREATEST(balance, 0)) - $1,
		    frozen_recharged_balance = frozen_recharged_balance + $2,
		    updated_at = NOW()
		WHERE id = $3 AND deleted_at IS NULL AND status = 'active'
		  AND balance >= $1 AND recharged_balance >= $1
	`), amount, frozen, userID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrRechargedBalanceNotEnough
	}
	return err
}

func settleSubscriptionWallet(ctx context.Context, client *dbent.Client, o *dbent.PaymentOrder, release bool) error {
	credit := 0.0
	if release {
		credit = o.BalanceAmount
	}
	result, err := client.ExecContext(ctx, dbent.WalletSQL(client, `
		UPDATE users
		SET balance = balance + $1,
		    recharged_balance = LEAST(recharged_balance, GREATEST(balance, 0)) + $1,
		    frozen_recharged_balance = frozen_recharged_balance - $2,
		    updated_at = NOW()
		WHERE id = $3 AND deleted_at IS NULL AND frozen_recharged_balance >= $2
	`), credit, o.BalanceAmount, o.UserID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return fmt.Errorf("subscription order %d has no matching wallet hold", o.ID)
	}
	return err
}

func writeSubscriptionWalletHistory(ctx context.Context, client *dbent.Client, o *dbent.PaymentOrder, value float64, refund bool) error {
	code := fmt.Sprintf("SUB-%d-charge", o.ID)
	if refund {
		var err error
		code, err = GenerateRedeemCode()
		if err != nil {
			return err
		}
	}
	now := time.Now()
	_, err := client.RedeemCode.Create().
		SetCode(code).
		SetType(RedeemTypeSubscriptionBalance).
		SetValue(value).SetStatus(StatusUsed).SetUsedBy(o.UserID).SetUsedAt(now).
		Save(ctx)
	return err
}

func (s *PaymentService) invalidatePaymentWallet(ctx context.Context, userID int64) {
	if s.redeemService == nil {
		return
	}
	cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if auth := s.redeemService.authCacheInvalidator; auth != nil {
		auth.InvalidateAuthCacheByUserID(cacheCtx, userID)
	}
	if cache := s.redeemService.billingCacheService; cache != nil {
		if err := cache.InvalidateUserBalance(cacheCtx, userID); err != nil {
			slog.Error("invalidate payment wallet balance", "userID", userID, "error", err)
		}
	}
}

func (s *PaymentService) walletNow() time.Time {
	if s.walletClock != nil {
		return s.walletClock()
	}
	return time.Now()
}

// Release the hold only if the order is still pending. A concurrent paid
// callback wins the same row lock and keeps the hold for fulfillment.
func (s *PaymentService) closePaymentOrder(ctx context.Context, o *dbent.PaymentOrder, status string) (int, error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	update := tx.PaymentOrder.Update().
		Where(paymentorder.IDEQ(o.ID), paymentorder.StatusEQ(OrderStatusPending), paymentorder.BalanceStatusEQ(o.BalanceStatus)).
		SetStatus(status)
	release := o.BalanceStatus == walletStatusFrozen
	if release {
		update.SetBalanceStatus(walletStatusReleased).SetWalletRecoveryDeadline(s.walletNow().Add(paymentGraceMinutes * time.Minute))
	}
	count, err := update.Save(ctx)
	if err != nil || count == 0 {
		return count, err
	}
	if release {
		if err := settleSubscriptionWallet(ctx, tx.Client(), o, true); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if release {
		s.invalidatePaymentWallet(ctx, o.UserID)
	}
	return count, nil
}

// forceReleaseWalletHoldTx atomically cancels a pending mixed order, releases
// its frozen recharged balance back to the user, disables late-payment wallet
// recovery by setting a past recovery deadline, and records the operator audit
// in the same transaction.
func (s *PaymentService) forceReleaseWalletHoldTx(ctx context.Context, o *dbent.PaymentOrder, actorID int64, reason string) (string, error) {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.walletNow()
	// Setting recovery deadline strictly before now ensures any late payment
	// bypasses the 5-minute recovery branch and is recorded as FAILED /
	// PAYMENT_AFTER_EXPIRY for gateway refund only, even across migration replays.
	count, err := tx.PaymentOrder.Update().
		Where(
			paymentorder.IDEQ(o.ID),
			paymentorder.StatusEQ(OrderStatusPending),
			paymentorder.BalanceStatusEQ(walletStatusFrozen),
			paymentorder.PaidAtIsNil(),
		).
		SetStatus(OrderStatusCancelled).
		SetBalanceStatus(walletStatusReleased).
		SetWalletRecoveryDeadline(now.Add(-time.Second)).
		Save(ctx)
	if err != nil {
		return "", fmt.Errorf("force release wallet hold: %w", err)
	}
	if count == 0 {
		current, getErr := tx.PaymentOrder.Get(ctx, o.ID)
		if getErr != nil {
			return "", getErr
		}
		if current.PaidAt != nil {
			return checkPaidResultAlreadyPaid, nil
		}
		return "", infraerrors.Conflict("CONFLICT", "order wallet hold state changed")
	}
	if err := settleSubscriptionWallet(ctx, tx.Client(), o, true); err != nil {
		return "", err
	}
	operator := fmt.Sprintf("admin:%d", actorID)
	if err := createPaymentAuditLogWithOperatorTx(ctx, tx.Client(), o.ID, "WALLET_HOLD_FORCE_RELEASED", operator, map[string]any{
		"operator_id":             actorID,
		"reason":                  reason,
		"balance_amount":          o.BalanceAmount,
		"previous_status":         o.Status,
		"previous_balance_status": o.BalanceStatus,
		"recovery_disabled":       true,
	}); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	s.invalidatePaymentWallet(ctx, o.UserID)
	return checkPaidResultCancelled, nil
}

func createPaymentAuditLogWithOperatorTx(ctx context.Context, client *dbent.Client, oid int64, action, operator string, detail map[string]any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("marshal %s audit: %w", action, err)
	}
	if _, err := client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(oid, 10)).
		SetAction(action).
		SetDetail(string(raw)).
		SetOperator(operator).
		Save(ctx); err != nil {
		return fmt.Errorf("write %s audit: %w", action, err)
	}
	return nil
}

func (s *PaymentService) assignWalletSubscription(ctx context.Context, client *dbent.Client, o *dbent.PaymentOrder) error {
	if s.subscriptionSvc == nil || o.SubscriptionGroupID == nil || o.SubscriptionDays == nil {
		return errors.New("subscription assignment is unavailable")
	}
	if _, _, err := s.subscriptionSvc.assignOrExtendSubscription(ctx, &AssignSubscriptionInput{
		UserID: o.UserID, GroupID: *o.SubscriptionGroupID, ValidityDays: *o.SubscriptionDays,
		Notes: paymentSubscriptionOrderNote(o.ID),
	}, true); err != nil {
		return err
	}
	if err := writeSubscriptionWalletHistory(ctx, client, o, -o.BalanceAmount, false); err != nil {
		return err
	}
	return createPaymentAuditLogTx(ctx, client, o.ID, "SUBSCRIPTION_ASSIGNED", map[string]any{
		"groupID": *o.SubscriptionGroupID, "validityDays": *o.SubscriptionDays, "balanceAmount": o.BalanceAmount,
	})
}

func (s *PaymentService) captureWalletSubscription(ctx context.Context, o *dbent.PaymentOrder, lease *paymentFulfillmentLease) error {
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	from := o.BalanceStatus
	if from != walletStatusFrozen && from != walletStatusReleased {
		return fmt.Errorf("cannot capture subscription wallet in state %s", from)
	}
	n, err := tx.PaymentOrder.Update().Where(
		paymentorder.IDEQ(o.ID), paymentorder.StatusEQ(OrderStatusRecharging),
		paymentorder.UpdatedAtEQ(lease.version), paymentorder.BalanceStatusEQ(from),
	).SetBalanceStatus(walletStatusCaptured).SetUpdatedAt(lease.version).Save(ctx)
	if err != nil {
		return err
	}
	if n != 1 {
		return infraerrors.Conflict("CONFLICT", "payment fulfillment lease changed")
	}
	if from == walletStatusFrozen {
		err = settleSubscriptionWallet(ctx, tx.Client(), o, false)
	} else {
		err = debitSubscriptionWallet(ctx, tx.Client(), o.UserID, o.BalanceAmount, false)
	}
	if err != nil {
		return err
	}
	if err := s.assignWalletSubscription(txCtx, tx.Client(), o); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidatePaymentWallet(ctx, o.UserID)
	return nil
}
