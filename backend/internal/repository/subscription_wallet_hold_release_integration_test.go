//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/ent/usersubscription"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func setupEasyPayPopupWalletFixture(
	t *testing.T,
	queryHandler func(w http.ResponseWriter, r *http.Request),
) (*dbent.Client, *service.PaymentService, *service.PaymentConfigService, service.UserRepository, *dbent.SubscriptionPlan, *dbent.PaymentProviderInstance, string, string) {
	t.Helper()
	ctx := context.Background()
	client, _, _, users, plan := newWalletPaymentTest(t)
	method := "wallet_popup_" + uuid.NewString()[:8]
	merchant := "wallet-popup-" + uuid.NewString()[:8]
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("act") {
		case "order":
			queryHandler(w, r)
		case "refund":
			_, _ = fmt.Fprint(w, `{"code":1}`)
		default:
			t.Errorf("unexpected gateway call %s", r.URL.String())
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
		service.SettingPaymentEnabled:           "true",
		service.SettingSubscriptionUSDToCNYRate: "2",
	}))
	t.Cleanup(func() {
		_ = settings.SetMultiple(ctx, map[string]string{
			service.SettingPaymentEnabled:           enabledBefore,
			service.SettingSubscriptionUSDToCNYRate: fxBefore,
		})
	})

	key := make([]byte, 32)
	cfg := service.NewPaymentConfigService(client, settings, key)
	instance, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
		ProviderKey: payment.TypeEasyPay, Name: merchant, SupportedTypes: []string{method},
		Enabled: true, RefundEnabled: true, PaymentMode: "popup",
		Limits: fmt.Sprintf(`{%q:{"singleMin":1}}`, method),
		Config: map[string]string{
			"pid": merchant, "pkey": "local-fixture", "apiBase": gateway.URL,
			"notifyUrl": gateway.URL, "returnUrl": gateway.URL,
			"customMethods": fmt.Sprintf(`[{"type":%q,"upstreamType":"alipay","displayName":"Local fixture"}]`, method),
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(instance.ID).Exec(context.Background()) })

	groups := NewGroupRepository(client, integrationDB)
	subRepo := NewUserSubscriptionRepository(client)
	subs := service.NewSubscriptionService(groups, subRepo, nil, client, nil)
	t.Cleanup(subs.Stop)
	redeem := service.NewRedeemService(NewRedeemCodeRepository(client), users, subs, nil, nil, client, nil, nil)
	pay := service.NewPaymentService(client, payment.NewRegistry(), payment.NewDefaultLoadBalancer(client, key), redeem, subs, cfg, users, groups, nil)
	return client, pay, cfg, users, plan, instance, method, merchant
}

// Regression test based directly on PR #117 independent review reproducer:
// an unopened EasyPay popup mixed order where upstream answers 订单号不存在
// stays conservatively frozen before expiry, and releases 19.50 USD back to
// recharged_balance once expired.
func TestB1ExpiredUnopenedEasyPayPopupOrderReleasesFrozenPrincipal(t *testing.T) {
	ctx := context.Background()
	client, pay, _, users, plan, _, method, _ := setupEasyPayPopupWalletFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"code":-1,"msg":"订单号不存在"}`)
	})

	u := mustCreateUser(t, client, &service.User{Balance: 10})
	recharge := createWalletRechargeTestOrder(t, client, u, 19.80, 0, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))

	order, err := pay.CreateOrder(ctx, service.CreateOrderRequest{
		UserID: u.ID, OrderType: payment.OrderTypeSubscription, UseBalance: true, PaymentType: method, PlanID: plan.ID,
	})
	require.NoError(t, err)
	require.Equal(t, 19.50, order.BalanceAmount)
	require.Equal(t, 1.0, order.PayAmount)
	require.Equal(t, "FROZEN", order.BalanceStatus)

	// Before expiry: user cancel & admin cancel remain conservative.
	_, userErr := pay.CancelOrder(ctx, order.OrderID, u.ID)
	require.Equal(t, "PAYMENT_STATUS_UNCONFIRMED", infraerrors.Reason(userErr))
	_, adminErr := pay.AdminCancelOrder(ctx, order.OrderID)
	require.Equal(t, "PAYMENT_STATUS_UNCONFIRMED", infraerrors.Reason(adminErr))

	// Expire the order and run ExpireTimedOutOrders.
	_, err = client.PaymentOrder.UpdateOneID(order.OrderID).SetExpiresAt(time.Now().Add(-time.Hour)).Save(ctx)
	require.NoError(t, err)
	n, expireErr := pay.ExpireTimedOutOrders(ctx)
	require.NoError(t, expireErr)
	require.GreaterOrEqual(t, n, 1)

	current, err := client.PaymentOrder.Get(ctx, order.OrderID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusExpired, current.Status)
	require.Equal(t, "RELEASED", current.BalanceStatus)
	require.NotNil(t, current.WalletRecoveryDeadline, "5-minute recovery window must remain preserved on expiry release")

	reloaded, err := users.GetByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 29.80, reloaded.Balance)
	require.Equal(t, 19.80, reloaded.RechargedBalance)
	require.Zero(t, reloaded.FrozenRechargedBalance)
	assertCheckoutWallet(t, pay, u.ID, 29.80, 19.80)
}

func TestB1FrozenHoldRemainsConservativeOnLookupFailures(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name           string
		queryResp      func(w http.ResponseWriter, r *http.Request)
		deleteInstance bool
	}{
		{
			name: "gateway HTTP 502 transport failure",
			queryResp: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = fmt.Fprint(w, `<html>502 Bad Gateway</html>`)
			},
		},
		{
			name: "merchant does not exist configuration error",
			queryResp: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `{"code":-1,"msg":"merchant does not exist"}`)
			},
		},
		{
			name: "zh merchant not exist error",
			queryResp: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `{"code":-1,"msg":"商户不存在"}`)
			},
		},
		{
			name: "provider instance deleted causes load failure",
			queryResp: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `{"code":-1,"msg":"订单号不存在"}`)
			},
			deleteInstance: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, pay, _, users, plan, instance, method, _ := setupEasyPayPopupWalletFixture(t, tc.queryResp)
			u := mustCreateUser(t, client, &service.User{Balance: 10})
			recharge := createWalletRechargeTestOrder(t, client, u, 19.80, 0, service.OrderStatusPaid)
			require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))

			order, err := pay.CreateOrder(ctx, service.CreateOrderRequest{
				UserID: u.ID, OrderType: payment.OrderTypeSubscription, UseBalance: true, PaymentType: method, PlanID: plan.ID,
			})
			require.NoError(t, err)
			require.Equal(t, "FROZEN", order.BalanceStatus)

			if tc.deleteInstance {
				require.NoError(t, client.PaymentProviderInstance.DeleteOneID(instance.ID).Exec(ctx))
			}

			_, err = client.PaymentOrder.UpdateOneID(order.OrderID).SetExpiresAt(time.Now().Add(-time.Hour)).Save(ctx)
			require.NoError(t, err)

			_, userErr := pay.CancelOrder(ctx, order.OrderID, u.ID)
			require.Equal(t, "PAYMENT_STATUS_UNCONFIRMED", infraerrors.Reason(userErr))
			_, adminErr := pay.AdminCancelOrder(ctx, order.OrderID)
			require.Equal(t, "PAYMENT_STATUS_UNCONFIRMED", infraerrors.Reason(adminErr))
			_, expireErr := pay.ExpireTimedOutOrders(ctx)
			require.NoError(t, expireErr)

			current, err := client.PaymentOrder.Get(ctx, order.OrderID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusPending, current.Status)
			require.Equal(t, "FROZEN", current.BalanceStatus)

			reloaded, err := users.GetByID(ctx, u.ID)
			require.NoError(t, err)
			require.Equal(t, 10.30, reloaded.Balance)
			require.Equal(t, 0.30, reloaded.RechargedBalance)
			require.Equal(t, 19.50, reloaded.FrozenRechargedBalance)
		})
	}
}

func TestB1AdminForceReleaseWalletHoldAuthAuditConcurrencyAndLatePayment(t *testing.T) {
	ctx := context.Background()
	gin.SetMode(gin.TestMode)

	client, pay, cfg, users, plan, _, method, merchant := setupEasyPayPopupWalletFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		// Simulate gateway unavailable so automatic cancellation cannot confirm unpaid.
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"code":-1,"msg":"service unavailable"}`)
	})

	u := mustCreateUser(t, client, &service.User{Balance: 10})
	recharge := createWalletRechargeTestOrder(t, client, u, 19.80, 0, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))

	order, err := pay.CreateOrder(ctx, service.CreateOrderRequest{
		UserID: u.ID, OrderType: payment.OrderTypeSubscription, UseBalance: true, PaymentType: method, PlanID: plan.ID,
	})
	require.NoError(t, err)
	require.Equal(t, 19.50, order.BalanceAmount)
	require.Equal(t, "FROZEN", order.BalanceStatus)

	adminH := adminhandler.NewPaymentHandler(pay, cfg)
	callForceRelease := func(setCtx func(*gin.Context), body string) *httptest.ResponseRecorder {
		engine := gin.New()
		engine.POST("/api/v1/admin/payment/orders/:id/wallet-hold/release", func(c *gin.Context) {
			if setCtx != nil {
				setCtx(c)
			}
			adminH.ForceReleaseWalletHold(c)
		})
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/admin/payment/orders/%d/wallet-hold/release", order.OrderID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	// 1. Unauthenticated -> 401
	rec := callForceRelease(nil, `{"reason":"verified unpaid"}`)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// 2. Non-admin user -> 403
	rec = callForceRelease(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: u.ID})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleUser)
		c.Set("auth_method", service.AuditAuthMethodJWT)
	}, `{"reason":"verified unpaid"}`)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// 3. Shared admin API key (non-JWT) -> 403 WALLET_HOLD_RELEASE_LOGIN_REQUIRED
	rec = callForceRelease(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9001})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set("auth_method", "admin_api_key")
	}, `{"reason":"verified unpaid"}`)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "WALLET_HOLD_RELEASE_LOGIN_REQUIRED")

	// 4. JWT admin with empty reason -> 400 WALLET_HOLD_RELEASE_REASON_REQUIRED
	const adminActorID int64 = 4207
	rec = callForceRelease(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: adminActorID})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set("auth_method", service.AuditAuthMethodJWT)
	}, `{"reason":"   "}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "WALLET_HOLD_RELEASE_REASON_REQUIRED")

	// 5. Concurrent JWT admin force-release calls: exactly one succeeds, no double release.
	const verificationReason = "checked merchant portal: zero payment for sub2 order, ticket #991"
	var wg sync.WaitGroup
	var okCount atomic.Int32
	start := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			<-start
			r := callForceRelease(func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: adminActorID})
				c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
				c.Set("auth_method", service.AuditAuthMethodJWT)
			}, fmt.Sprintf(`{"reason":%q}`, verificationReason))
			if r.Code == http.StatusOK {
				okCount.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	require.Equal(t, int32(1), okCount.Load(), "only one concurrent force release may succeed")

	// Verify order & balance after release.
	released, err := client.PaymentOrder.Get(ctx, order.OrderID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusCancelled, released.Status)
	require.Equal(t, "RELEASED", released.BalanceStatus)
	require.NotNil(t, released.WalletRecoveryDeadline)
	require.True(t, released.WalletRecoveryDeadline.Before(time.Now().Add(time.Second)))

	reloaded, err := users.GetByID(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 29.80, reloaded.Balance)
	require.Equal(t, 19.80, reloaded.RechargedBalance)
	require.Zero(t, reloaded.FrozenRechargedBalance)

	// Verify audit record contains real operator ID and verification evidence.
	logs, err := client.PaymentAuditLog.Query().
		Where(
			paymentauditlog.OrderIDEQ(strconv.FormatInt(order.OrderID, 10)),
			paymentauditlog.ActionEQ("WALLET_HOLD_FORCE_RELEASED"),
		).All(ctx)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	require.Equal(t, fmt.Sprintf("admin:%d", adminActorID), logs[0].Operator)
	var detail map[string]any
	require.NoError(t, json.Unmarshal([]byte(logs[0].Detail), &detail))
	require.Equal(t, float64(adminActorID), detail["operator_id"])
	require.Equal(t, verificationReason, detail["reason"])

	// 6. Late payment arriving immediately after force release must be treated as
	// outside the recovery window: recorded as FAILED + PAYMENT_AFTER_EXPIRY,
	// never activating subscription or re-debiting wallet, and refundable to gateway.
	err = pay.HandlePaymentNotification(ctx, &payment.PaymentNotification{
		OrderID:  order.OutTradeNo,
		TradeNo:  "late-trade-after-force-release",
		Amount:   order.PayAmount,
		Status:   payment.NotificationStatusSuccess,
		Metadata: map[string]string{"pid": merchant},
	}, payment.TypeEasyPay)
	require.NoError(t, err)

	afterLate, err := client.PaymentOrder.Get(ctx, order.OrderID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusFailed, afterLate.Status)
	require.Equal(t, "RELEASED", afterLate.BalanceStatus)
	require.NotNil(t, afterLate.PaidAt)
	require.Nil(t, afterLate.CompletedAt)
	require.Equal(t, "late-trade-after-force-release", afterLate.PaymentTradeNo)

	// Wallet untouched and no subscription granted.
	assertCheckoutWallet(t, pay, u.ID, 29.80, 19.80)
	subCount, err := client.UserSubscription.Query().
		Where(usersubscription.UserIDEQ(u.ID), usersubscription.GroupIDEQ(plan.GroupID)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, subCount)

	// PAYMENT_AFTER_EXPIRY audit exists and manual retry fulfillment is refused.
	lateAuditCount, err := client.PaymentAuditLog.Query().
		Where(
			paymentauditlog.OrderIDEQ(strconv.FormatInt(order.OrderID, 10)),
			paymentauditlog.ActionEQ("PAYMENT_AFTER_EXPIRY"),
		).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, lateAuditCount)
	require.Equal(t, "WALLET_RECOVERY_EXPIRED", infraerrors.Reason(pay.ExecuteSubscriptionFulfillment(ctx, order.OrderID)))

	// Admin can refund the 1.00 gateway cash back to the original payment channel.
	refundPlan, early, err := pay.PrepareRefund(ctx, order.OrderID, 0, "refund late cash after force release", false, false)
	require.NoError(t, err)
	require.Nil(t, early)
	require.Equal(t, 1.0, refundPlan.GatewayAmount)
	require.Zero(t, refundPlan.WalletRefund)
	refundRes, err := pay.ExecuteRefund(ctx, refundPlan)
	require.NoError(t, err)
	require.True(t, refundRes.Success)

	finalOrder, err := client.PaymentOrder.Get(ctx, order.OrderID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusRefunded, finalOrder.Status)
	assertCheckoutWallet(t, pay, u.ID, 29.80, 19.80)
}

func TestN1PureWalletPurchaseIdempotencyAndMigration256(t *testing.T) {
	ctx := context.Background()
	gin.SetMode(gin.TestMode)

	// 1. Verify migration 256 SQL is idempotent and enforces partial unique index.
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
		CREATE TEMP TABLE payment_orders (
			id BIGINT PRIMARY KEY,
			user_id BIGINT NOT NULL
		);
		INSERT INTO payment_orders VALUES (1, 10), (2, 10);
	`)
	require.NoError(t, err)
	migrationSQL, err := migrations.FS.ReadFile("256_add_payment_order_idempotency_key.sql")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(migrationSQL))
	require.NoError(t, err)
	// Re-run migration for idempotency check.
	_, err = tx.ExecContext(ctx, string(migrationSQL))
	require.NoError(t, err)
	// Empty keys may repeat, non-empty key for same user must violate unique index.
	_, err = tx.ExecContext(ctx, `INSERT INTO payment_orders (id, user_id, client_idempotency_key) VALUES (3, 10, 'idem-1')`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO payment_orders (id, user_id, client_idempotency_key) VALUES (4, 10, 'idem-1')`)
	require.Error(t, err, "duplicate (user_id, client_idempotency_key) must fail")
	// Rollback temp schema tx before main test.
	require.NoError(t, tx.Rollback())

	// 2. Concurrent pure-wallet purchases with same idempotency_key when principal >= 3x plan price.
	client, pay, _, _, plan := newWalletPaymentTest(t)
	otherPlan, err := client.SubscriptionPlan.Create().SetName("Other wallet plan").SetPrice(20).SetGroupID(plan.GroupID).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.SubscriptionPlan.DeleteOneID(otherPlan.ID).Exec(context.Background())
	})

	u := mustCreateUser(t, client, &service.User{Balance: 0})
	recharge := createWalletRechargeTestOrder(t, client, u, 60, 0, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))
	assertCheckoutWallet(t, pay, u.ID, 60, 60)

	idemKey := "subw_" + uuid.NewString()
	req := service.CreateOrderRequest{
		UserID: u.ID, OrderType: payment.OrderTypeSubscription, PaymentType: "balance",
		PlanID: plan.ID, UseBalance: true, IdempotencyKey: idemKey,
	}

	var wg sync.WaitGroup
	results := make(chan *service.CreateOrderResponse, 4)
	errs := make(chan error, 4)
	start := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			<-start
			res, callErr := pay.CreateOrder(ctx, req)
			if callErr != nil {
				errs <- callErr
				return
			}
			results <- res
		})
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)

	for callErr := range errs {
		require.NoError(t, callErr)
	}
	var firstOrderID int64
	var firstOutTradeNo string
	var gotCount int
	for res := range results {
		gotCount++
		require.Equal(t, payment.CreatePaymentResultCompleted, res.ResultType)
		if firstOrderID == 0 {
			firstOrderID = res.OrderID
			firstOutTradeNo = res.OutTradeNo
		} else {
			require.Equal(t, firstOrderID, res.OrderID)
			require.Equal(t, firstOutTradeNo, res.OutTradeNo)
		}
	}
	require.Equal(t, 4, gotCount)

	// Exactly 1 subscription order created, balance deducted once (60 -> 40).
	orderCount, err := client.PaymentOrder.Query().
		Where(paymentorder.UserIDEQ(u.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, orderCount)
	assertCheckoutWallet(t, pay, u.ID, 40, 40)

	// Reusing the same idempotency_key for a different plan returns 409 IDEMPOTENCY_KEY_CONFLICT.
	conflictReq := req
	conflictReq.PlanID = otherPlan.ID
	_, err = pay.CreateOrder(ctx, conflictReq)
	require.Equal(t, "IDEMPOTENCY_KEY_CONFLICT", infraerrors.Reason(err))

	// HTTP layer: Header Idempotency-Key replay works and invalid key returns 400.
	settings := NewSettingRepository(client)
	cfg := service.NewPaymentConfigService(client, settings, nil)
	paymentH := handler.NewPaymentHandler(pay, cfg)
	engine := gin.New()
	engine.POST("/api/v1/payment/orders", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: u.ID})
		paymentH.CreateOrder(c)
	})

	bodyBytes, err := json.Marshal(handler.CreateOrderRequest{
		PaymentType: "balance", OrderType: payment.OrderTypeSubscription, PlanID: plan.ID, UseBalance: true,
	})
	require.NoError(t, err)

	// Replay via Idempotency-Key header returns the exact same order without deducting again.
	httpReq := httptest.NewRequest(http.MethodPost, "/api/v1/payment/orders", strings.NewReader(string(bodyBytes)))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Idempotency-Key", idemKey)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httpReq)
	require.Equal(t, http.StatusOK, rec.Code)
	var httpResp struct{ Data service.CreateOrderResponse }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &httpResp))
	require.Equal(t, firstOrderID, httpResp.Data.OrderID)
	assertCheckoutWallet(t, pay, u.ID, 40, 40)

	// Invalid characters in key -> 400 INVALID_IDEMPOTENCY_KEY.
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/payment/orders", strings.NewReader(string(bodyBytes)))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("Idempotency-Key", "bad key with spaces!")
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, badReq)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "INVALID_IDEMPOTENCY_KEY")

	// A fresh idempotency key succeeds and deducts the second $20.
	secondReq := req
	secondReq.IdempotencyKey = "subw_" + uuid.NewString()
	secondRes, err := pay.CreateOrder(ctx, secondReq)
	require.NoError(t, err)
	require.NotEqual(t, firstOrderID, secondRes.OrderID)
	assertCheckoutWallet(t, pay, u.ID, 20, 20)

	// Drain remaining principal to 0; replaying the first idempotency_key must
	// still return the completed order rather than RECHARGED_BALANCE_NOT_ENOUGH.
	thirdReq := req
	thirdReq.IdempotencyKey = "subw_" + uuid.NewString()
	_, err = pay.CreateOrder(ctx, thirdReq)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, u.ID, 0, 0)
	replayedAfterZero, err := pay.CreateOrder(ctx, req)
	require.NoError(t, err)
	require.Equal(t, firstOrderID, replayedAfterZero.OrderID)
}
