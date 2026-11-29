//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	"github.com/Wei-Shaw/sub2api/ent/usersubscription"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func walletTestCheckoutService(t *testing.T, client *dbent.Client, users service.UserRepository, rate, fee string, affiliate *service.AffiliateService) (*service.PaymentService, *service.PaymentConfigService) {
	t.Helper()
	ctx := context.Background()
	settings := NewSettingRepository(client)
	values := map[string]string{
		service.SettingPaymentEnabled:           "true",
		service.SettingSubscriptionUSDToCNYRate: rate,
		service.SettingRechargeFeeRate:          fee,
	}
	previous := make(map[string]string, len(values))
	for key := range values {
		value, err := settings.GetValue(ctx, key)
		if err != nil {
			require.ErrorIs(t, err, service.ErrSettingNotFound)
		}
		previous[key] = value
	}
	require.NoError(t, settings.SetMultiple(ctx, values))
	t.Cleanup(func() { _ = settings.SetMultiple(ctx, previous) })
	cfg := service.NewPaymentConfigService(client, settings, nil)
	groups := NewGroupRepository(client, integrationDB)
	subs := service.NewSubscriptionService(groups, NewUserSubscriptionRepository(client), nil, client, nil)
	t.Cleanup(subs.Stop)
	pay := service.NewPaymentService(client, payment.NewRegistry(), payment.NewDefaultLoadBalancer(client, nil), nil, subs, cfg, users, groups, affiliate)
	return pay, cfg
}

func submitWalletCheckout(t *testing.T, pay *service.PaymentService, cfg *service.PaymentConfigService, userID, planID int64, method string, useBalance bool, expected *service.SubscriptionCheckoutQuote) (*httptest.ResponseRecorder, service.CreateOrderResponse) {
	t.Helper()
	engine := gin.New()
	paymentHandler := handler.NewPaymentHandler(pay, cfg)
	engine.POST("/api/v1/payment/orders", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID})
		paymentHandler.CreateOrder(c)
	})
	body, err := json.Marshal(handler.CreateOrderRequest{
		PaymentType: method, OrderType: payment.OrderTypeSubscription, PlanID: planID, UseBalance: useBalance, ExpectedQuote: expected,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payment/orders", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	var result struct{ Data service.CreateOrderResponse }
	if recorder.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
	}
	return recorder, result.Data
}

func creditCheckoutFixture(t *testing.T, ctx context.Context, client *dbent.Client, users service.UserRepository, pay *service.PaymentService, principal float64) *service.User {
	t.Helper()
	user := mustCreateUser(t, client, &service.User{Balance: 10})
	recharge := createWalletRechargeTestOrder(t, client, user, principal, 0, service.OrderStatusPaid)
	require.NoError(t, pay.ExecuteBalanceFulfillment(ctx, recharge.ID))
	return user
}

func TestSubscriptionWalletRequestHonorsInstanceLimits(t *testing.T) {
	ctx := context.Background()
	client, recharge, _, users, plan := newWalletPaymentTest(t)
	pay, cfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
	method := "fixture_limits"
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mapi.php" {
			require.NoError(t, r.ParseForm())
			require.Equal(t, "higher", r.Form.Get("pid"))
			require.Equal(t, "3.00", r.Form.Get("money"))
			calls.Add(1)
			_, _ = fmt.Fprint(w, `{"code":1,"trade_no":"limit-test","qrcode":"https://example.test/local"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"code":1,"status":0}`)
	}))
	t.Cleanup(gateway.Close)
	addInstance := func(name string, min, daily float64) *dbent.PaymentProviderInstance {
		config, err := json.Marshal(map[string]string{
			"pid": name, "pkey": "fixture-key", "apiBase": gateway.URL,
			"notifyUrl": gateway.URL, "returnUrl": gateway.URL,
			"customMethods": `[{"type":"fixture_limits","upstreamType":"alipay","displayName":"Fixture"}]`,
		})
		require.NoError(t, err)
		instance, err := client.PaymentProviderInstance.Create().
			SetProviderKey(payment.TypeEasyPay).SetName(name).SetSupportedTypes(method).
			SetConfig(string(config)).SetPaymentMode("qrcode").
			SetLimits(fmt.Sprintf(`{"%s":{"singleMin":%g,"dailyLimit":%g}}`, method, min, daily)).
			SetEnabled(true).Save(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(instance.ID).Exec(ctx) })
		return instance
	}
	lower := addInstance("lower", 1, 1)
	higher := addInstance("higher", 3, 3)

	// Reserve the lower-minimum instance's remaining daily capacity.
	loadUser := mustCreateUser(t, client, &service.User{})
	load := createWalletRechargeTestOrder(t, client, loadUser, 1, 0, service.OrderStatusCompleted)
	_, err := client.ExecContext(ctx, "UPDATE payment_orders SET provider_instance_id = $1, created_at = NOW() WHERE id = $2",
		strconv.FormatInt(lower.ID, 10), load.ID)
	require.NoError(t, err)

	buyer := creditCheckoutFixture(t, ctx, client, users, recharge, 19)
	stale := &service.SubscriptionCheckoutQuote{BalanceAmount: 19, PayAmount: 1, Currency: "CNY"}
	recorder, _ := submitWalletCheckout(t, pay, cfg, buyer.ID, plan.ID, method, true, stale)
	require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
	require.Zero(t, calls.Load())
	count, err := client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(buyer.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	assertCheckoutWallet(t, pay, buyer.ID, 29, 19)

	actual := &service.SubscriptionCheckoutQuote{BalanceAmount: 17, PayAmount: 3, Currency: "CNY"}
	recorder, created := submitWalletCheckout(t, pay, cfg, buyer.ID, plan.ID, method, true, actual)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, int32(1), calls.Load())
	order, err := client.PaymentOrder.Get(ctx, created.OrderID)
	require.NoError(t, err)
	require.Equal(t, strconv.FormatInt(higher.ID, 10), *order.ProviderInstanceID)
	require.Equal(t, 3.0, order.PayAmount)
	require.Equal(t, "FROZEN", order.BalanceStatus)
	assertCheckoutWallet(t, pay, buyer.ID, 12, 2)

	other := creditCheckoutFixture(t, ctx, client, users, recharge, 19)
	recorder, _ = submitWalletCheckout(t, pay, cfg, other.ID, plan.ID, method, true, nil)
	require.Equal(t, http.StatusTooManyRequests, recorder.Code, recorder.Body.String())
	require.Equal(t, int32(1), calls.Load())
	assertCheckoutWallet(t, pay, other.ID, 29, 19)
	otherStored, err := client.User.Get(ctx, other.ID)
	require.NoError(t, err)
	require.Zero(t, otherStored.FrozenRechargedBalance)
	count, err = client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(other.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	_, err = client.PaymentProviderInstance.UpdateOneID(higher.ID).SetLimits(`{"fixture_limits":{"singleMin":30}}`).Save(ctx)
	require.NoError(t, err)
	recorder, _ = submitWalletCheckout(t, pay, cfg, other.ID, plan.ID, method, true, nil)
	require.Equal(t, http.StatusTooManyRequests, recorder.Code, recorder.Body.String())
	require.Equal(t, int32(1), calls.Load())
	assertCheckoutWallet(t, pay, other.ID, 29, 19)

	pure := creditCheckoutFixture(t, ctx, client, users, recharge, 20)
	recorder, created = submitWalletCheckout(t, pay, cfg, pure.ID, plan.ID, method, true, nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "CAPTURED", created.BalanceStatus)
	require.Equal(t, int32(1), calls.Load())
}

type walletRefundHTTPTransport func(*http.Request) (*http.Response, error)

func (f walletRefundHTTPTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSubscriptionWalletGatewayThreeDecimalRequestLifecycle(t *testing.T) {
	ctx := context.Background()
	client, recharge, _, users, plan := newWalletPaymentTest(t)
	pay, cfg := walletTestCheckoutService(t, client, users, "0", "0.4", nil)
	buyer := creditCheckoutFixture(t, ctx, client, users, recharge, 19.75)

	const intentID = "int_fixture_0251"
	var refunds []json.Number
	var requestIDs []string
	var ackLost bool
	var queryCount atomic.Int32
	mockGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/authentication/login":
			_, _ = fmt.Fprintf(w, `{"token":"offline-fixture","expires_at":%q}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/pa/payment_intents/create":
			var payload struct {
				Amount   json.Number `json:"amount"`
				Currency string      `json:"currency"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			require.Equal(t, "0.251", payload.Amount.String())
			require.Equal(t, "KWD", payload.Currency)
			_, _ = fmt.Fprintf(w, `{"id":%q,"client_secret":"offline-fixture"}`, intentID)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/pa/payment_intents/"+intentID:
			_, _ = fmt.Fprintf(w, `{"id":%q,"amount":0.251,"currency":"KWD","status":"SUCCEEDED"}`, intentID)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/pa/refunds/create":
			var payload struct {
				Amount          json.Number `json:"amount"`
				RequestID       string      `json:"request_id"`
				PaymentIntentID string      `json:"payment_intent_id"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			require.Equal(t, intentID, payload.PaymentIntentID)
			refunds = append(refunds, payload.Amount)
			requestIDs = append(requestIDs, payload.RequestID)
			if len(refunds) == 1 {
				ackLost = true
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			_, _ = fmt.Fprintf(w, `{"id":"rfd_fixture_full","status":"SETTLED","request_id":%q,"payment_intent_id":%q,"amount":%s,"currency":"KWD"}`, payload.RequestID, intentID, payload.Amount)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/pa/refunds":
			require.Equal(t, intentID, r.URL.Query().Get("payment_intent_id"))
			require.EqualValues(t, 1, queryCount.Add(1))
			_, _ = fmt.Fprintf(w, `{"items":[{"id":"rfd_other_attempt","request_id":"other","status":"SETTLED"},{"id":"rfd_fixture_partial","request_id":%q,"payment_intent_id":%q,"amount":0.100,"currency":"KWD","status":"RECEIVED"}],"has_more":false}`, requestIDs[0], intentID)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/pa/refunds/rfd_fixture_partial":
			require.EqualValues(t, 2, queryCount.Add(1))
			_, _ = fmt.Fprintf(w, `{"id":"rfd_fixture_partial","request_id":%q,"payment_intent_id":%q,"amount":0.100,"currency":"KWD","status":"SUCCEEDED"}`, requestIDs[0], intentID)
		default:
			t.Errorf("unexpected gateway request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer mockGateway.Close()
	localURL, err := url.Parse(mockGateway.URL)
	require.NoError(t, err)
	originalTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = originalTransport }()
	http.DefaultTransport = walletRefundHTTPTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api-demo.airwallex.com" {
			return nil, fmt.Errorf("unexpected transport host in isolated gateway fixture: %s", r.URL.Host)
		}
		copy := r.Clone(r.Context())
		copy.URL.Scheme, copy.URL.Host, copy.Host = localURL.Scheme, localURL.Host, localURL.Host
		return originalTransport.RoundTrip(copy)
	})
	instance, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
		ProviderKey: payment.TypeAirwallex, Name: "Airwallex isolated", SupportedTypes: []string{payment.TypeAirwallex},
		Enabled: true, RefundEnabled: true,
		Config: map[string]string{
			"clientId": uuid.NewString(), "apiKey": "local-fixture", "webhookSecret": "local-fixture",
			"apiBase": "https://api-demo.airwallex.com/api/v1", "currency": "KWD",
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(instance.ID).Exec(ctx) })

	recorder, created := submitWalletCheckout(t, pay, cfg, buyer.ID, plan.ID, payment.TypeAirwallex, true,
		&service.SubscriptionCheckoutQuote{BalanceAmount: 19.75, PayAmount: 0.251, Currency: "KWD"})
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	stored, err := client.PaymentOrder.Get(ctx, created.OrderID)
	require.NoError(t, err)
	require.Equal(t, 0.251, stored.PayAmount)
	require.Equal(t, "KWD", service.PaymentOrderCurrency(stored))

	stored, err = pay.VerifyOrderByOutTradeNo(ctx, stored.OutTradeNo, buyer.ID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusCompleted, stored.Status)
	require.Equal(t, "CAPTURED", stored.BalanceStatus)
	assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
	entitlements, err := client.UserSubscription.Query().Where(usersubscription.UserIDEQ(buyer.ID), usersubscription.GroupIDEQ(plan.GroupID)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, entitlements)

	stats, err := pay.GetDashboardStats(ctx, 30)
	require.NoError(t, err)
	require.Equal(t, 0.251, stats.TotalAmount["KWD"])
	require.Equal(t, 0.251, stats.TodayAmount["KWD"])
	require.Equal(t, 0.251, stats.AvgAmount["KWD"])
	require.Equal(t, 0.251, stats.DailySeries[len(stats.DailySeries)-1].Amount["KWD"])
	require.Equal(t, 0.251, stats.TopUsers["KWD"][0].Amount)
	require.Condition(t, func() bool {
		for _, method := range stats.PaymentMethods {
			if method.Type == payment.TypeAirwallex {
				return method.Amount["KWD"] == 0.251
			}
		}
		return false
	}, "Airwallex must show KWD 0.251 even when other currencies use the same provider")

	refund, early, err := pay.PrepareRefund(ctx, stored.ID, 19.85, "partial fixture refund", false, false)
	require.NoError(t, err)
	require.Nil(t, early)
	result, err := pay.ExecuteRefund(ctx, refund)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.True(t, ackLost)
	assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
	for _, amount := range []float64{19.85, 19.9} {
		_, _, err := pay.PrepareRefund(ctx, stored.ID, amount, "retry", false, false)
		require.Error(t, err)
	}
	require.Len(t, refunds, 1)
	result, err = pay.QueryAndFinalizeRefund(ctx, stored.ID)
	require.NoError(t, err)
	require.False(t, result.Success)
	assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
	result, err = pay.QueryAndFinalizeRefund(ctx, stored.ID)
	require.NoError(t, err)
	require.True(t, result.Success)
	_, err = pay.QueryAndFinalizeRefund(ctx, stored.ID)
	require.Error(t, err)
	require.Equal(t, int32(2), queryCount.Load())
	stored, err = client.PaymentOrder.Get(ctx, stored.ID)
	require.NoError(t, err)
	require.Equal(t, 19.85, stored.SettledRefundAmount)
	require.Equal(t, service.OrderStatusPartiallyRefunded, stored.Status)
	assertCheckoutWallet(t, pay, buyer.ID, 29.75, 19.75)

	refund, early, err = pay.PrepareRefund(ctx, stored.ID, 0, "remaining fixture refund", false, false)
	require.NoError(t, err)
	require.Nil(t, early)
	result, err = pay.ExecuteRefund(ctx, refund)
	require.NoError(t, err)
	require.True(t, result.Success)
	stored, err = client.PaymentOrder.Get(ctx, stored.ID)
	require.NoError(t, err)
	require.Equal(t, 20.0, stored.SettledRefundAmount)
	require.Equal(t, service.OrderStatusRefunded, stored.Status)
	require.Equal(t, []json.Number{"0.1", "0.151"}, refunds)
	require.NotEqual(t, requestIDs[0], requestIDs[1])
	history, err := client.RedeemCode.Query().Where(redeemcode.UsedByEQ(buyer.ID), redeemcode.TypeEQ(service.RedeemTypeSubscriptionBalance)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, history)
	assertCheckoutWallet(t, pay, buyer.ID, 29.75, 19.75)

	// Older whole-unit gateways still reject a fractional base when the
	// purchaser turns the deduction off or has only promotional balance.
	updatedConfig := strings.Replace(instance.Config, `"KWD"`, `"JPY"`, 1)
	require.NotEqual(t, instance.Config, updatedConfig)
	_, err = client.PaymentProviderInstance.UpdateOneID(instance.ID).SetConfig(updatedConfig).Save(ctx)
	require.NoError(t, err)
	plan, err = client.SubscriptionPlan.UpdateOneID(plan.ID).SetPrice(20.50).Save(ctx)
	require.NoError(t, err)
	giftOnly := mustCreateUser(t, client, &service.User{Balance: 30})
	for _, userID := range []int64{buyer.ID, giftOnly.ID} {
		recorder, _ := submitWalletCheckout(t, pay, cfg, userID, plan.ID, payment.TypeAirwallex, false, nil)
		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		require.Contains(t, recorder.Body.String(), "INVALID_AMOUNT")
	}
	assertCheckoutWallet(t, pay, giftOnly.ID, 30, 0)
}

func TestSubscriptionWalletCapturedFulfillmentFailureCanRetryOrRefund(t *testing.T) {
	for _, refundInstead := range []bool{false, true} {
		t.Run(fmt.Sprintf("refund=%t", refundInstead), func(t *testing.T) {
			ctx := context.Background()
			client, recharge, _, users, plan := newWalletPaymentTest(t)
			settings := NewSettingRepository(client)
			affiliateSettings := map[string]string{
				service.SettingKeyAffiliateEnabled:    "true",
				service.SettingKeyAffiliateRebateRate: "10",
			}
			before := make(map[string]string, len(affiliateSettings))
			for name := range affiliateSettings {
				val, err := settings.GetValue(ctx, name)
				if err != nil {
					require.ErrorIs(t, err, service.ErrSettingNotFound)
				}
				before[name] = val
			}
			require.NoError(t, settings.SetMultiple(ctx, affiliateSettings))
			t.Cleanup(func() { _ = settings.SetMultiple(ctx, before) })
			affiliateRepo := NewAffiliateRepository(client, integrationDB)
			affiliate := service.NewAffiliateService(affiliateRepo, service.NewSettingService(settings, &config.Config{}), nil, nil)
			pay, cfg := walletTestCheckoutService(t, client, users, "1", "0", affiliate)
			buyer := creditCheckoutFixture(t, ctx, client, users, recharge, 15)
			inviter := mustCreateUser(t, client, &service.User{})
			_, err := affiliateRepo.EnsureUserAffiliate(ctx, inviter.ID)
			require.NoError(t, err)
			_, err = affiliateRepo.EnsureUserAffiliate(ctx, buyer.ID)
			require.NoError(t, err)
			bound, err := affiliateRepo.BindInviter(ctx, buyer.ID, inviter.ID)
			require.NoError(t, err)
			require.True(t, bound)

			// Renew an existing entitlement. It must extend once after capture.
			groupRepo := NewGroupRepository(client, integrationDB)
			subSvc := service.NewSubscriptionService(groupRepo, NewUserSubscriptionRepository(client), nil, client, nil)
			t.Cleanup(subSvc.Stop)
			existing, _, err := subSvc.AssignOrExtendSubscription(ctx, &service.AssignSubscriptionInput{
				UserID: buyer.ID, GroupID: plan.GroupID, ValidityDays: 7,
			})
			require.NoError(t, err)
			var refundCalls atomic.Int32
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("act") == "refund" {
					refundCalls.Add(1)
					_, _ = fmt.Fprint(w, `{"code":1}`)
					return
				}
				_, _ = fmt.Fprint(w, `{"code":1,"trade_no":"captured-fixture","qrcode":"https://example.test/local"}`)
			}))
			defer gw.Close()
			merchant := "captured-merchant"
			method := "fixture_capture"
			inst, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
				ProviderKey: payment.TypeEasyPay, Name: merchant, SupportedTypes: []string{method},
				Enabled: true, RefundEnabled: true, PaymentMode: "qrcode",
				Config: map[string]string{
					"pid": merchant, "pkey": "local-fixture", "apiBase": gw.URL, "notifyUrl": gw.URL, "returnUrl": gw.URL,
					"customMethods": `[{"type":"fixture_capture","upstreamType":"alipay","displayName":"Capture fixture"}]`,
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(inst.ID).Exec(ctx) })
			recorder, created := submitWalletCheckout(t, pay, cfg, buyer.ID, plan.ID, method, true, nil)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

			injected := true
			client.PaymentOrder.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(ctx context.Context, mut dbent.Mutation) (dbent.Value, error) {
					if update, ok := mut.(*dbent.PaymentOrderMutation); ok && injected {
						status, _ := update.Status()
						if status == service.OrderStatusCompleted {
							return nil, fmt.Errorf("completion write unavailable after capture")
						}
					}
					return next.Mutate(ctx, mut)
				})
			})
			notice := &payment.PaymentNotification{
				OrderID: created.OutTradeNo, TradeNo: "captured-fixture", Amount: 5,
				Status: payment.ProviderStatusSuccess, Metadata: map[string]string{"pid": merchant},
			}
			require.ErrorContains(t, pay.HandlePaymentNotification(ctx, notice, payment.TypeEasyPay), "completion write unavailable after capture")
			injected = false
			stored, err := client.PaymentOrder.Get(ctx, created.OrderID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusFailed, stored.Status)
			require.Equal(t, "CAPTURED", stored.BalanceStatus)
			entitlement, err := client.UserSubscription.Get(ctx, existing.ID)
			require.NoError(t, err)
			wantUntil := existing.ExpiresAt.AddDate(0, 0, *stored.SubscriptionDays)
			require.True(t, wantUntil.Equal(entitlement.ExpiresAt))
			require.Equal(t, 0.5, querySingleFloat(t, ctx, client,
				"SELECT COALESCE(SUM(amount), 0)::double precision FROM user_affiliate_ledger WHERE source_order_id=$1", stored.ID))
			assertCheckoutWallet(t, pay, buyer.ID, 10, 0)

			_, err = client.Group.UpdateOneID(plan.GroupID).SetStatus("inactive").Save(ctx)
			require.NoError(t, err)
			if refundInstead {
				refund, early, err := pay.PrepareRefund(ctx, stored.ID, 0, "refund after capture", false, true)
				require.NoError(t, err)
				require.Nil(t, early)
				result, err := pay.ExecuteRefund(ctx, refund)
				require.NoError(t, err)
				require.True(t, result.Success)
				require.Equal(t, int32(1), refundCalls.Load())
				entitlement, err = client.UserSubscription.Get(ctx, existing.ID)
				require.NoError(t, err)
				require.True(t, existing.ExpiresAt.Equal(entitlement.ExpiresAt))
				assertCheckoutWallet(t, pay, buyer.ID, 25, 15)
			} else {
				require.NoError(t, pay.RetryFulfillment(ctx, stored.ID))
				require.NoError(t, pay.HandlePaymentNotification(ctx, notice, payment.TypeEasyPay))
				entitlement, err = client.UserSubscription.Get(ctx, existing.ID)
				require.NoError(t, err)
				require.True(t, wantUntil.Equal(entitlement.ExpiresAt))
				stored, err = client.PaymentOrder.Get(ctx, stored.ID)
				require.NoError(t, err)
				require.Equal(t, service.OrderStatusCompleted, stored.Status)
				assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
			}
			var rebateCount int
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_affiliate_ledger WHERE source_order_id=$1", stored.ID).Scan(&rebateCount))
			require.Equal(t, 1, rebateCount)
		})
	}
}

type checkoutSelectionBarrier struct {
	payment.LoadBalancer
	picks  atomic.Int32
	ready  chan struct{}
	resume chan struct{}
}

func (g *checkoutSelectionBarrier) SelectInstance(ctx context.Context, provider, method string, strategy payment.Strategy, amount float64) (*payment.InstanceSelection, error) {
	selection, err := g.LoadBalancer.SelectInstance(ctx, provider, method, strategy, amount)
	if err != nil || selection == nil || g.picks.Add(1) > 2 {
		return selection, err
	}
	g.ready <- struct{}{}
	select {
	case <-g.resume:
		return selection, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestSubscriptionWalletRechargeAndSubscriptionShareInstanceCapacity(t *testing.T) {
	for _, limit := range []int{2, 0} {
		t.Run(fmt.Sprintf("dailyLimit=%d", limit), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			client, recharge, _, users, plan := newWalletPaymentTest(t)
			_, cfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
			groups := NewGroupRepository(client, integrationDB)
			subs := service.NewSubscriptionService(groups, NewUserSubscriptionRepository(client), nil, client, nil)
			t.Cleanup(subs.Stop)
			barrier := &checkoutSelectionBarrier{
				LoadBalancer: payment.NewDefaultLoadBalancer(client, nil),
				ready:        make(chan struct{}, 2), resume: make(chan struct{}),
			}
			pay := service.NewPaymentService(client, payment.NewRegistry(), barrier, nil, subs, cfg, users, groups, nil)

			var sends atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sends.Add(1)
				_, _ = fmt.Fprint(w, `{"code":1,"trade_no":"capacity-fixture","qrcode":"https://example.test/local"}`)
			}))
			defer gateway.Close()
			method := "fixture_shared"
			inst, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
				ProviderKey: payment.TypeEasyPay, Name: "shared capacity", Enabled: true, SupportedTypes: []string{method},
				PaymentMode: "qrcode", Limits: fmt.Sprintf(`{"fixture_shared":{"dailyLimit":%d}}`, limit),
				Config: map[string]string{
					"pid": "shared-capacity", "pkey": "local-fixture", "apiBase": gateway.URL,
					"notifyUrl": gateway.URL, "returnUrl": gateway.URL,
					"customMethods": `[{"type":"fixture_shared","upstreamType":"alipay","displayName":"Shared"}]`,
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(inst.ID).Exec(context.Background()) })

			buyer := creditCheckoutFixture(t, ctx, client, users, recharge, 18)
			topper := mustCreateUser(t, client, &service.User{})
			engine := gin.New()
			h := handler.NewPaymentHandler(pay, cfg)
			engine.POST("/api/v1/payment/orders", func(c *gin.Context) {
				id, _ := strconv.ParseInt(c.GetHeader("X-Fixture-User"), 10, 64)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: id})
				h.CreateOrder(c)
			})
			requests := []struct {
				userID int64
				data   handler.CreateOrderRequest
			}{
				{buyer.ID, handler.CreateOrderRequest{OrderType: payment.OrderTypeSubscription, PlanID: plan.ID, UseBalance: true, PaymentType: method}},
				{topper.ID, handler.CreateOrderRequest{OrderType: payment.OrderTypeBalance, Amount: 2, PaymentType: method}},
			}
			responses := make(chan *httptest.ResponseRecorder, len(requests))
			for _, request := range requests {
				body, err := json.Marshal(request.data)
				require.NoError(t, err)
				go func() {
					recorder := httptest.NewRecorder()
					req := httptest.NewRequest(http.MethodPost, "/api/v1/payment/orders", strings.NewReader(string(body))).WithContext(ctx)
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("X-Fixture-User", strconv.FormatInt(request.userID, 10))
					engine.ServeHTTP(recorder, req)
					responses <- recorder
				}()
			}
			for range 2 {
				select {
				case <-barrier.ready:
				case <-ctx.Done():
					t.Fatal("both checkout requests must select from the same unused capacity")
				}
			}
			close(barrier.resume)
			wantCodes := []int{http.StatusOK, http.StatusOK}
			accepted := 2
			if limit > 0 {
				wantCodes[1] = http.StatusTooManyRequests
				accepted = 1
			}
			codes := make([]int, 0, len(requests))
			for range requests {
				res := <-responses
				if res.Code != http.StatusOK {
					require.Contains(t, res.Body.String(), "NO_AVAILABLE_INSTANCE")
				}
				codes = append(codes, res.Code)
			}
			require.ElementsMatch(t, wantCodes, codes)
			require.Equal(t, int32(accepted), sends.Load())
			orders, err := client.PaymentOrder.Query().Where(paymentorder.ProviderInstanceIDEQ(strconv.FormatInt(inst.ID, 10))).All(ctx)
			require.NoError(t, err)
			require.Len(t, orders, accepted)
			var mixedAccepted bool
			var capacity float64
			for _, order := range orders {
				capacity += order.PayAmount
				require.Equal(t, service.OrderStatusPending, order.Status)
				if order.OrderType == payment.OrderTypeSubscription {
					mixedAccepted = true
					require.Equal(t, "FROZEN", order.BalanceStatus)
					require.Equal(t, 18.0, order.BalanceAmount)
				} else {
					require.Equal(t, "NONE", order.BalanceStatus)
				}
			}
			require.Equal(t, float64(accepted)*2, capacity)
			stored, err := client.User.Get(ctx, buyer.ID)
			require.NoError(t, err)
			if mixedAccepted {
				require.Equal(t, 18.0, stored.FrozenRechargedBalance)
				assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
			} else {
				require.Zero(t, stored.FrozenRechargedBalance)
				assertCheckoutWallet(t, pay, buyer.ID, 28, 18)
			}
			assertCheckoutWallet(t, pay, topper.ID, 0, 0)
			pure := creditCheckoutFixture(t, ctx, client, users, recharge, 20)
			recorder, settled := submitWalletCheckout(t, pay, cfg, pure.ID, plan.ID, method, true, nil)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			require.Equal(t, "CAPTURED", settled.BalanceStatus)
			require.Equal(t, int32(accepted), sends.Load())
		})
	}
}
