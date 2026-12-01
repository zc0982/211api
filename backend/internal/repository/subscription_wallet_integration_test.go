//go:build integration

package repository

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newWalletPaymentTest(t *testing.T) (*dbent.Client, *service.PaymentService, *service.RedeemService, service.UserRepository, *dbent.SubscriptionPlan) {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	users := NewUserRepository(client, integrationDB)
	groups := NewGroupRepository(client, integrationDB)
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), SubscriptionType: service.SubscriptionTypeSubscription, RateMultiplier: 1})
	plan, err := client.SubscriptionPlan.Create().SetName("Local wallet plan").SetPrice(20).SetGroupID(group.ID).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		// Hard-delete via SQL so Ent's soft-delete hook does not leave behind
		// revoked user_subscriptions rows visible to UserSubscriptionRepoSuite.
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM user_subscriptions WHERE group_id = $1", group.ID)
	})
	subs := service.NewSubscriptionService(groups, NewUserSubscriptionRepository(client), nil, client, nil)
	t.Cleanup(subs.Stop)
	redeemer := service.NewRedeemService(NewRedeemCodeRepository(client), users, subs, nil, nil, client, nil, nil)
	settings := NewSettingRepository(client)
	cfg := service.NewPaymentConfigService(client, settings, nil)
	return client, service.NewPaymentService(client, payment.NewRegistry(), nil, redeemer, subs, cfg, users, groups, nil), redeemer, users, plan
}

func createWalletRechargeTestOrder(t *testing.T, client *dbent.Client, u *service.User, credited, bonus float64, status string) *dbent.PaymentOrder {
	t.Helper()
	outTrade := uuid.NewString()
	order, err := client.PaymentOrder.Create().SetUserID(u.ID).SetUserEmail(u.Email).
		SetUserName(u.Username).SetAmount(credited).SetBonusAmount(bonus).SetPayAmount(credited - bonus).
		SetRechargeCode("PAY-" + outTrade[:24]).SetOutTradeNo(outTrade).
		SetOrderType(payment.OrderTypeBalance).SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("").SetStatus(status).
		SetCreatedAt(time.Now().Add(-24 * time.Hour)).
		SetExpiresAt(time.Now().Add(time.Hour)).SetClientIP("127.0.0.1").SetSrcHost("local.example.test").
		Save(context.Background())
	require.NoError(t, err)
	return order
}

func assertCheckoutWallet(t *testing.T, pay *service.PaymentService, userID int64, expectedTotal, expectedEligible float64) {
	t.Helper()
	total, eligible, err := pay.CheckoutWallet(context.Background(), userID)
	require.NoError(t, err)
	require.Equal(t, expectedTotal, total)
	require.Equal(t, expectedEligible, eligible)
}

func TestSubscriptionWalletRechargeEligibilityAndNoGatewayConcurrency(t *testing.T) {
	ctx := context.Background()
	client, pay, redeemer, users, plan := newWalletPaymentTest(t)
	u := mustCreateUser(t, client, &service.User{Balance: 60})
	request := service.CreateOrderRequest{UserID: u.ID, OrderType: payment.OrderTypeSubscription, PaymentType: "balance", PlanID: plan.ID, UseBalance: true}
	assertCheckoutWallet(t, pay, u.ID, 60, 0)
	_, err := pay.CreateOrder(ctx, request)
	require.ErrorIs(t, err, service.ErrRechargedBalanceNotEnough)

	// An order already fulfilled before the migration must not recreate eligibility.
	historical := createWalletRechargeTestOrder(t, client, u, 20, 0, service.OrderStatusCompleted)
	require.NoError(t, pay.HandlePaymentNotification(ctx, &payment.PaymentNotification{
		OrderID: historical.OutTradeNo, TradeNo: "historical", Amount: 20, Status: payment.NotificationStatusSuccess,
	}, payment.TypeAlipay))
	assertCheckoutWallet(t, pay, u.ID, 60, 0)

	incomplete := createWalletRechargeTestOrder(t, client, u, 20, 0, service.OrderStatusPaid)
	_, err = client.RedeemCode.Create().SetCode(incomplete.RechargeCode).SetValue(incomplete.Amount).
		SetType(service.RedeemTypeBalance).SetStatus(service.StatusUsed).SetUsedBy(u.ID).SetUsedAt(time.Now().Add(-time.Hour)).Save(ctx)
	require.NoError(t, err)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, incomplete.ID))
	assertCheckoutWallet(t, pay, u.ID, 60, 0)

	recharge := createWalletRechargeTestOrder(t, client, u, 25, 5, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))
	assertCheckoutWallet(t, pay, u.ID, 85, 20)
	require.NoError(t, users.DeductBalance(ctx, u.ID, 70))
	assertCheckoutWallet(t, pay, u.ID, 15, 15)
	code := &service.RedeemCode{Code: uuid.NewString()[:20], Type: service.RedeemTypeBalance, Value: 10}
	require.NoError(t, redeemer.CreateCode(ctx, code))
	_, err = redeemer.Redeem(ctx, u.ID, code.Code)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, u.ID, 25, 15)

	// A paid order created before the upgrade and first credited after it is eligible.
	lateRecharge := createWalletRechargeTestOrder(t, client, u, 5, 0, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, lateRecharge.ID))
	assertCheckoutWallet(t, pay, u.ID, 30, 20)

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			<-start
			result, err := pay.CreateOrder(ctx, request)
			if err == nil && (result.ResultType != payment.CreatePaymentResultCompleted || result.PayAmount != 0 || result.BalanceAmount != 20 || result.Currency != "USD") {
				t.Errorf("unexpected wallet receipt: %+v", result)
			}
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	var successful int
	for err := range results {
		if err == nil {
			successful++
		} else {
			require.ErrorIs(t, err, service.ErrRechargedBalanceNotEnough)
		}
	}
	require.Equal(t, 1, successful)
	assertCheckoutWallet(t, pay, u.ID, 10, 0)
	order, err := client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(u.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Only(ctx)
	require.NoError(t, err)
	require.Equal(t, "CAPTURED", order.BalanceStatus)

	for _, amount := range []float64{8, 12} {
		refundPlan, early, err := pay.PrepareRefund(ctx, order.ID, amount, "wallet integration refund", false, false)
		require.NoError(t, err)
		require.Nil(t, early)
		result, err := pay.ExecuteRefund(ctx, refundPlan)
		require.NoError(t, err)
		require.True(t, result.Success)
	}
	assertCheckoutWallet(t, pay, u.ID, 30, 20)
	updated, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusRefunded, updated.Status)
	require.Equal(t, 20.0, updated.SettledRefundAmount)
	history, err := client.RedeemCode.Query().Where(redeemcode.UsedByEQ(u.ID), redeemcode.TypeEQ(service.RedeemTypeSubscriptionBalance)).All(ctx)
	require.NoError(t, err)
	require.Len(t, history, 3)
	reloaded, err := users.GetByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 40.0, reloaded.TotalRecharged)
}

func TestSubscriptionWalletBatchImageFundingAndSettlement(t *testing.T) {
	ctx := context.Background()
	client, pay, _, users, _ := newWalletPaymentTest(t)
	u := mustCreateUser(t, client, &service.User{Balance: 10})
	recharge := createWalletRechargeTestOrder(t, client, u, 20, 0, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))
	apiKey := mustCreateApiKey(t, client, &service.APIKey{UserID: u.ID, Key: uuid.NewString(), Name: "local batch"})
	billing := NewUsageBillingRepository(client, integrationDB)
	hold := service.BatchImageBalanceHoldCommand{BatchID: uuid.NewString(), APIKeyID: apiKey.ID, UserID: u.ID, HoldAmount: 15}
	hold.RequestID = service.BatchImageHoldRequestID(hold.BatchID)
	_, err := billing.ReserveBatchImageBalance(ctx, &hold)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, u.ID, 15, 15)
	require.NoError(t, users.DeductBalance(ctx, u.ID, 13))
	require.NoError(t, users.UpdateBalance(ctx, u.ID, 10))
	capture := hold
	capture.RequestID = service.BatchImageCaptureRequestID(hold.BatchID)
	capture.RequestFingerprint = ""
	capture.ActualAmount = 12
	_, err = billing.CaptureBatchImageBalance(ctx, &capture)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, u.ID, 15, 5)
	_, err = billing.CaptureBatchImageBalance(ctx, &capture)
	require.NoError(t, err)
	release := hold
	release.RequestID = service.BatchImageReleaseRequestID(hold.BatchID)
	release.RequestFingerprint = ""
	_, err = billing.ReleaseBatchImageBalance(ctx, &release)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, u.ID, 15, 5)
	giftHold := service.BatchImageBalanceHoldCommand{BatchID: uuid.NewString(), APIKeyID: apiKey.ID, UserID: u.ID, HoldAmount: 10}
	giftHold.RequestID = service.BatchImageHoldRequestID(giftHold.BatchID)
	_, err = billing.ReserveBatchImageBalance(ctx, &giftHold)
	require.NoError(t, err)
	require.NoError(t, users.DeductBalance(ctx, u.ID, 5))
	giftHold.RequestID = service.BatchImageReleaseRequestID(giftHold.BatchID)
	giftHold.RequestFingerprint = ""
	_, err = billing.ReleaseBatchImageBalance(ctx, &giftHold)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, u.ID, 10, 0)
}

func TestSubscriptionWalletRechargeRefundRetiresPrincipal(t *testing.T) {
	ctx := context.Background()
	client, pay, _, _, plan := newWalletPaymentTest(t)
	u := mustCreateUser(t, client, &service.User{Balance: 20})
	order := createWalletRechargeTestOrder(t, client, u, 50, 0, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, order.ID))
	order, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, u.ID, 70, 50)
	result, err := pay.ExecuteRefund(ctx, &service.RefundPlan{
		OrderID: order.ID, Order: order, RefundAmount: 50, GatewayAmount: 50,
		DeductionType: payment.DeductionTypeBalance, DeductBalance: true, BalanceToDeduct: 50,
	})
	require.NoError(t, err)
	require.True(t, result.Success)
	assertCheckoutWallet(t, pay, u.ID, 20, 0)

	t.Run("spent principal cannot return after the cash refund", func(t *testing.T) {
		u := mustCreateUser(t, client, &service.User{Balance: 30})
		order := createWalletRechargeTestOrder(t, client, u, 20, 0, service.OrderStatusPaid)
		require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, order.ID))
		order, err := client.PaymentOrder.Get(ctx, order.ID)
		require.NoError(t, err)
		purchase, err := pay.CreateOrder(ctx, service.CreateOrderRequest{UserID: u.ID, OrderType: payment.OrderTypeSubscription, PaymentType: "balance", UseBalance: true, PlanID: plan.ID})
		require.NoError(t, err)
		assertCheckoutWallet(t, pay, u.ID, 30, 0)
		rechargeRefund := &service.RefundPlan{OrderID: order.ID, Order: order, RefundAmount: 20, Force: true}
		_, err = pay.ExecuteRefund(ctx, rechargeRefund)
		require.ErrorIs(t, err, service.ErrRechargeRefundWalletHeld)
		assertCheckoutWallet(t, pay, u.ID, 30, 0)

		undoPurchase, _, err := pay.PrepareRefund(ctx, purchase.OrderID, 20, "refund purchased plan first", false, false)
		require.NoError(t, err)
		_, err = pay.ExecuteRefund(ctx, undoPurchase)
		require.NoError(t, err)
		assertCheckoutWallet(t, pay, u.ID, 50, 20)
		_, err = pay.ExecuteRefund(ctx, rechargeRefund)
		require.NoError(t, err)
		assertCheckoutWallet(t, pay, u.ID, 50, 0)
	})
}

func TestSubscriptionWalletMixedCancellationRecoveryAndRefund(t *testing.T) {
	ctx := context.Background()
	client, _, _, users, plan := newWalletPaymentTest(t)
	method := "wallet_fixture"
	merchant := "wallet-integration"
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/mapi.php":
			_, _ = fmt.Fprint(w, `{"code":1,"trade_no":"local-mixed-gateway","qrcode":"https://example.test/local-qr"}`)
		case r.URL.Query().Get("act") == "order":
			_, _ = fmt.Fprint(w, `{"code":1,"status":0}`)
		case r.URL.Query().Get("act") == "refund":
			_, _ = fmt.Fprint(w, `{"code":1}`)
		default:
			t.Errorf("unexpected gateway call %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(gateway.Close)
	settings := NewSettingRepository(client)
	enabledBefore, err := settings.GetValue(ctx, service.SettingPaymentEnabled)
	if err != nil {
		require.ErrorIs(t, err, service.ErrSettingNotFound)
	}
	fxBefore, err := settings.GetValue(ctx, service.SettingSubscriptionUSDToCNYRate)
	if err != nil {
		require.ErrorIs(t, err, service.ErrSettingNotFound)
	}
	require.NoError(t, settings.SetMultiple(ctx, map[string]string{
		service.SettingPaymentEnabled: "true", service.SettingSubscriptionUSDToCNYRate: "2",
	}))
	t.Cleanup(func() {
		_ = settings.SetMultiple(ctx, map[string]string{
			service.SettingPaymentEnabled: enabledBefore, service.SettingSubscriptionUSDToCNYRate: fxBefore,
		})
	})
	key := make([]byte, 32)
	cfg := service.NewPaymentConfigService(client, settings, key)
	instance, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
		ProviderKey: payment.TypeEasyPay, Name: merchant, SupportedTypes: []string{method},
		Enabled: true, RefundEnabled: true, PaymentMode: "qrcode", Limits: `{"wallet_fixture":{"singleMin":1}}`,
		Config: map[string]string{
			"pid": merchant, "pkey": "local-fixture", "apiBase": gateway.URL,
			"notifyUrl": gateway.URL, "returnUrl": gateway.URL,
			"customMethods": `[{"type":"wallet_fixture","upstreamType":"alipay","displayName":"Local fixture"}]`,
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(instance.ID).Exec(ctx) })
	groups := NewGroupRepository(client, integrationDB)
	subRepo := NewUserSubscriptionRepository(client)
	cache := NewBillingCache(testRedis(t))
	billing := service.NewBillingCacheService(cache, users, subRepo, nil, nil, nil, &config.Config{}, nil)
	t.Cleanup(billing.Stop)
	subs := service.NewSubscriptionService(groups, subRepo, billing, client, nil)
	t.Cleanup(subs.Stop)
	redeem := service.NewRedeemService(NewRedeemCodeRepository(client), users, subs, nil, billing, client, nil, nil)
	pay := service.NewPaymentService(client, payment.NewRegistry(), payment.NewDefaultLoadBalancer(client, key), redeem, subs, cfg, users, groups, nil)

	for _, insufficientAfterRelease := range []bool{false, true} {
		u := mustCreateUser(t, client, &service.User{Balance: 10})
		recharge := createWalletRechargeTestOrder(t, client, u, 19.80, 0, service.OrderStatusPaid)
		require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))
		require.NoError(t, cache.SetUserBalance(ctx, u.ID, 29.80))
		order, err := pay.CreateOrder(ctx, service.CreateOrderRequest{
			UserID: u.ID, OrderType: payment.OrderTypeSubscription, UseBalance: true, PaymentType: method, PlanID: plan.ID,
		})
		require.NoError(t, err)
		require.Equal(t, 19.50, order.BalanceAmount)
		require.Equal(t, 1.0, order.PayAmount)
		require.Equal(t, "FROZEN", order.BalanceStatus)
		_, err = cache.GetUserBalance(ctx, u.ID)
		require.ErrorIs(t, err, redis.Nil)
		assertCheckoutWallet(t, pay, u.ID, 10.30, 0.30)
		_, err = pay.CancelOrder(ctx, order.OrderID, u.ID)
		require.NoError(t, err)
		_, err = pay.CancelOrder(ctx, order.OrderID, u.ID)
		require.Error(t, err)
		assertCheckoutWallet(t, pay, u.ID, 29.80, 19.80)

		if insufficientAfterRelease {
			require.NoError(t, users.DeductBalance(ctx, u.ID, 29.80))
			require.NoError(t, users.UpdateBalance(ctx, u.ID, 60))
		}
		notify := &payment.PaymentNotification{
			OrderID: order.OutTradeNo, TradeNo: "local-late-trade", Amount: order.PayAmount,
			Status: payment.NotificationStatusSuccess, Metadata: map[string]string{"pid": merchant},
		}
		err = pay.HandlePaymentNotification(ctx, notify, payment.TypeEasyPay)
		if insufficientAfterRelease {
			require.ErrorIs(t, err, service.ErrRechargedBalanceNotEnough)
			require.NoError(t, pay.HandlePaymentNotification(ctx, notify, payment.TypeEasyPay))
			failed, err := client.PaymentOrder.Get(ctx, order.OrderID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusFailed, failed.Status)
			require.True(t, failed.CompletedAt == nil)
			assertCheckoutWallet(t, pay, u.ID, 60, 0)
		} else {
			require.NoError(t, err)
			require.NoError(t, pay.HandlePaymentNotification(ctx, notify, payment.TypeEasyPay))
			assertCheckoutWallet(t, pay, u.ID, 10.30, 0.30)
		}
		refund, result, err := pay.PrepareRefund(ctx, order.OrderID, 0, "local full refund", false, false)
		require.NoError(t, err)
		require.Nil(t, result)
		require.Equal(t, 1.0, refund.GatewayAmount)
		result, err = pay.ExecuteRefund(ctx, refund)
		require.NoError(t, err)
		require.True(t, result.Success)
		if insufficientAfterRelease {
			assertCheckoutWallet(t, pay, u.ID, 60, 0)
		} else {
			assertCheckoutWallet(t, pay, u.ID, 29.80, 19.80)
		}
	}
}

func TestSubscriptionWalletMigrationPreservesLegacyBalancesAndNewPrincipal(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
		CREATE SCHEMA subscription_wallet_migration_test;
		SET LOCAL search_path = subscription_wallet_migration_test;
		CREATE TABLE users (id BIGINT PRIMARY KEY, balance NUMERIC, total_recharged NUMERIC);
		CREATE TABLE payment_orders (id BIGINT PRIMARY KEY, user_id BIGINT, amount NUMERIC, bonus_amount NUMERIC, refund_amount NUMERIC, status TEXT);
		INSERT INTO users VALUES (1, 60, 0), (2, 10, 20), (3, 80, 100);
		INSERT INTO payment_orders VALUES (1, 2, 20, 0, 0, 'COMPLETED'), (2, 3, 100, 20, 40, 'PARTIALLY_REFUNDED');
	`)
	require.NoError(t, err)
	content, err := migrations.FS.ReadFile("254_add_subscription_recharged_balance.sql")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(content))
	require.NoError(t, err)
	var total, recharged, eligible float64
	for i, amounts := range [][2]float64{{60, 0}, {10, 20}, {80, 100}} {
		err := tx.QueryRowContext(ctx, "SELECT balance, total_recharged, recharged_balance FROM users WHERE id = $1", i+1).Scan(&total, &recharged, &eligible)
		require.NoError(t, err)
		require.Equal(t, amounts, [2]float64{total, recharged})
		require.Zero(t, eligible)
	}
	_, err = tx.ExecContext(ctx, "UPDATE users SET recharged_balance = 5, balance = balance + 5, total_recharged = total_recharged + 5 WHERE id = 2")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(content))
	require.NoError(t, err)
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT balance, total_recharged, recharged_balance FROM users WHERE id = 2").Scan(&total, &recharged, &eligible))
	require.Equal(t, [3]float64{15, 25, 5}, [3]float64{total, recharged, eligible})
}

func TestSubscriptionWalletPrecisionAndRecoveryDeadlineMigration(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
		CREATE TEMP TABLE payment_orders (
			id BIGINT PRIMARY KEY, pay_amount DECIMAL(20,2), balance_status TEXT,
			status TEXT, paid_at TIMESTAMPTZ, expires_at TIMESTAMPTZ
		);
		CREATE TEMP TABLE payment_audit_logs (order_id TEXT, action TEXT, created_at TIMESTAMPTZ);
		INSERT INTO payment_orders VALUES
		  (1, 20, 'RELEASED', 'EXPIRED', NULL, '2025-01-01T00:00:00Z'),
		  (2, 20.50, 'RELEASED', 'CANCELLED', NULL, '2025-01-01T00:00:00Z'),
		  (3, 20.50, 'RELEASED', 'CANCELLED', NULL, '2025-01-01T00:00:00Z');
		INSERT INTO payment_audit_logs VALUES ('2', 'ORDER_CANCELLED', '2025-01-01T00:02:00Z');
	`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("255_add_payment_refund_attempt_identity.sql")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	var payAmount float64
	var deadline time.Time
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT pay_amount, wallet_recovery_deadline FROM payment_orders WHERE id=1").Scan(&payAmount, &deadline))
	require.Equal(t, 20.0, payAmount, "old whole-unit JPY amount")
	require.True(t, deadline.Equal(time.Date(2025, 1, 1, 0, 5, 0, 0, time.UTC)))
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT pay_amount, wallet_recovery_deadline FROM payment_orders WHERE id=2").Scan(&payAmount, &deadline))
	require.Equal(t, 20.5, payAmount, "old CNY amount")
	require.True(t, deadline.Equal(time.Date(2025, 1, 1, 0, 7, 0, 0, time.UTC)))
	var unknown bool
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT wallet_recovery_deadline IS NULL FROM payment_orders WHERE id=3").Scan(&unknown))
	require.True(t, unknown)
	_, err = tx.ExecContext(ctx, "UPDATE payment_orders SET pay_amount=0.251, expires_at='2025-02-01T00:00:00Z' WHERE id=1")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT pay_amount, wallet_recovery_deadline FROM payment_orders WHERE id=1").Scan(&payAmount, &deadline))
	require.Equal(t, 0.251, payAmount)
	require.True(t, deadline.Equal(time.Date(2025, 1, 1, 0, 5, 0, 0, time.UTC)))
}

func TestSubscriptionWalletUsageAndPromotionsKeepSpentPrincipalRetired(t *testing.T) {
	ctx := context.Background()
	client, checkout, _, users, _ := newWalletPaymentTest(t)
	user := mustCreateUser(t, client, &service.User{})
	recharge := createWalletRechargeTestOrder(t, client, user, 20, 0, service.OrderStatusPaid)
	require.NoError(t, checkout.ExecuteBalanceFulfillment(ctx, recharge.ID))

	promo := service.NewPromoService(NewPromoCodeRepository(client), users, nil, client, nil)
	grant := func() {
		code, err := promo.Create(ctx, &service.CreatePromoCodeInput{Code: uuid.NewString()[:20], BonusAmount: 10, MaxUses: 1})
		require.NoError(t, err)
		require.NoError(t, promo.ApplyPromoCode(ctx, user.ID, code.Code))
	}
	grant()
	assertCheckoutWallet(t, checkout, user.ID, 30, 20)
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "fixture-" + uuid.NewString(), Name: "wallet"})
	account := mustCreateAccount(t, client, &service.Account{Name: "wallet-" + uuid.NewString(), Type: service.AccountTypeAPIKey})
	billing := NewUsageBillingRepository(client, integrationDB)
	for _, step := range []struct{ cost, total, eligible float64 }{{8, 22, 20}, {7, 15, 15}} {
		applied, err := billing.Apply(ctx, &service.UsageBillingCommand{
			UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, AccountType: service.AccountTypeAPIKey,
			RequestID: uuid.NewString(), BalanceCost: step.cost,
		})
		require.NoError(t, err)
		require.True(t, applied.Applied)
		assertCheckoutWallet(t, checkout, user.ID, step.total, step.eligible)
	}
	grant()
	assertCheckoutWallet(t, checkout, user.ID, 25, 15)
	balanceChange, err := users.AdjustBalance(ctx, user.ID, 5)
	require.NoError(t, err)
	require.Equal(t, 30.0, balanceChange.New)
	assertCheckoutWallet(t, checkout, user.ID, 30, 15)
}
