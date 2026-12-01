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
	"sync/atomic"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func walletRefundGateway(t *testing.T, ctx context.Context, client *dbent.Client, cfg *service.PaymentConfigService, loseACK bool) (*dbent.PaymentProviderInstance, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("act") == "refund":
			calls.Add(1)
			if loseACK {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			_, _ = fmt.Fprint(w, `{"code":1}`)
		case r.URL.Path == "/mapi.php":
			_, _ = fmt.Fprint(w, `{"code":1,"trade_no":"fixture-gateway-order","qrcode":"https://example.test/local"}`)
		default:
			t.Errorf("unexpected request to local gateway: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(gw.Close)
	provider, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
		ProviderKey: payment.TypeEasyPay, Name: "refund-safety", SupportedTypes: []string{"fixture_refund"},
		Enabled: true, RefundEnabled: true, PaymentMode: "qrcode",
		Config: map[string]string{
			"pid": "test-merchant", "pkey": "fixture-key", "apiBase": gw.URL, "notifyUrl": gw.URL, "returnUrl": gw.URL,
			"customMethods": `[{"type":"fixture_refund","upstreamType":"alipay","displayName":"Refund fixture"}]`,
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(provider.ID).Exec(ctx) })
	return provider, calls
}

func createRefundSafetyMixed(t *testing.T, ctx context.Context, client *dbent.Client, pay, recharge *service.PaymentService, cfg *service.PaymentConfigService, plan *dbent.SubscriptionPlan, users service.UserRepository) *dbent.PaymentOrder {
	t.Helper()
	user := creditCheckoutFixture(t, ctx, client, users, recharge, 15)
	recorder, created := submitWalletCheckout(t, pay, cfg, user.ID, plan.ID, "fixture_refund", true, nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NoError(t, pay.HandlePaymentNotification(ctx, &payment.PaymentNotification{
		OrderID: created.OutTradeNo, TradeNo: "fixture-gateway-order", Amount: created.PayAmount,
		Status: payment.ProviderStatusSuccess, Metadata: map[string]string{"pid": "test-merchant"},
	}, payment.TypeEasyPay))
	order, err := client.PaymentOrder.Get(ctx, created.OrderID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusCompleted, order.Status)
	return order
}

func walletAdminRefundRequest(pay *service.PaymentService, cfg *service.PaymentConfigService, role, method, path, body string) *httptest.ResponseRecorder {
	entitlement := func(c *gin.Context) {
		if role != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 37})
			c.Set(string(middleware.ContextKeyUserRole), role)
			c.Set("auth_method", service.AuditAuthMethodJWT)
		}
	}
	engine := gin.New()
	h := adminhandler.NewPaymentHandler(pay, cfg)
	orders := engine.Group("/api/v1/admin/payment/orders", entitlement)
	orders.POST("/:id/refund", h.ProcessRefund)
	orders.POST("/:id/refund/query", h.QueryAndFinalizeRefund)
	orders.GET("/:id/refund/reconciliation", h.GetRefundReconciliation)
	orders.POST("/:id/refund/reconciliation", h.ResolveRefundReconciliation)
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(recorder, req)
	return recorder
}

func TestSubscriptionWalletManualRefundReconciliationRequests(t *testing.T) {
	ctx := context.Background()
	client, recharge, _, users, plan := newWalletPaymentTest(t)
	pay, cfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
	_, calls := walletRefundGateway(t, ctx, client, cfg, true)
	order := createRefundSafetyMixed(t, ctx, client, pay, recharge, cfg, plan, users)
	path := fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund/reconciliation", order.ID)
	assertCheckoutWallet(t, pay, order.UserID, 10, 0)

	// The test order's merchant cannot acknowledge the original request.
	// The normal refund handler leaves the same attempt open.
	body := `{"amount":16,"reason":"isolated fixture","deduct_balance":false}`
	recorder := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost,
		fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund", order.ID), body)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "outcome is unknown")
	first, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusRefundPending, first.Status)
	require.Equal(t, int32(1), calls.Load())
	resolve := func(id string, outcome string, evidence string) string {
		return fmt.Sprintf(`{"attempt_id":%q,"outcome":%q,"evidence":%q}`, id, outcome, evidence)
	}
	for _, req := range []struct {
		method string
		role   string
		want   int
	}{
		{http.MethodGet, "", http.StatusUnauthorized},
		{http.MethodPost, "", http.StatusUnauthorized},
		{http.MethodGet, service.RoleUser, http.StatusForbidden},
		{http.MethodPost, service.RoleUser, http.StatusForbidden},
	} {
		res := walletAdminRefundRequest(pay, cfg, req.role, req.method, path, resolve(first.RefundAttemptID, "success", "fixture"))
		require.Equal(t, req.want, res.Code, res.Body.String())
	}
	get := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, get.Code, get.Body.String())
	var details struct{ Data service.ManualRefundDetails }
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &details))
	require.Equal(t, order.ID, details.Data.OrderID)
	require.Equal(t, first.RefundAttemptID, details.Data.AttemptID)
	require.Equal(t, "1.00", details.Data.GatewayAmount)
	require.Equal(t, "CNY", details.Data.Currency)
	invalid := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, path, resolve(first.RefundAttemptID, "failed", "  "))
	require.Equal(t, http.StatusBadRequest, invalid.Code)
	wrongOrder := createRefundSafetyMixed(t, ctx, client, pay, recharge, cfg, plan, users)
	wrong := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost,
		fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund/reconciliation", wrongOrder.ID), resolve(first.RefundAttemptID, "failed", "fixture"))
	require.Equal(t, http.StatusConflict, wrong.Code)

	rejected := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, path,
		resolve(first.RefundAttemptID, "failed", "merchant ledger 007 verified failed"))
	require.Equal(t, http.StatusOK, rejected.Code, rejected.Body.String())
	stored, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusCompleted, stored.Status)
	require.Zero(t, stored.RefundAmount)
	require.Zero(t, stored.SettledRefundAmount)
	require.Equal(t, int32(1), calls.Load())
	assertCheckoutWallet(t, pay, order.UserID, 10, 0)

	recorder = walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost,
		fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund", order.ID), body)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	second, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.NotEqual(t, first.RefundAttemptID, second.RefundAttemptID)
	stale := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, path,
		resolve(first.RefundAttemptID, "success", "superseded fixture"))
	require.Equal(t, http.StatusConflict, stale.Code)

	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, outcome := range []string{"success", "failed"} {
		go func() {
			<-start
			results <- walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, path,
				resolve(second.RefundAttemptID, outcome, "merchant ledger 008 verified "+outcome))
		}()
	}
	close(start)
	codes := make([]int, 0, 2)
	for range 2 {
		codes = append(codes, (<-results).Code)
	}
	require.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, codes)
	replay := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, path,
		resolve(second.RefundAttemptID, "success", "same outcome again"))
	require.Equal(t, http.StatusConflict, replay.Code)
	require.Equal(t, int32(2), calls.Load())

	audits, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)),
		paymentauditlog.ActionHasPrefix("REFUND_MANUAL:")).All(ctx)
	require.NoError(t, err)
	require.Len(t, audits, 2)
	for _, event := range audits {
		require.Equal(t, "admin:37", event.Operator)
		require.Contains(t, event.Detail, "merchant ledger")
		require.Contains(t, event.Detail, `"gatewayAmount":"1.00"`)
	}
	stored, err = client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	count, err := client.RedeemCode.Query().Where(redeemcode.UsedByEQ(order.UserID), redeemcode.TypeEQ(service.RedeemTypeSubscriptionBalance)).Count(ctx)
	require.NoError(t, err)
	if stored.Status == service.OrderStatusPartiallyRefunded {
		require.Equal(t, 16.0, stored.SettledRefundAmount)
		require.Equal(t, 2, count)
		assertCheckoutWallet(t, pay, order.UserID, 25, 15)
	} else {
		require.Equal(t, service.OrderStatusCompleted, stored.Status)
		require.Zero(t, stored.SettledRefundAmount)
		require.Equal(t, 1, count)
		assertCheckoutWallet(t, pay, order.UserID, 10, 0)
	}

	// Exercise successful reconciliation deterministically even if the
	// concurrent opposite-outcome test selected the failure transaction.
	base := fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund", wrongOrder.ID)
	unknown := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, base, body)
	require.Equal(t, http.StatusOK, unknown.Code, unknown.Body.String())
	pending, err := client.PaymentOrder.Get(ctx, wrongOrder.ID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusRefundPending, pending.Status)
	succeeded := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, base+"/reconciliation",
		resolve(pending.RefundAttemptID, "success", "merchant ledger 009 verified success"))
	require.Equal(t, http.StatusOK, succeeded.Code, succeeded.Body.String())
	final, err := client.PaymentOrder.Get(ctx, wrongOrder.ID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusPartiallyRefunded, final.Status)
	require.Equal(t, "REFUNDED", final.BalanceStatus)
	require.Equal(t, 16.0, final.SettledRefundAmount)
	assertCheckoutWallet(t, pay, wrongOrder.UserID, 25, 15)
	require.Equal(t, int32(3), calls.Load())
}

func TestSubscriptionWalletUnsentPreparationRecoversThroughNormalAdminRequest(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(fmt.Sprintf("mixed=%t", mixed), func(t *testing.T) {
			ctx := context.Background()
			client, recharge, _, users, plan := newWalletPaymentTest(t)
			pay, cfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
			provider, calls := walletRefundGateway(t, ctx, client, cfg, false)

			var order *dbent.PaymentOrder
			if mixed {
				order = createRefundSafetyMixed(t, ctx, client, pay, recharge, cfg, plan, users)
			} else {
				buyer := mustCreateUser(t, client, &service.User{Balance: 20})
				order = createWalletRechargeTestOrder(t, client, buyer, 50, 0, service.OrderStatusPaid)
				require.NoError(t, recharge.ExecuteBalanceFulfillment(ctx, order.ID))
				var err error
				order, err = client.PaymentOrder.UpdateOneID(order.ID).SetPaymentType("fixture_refund").
					SetProviderInstanceID(strconv.FormatInt(provider.ID, 10)).SetProviderKey(payment.TypeEasyPay).
					SetPaymentTradeNo("refund-safety-fixture").Save(ctx)
				require.NoError(t, err)
			}
			fail := true
			client.PaymentAuditLog.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(ctx context.Context, m dbent.Mutation) (dbent.Value, error) {
					if audit, ok := m.(*dbent.PaymentAuditLogMutation); ok && fail {
						if action, _ := audit.Action(); strings.HasPrefix(action, "REFUND_SENT:") {
							return nil, fmt.Errorf("interrupted before dispatch")
						}
					}
					return next.Mutate(ctx, m)
				})
			})
			basePath := fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund", order.ID)
			res := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, basePath, `{"deduct_balance":true,"reason":"resume test"}`)
			require.Equal(t, http.StatusInternalServerError, res.Code)
			require.Zero(t, calls.Load())
			prepared, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusRefunding, prepared.Status)
			require.NotEmpty(t, prepared.RefundAttemptID)
			if mixed {
				assertCheckoutWallet(t, pay, order.UserID, 10, 0)
			} else {
				assertCheckoutWallet(t, pay, order.UserID, 20, 0)
			}
			prep := paymentauditlog.ActionEQ("REFUND_PREP:" + prepared.RefundAttemptID)
			audit, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)), prep).Only(ctx)
			require.NoError(t, err)
			require.Contains(t, audit.Detail, `"priorOrder":{"status":"COMPLETED"`)
			require.Contains(t, audit.Detail, `"gatewayAmount":`)

			fail = false
			restarted, _ := walletTestCheckoutService(t, client, users, "1", "0", nil)
			start := make(chan struct{})
			result := make(chan *httptest.ResponseRecorder, 2)
			for range 2 {
				go func() {
					<-start
					result <- walletAdminRefundRequest(restarted, cfg, service.RoleAdmin, http.MethodPost, basePath+"/query", "")
				}()
			}
			close(start)
			numSuccess := 0
			for range 2 {
				reply := <-result
				if reply.Code == http.StatusOK && strings.Contains(reply.Body.String(), `"success":true`) {
					numSuccess++
				} else {
					assert.True(t, reply.Code == http.StatusOK || reply.Code == http.StatusBadRequest || reply.Code == http.StatusConflict, reply.Body.String())
				}
			}
			require.Equal(t, 1, numSuccess)
			require.Equal(t, int32(1), calls.Load())
			final, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusRefunded, final.Status)
			require.Equal(t, prepared.RefundAttemptID, final.RefundAttemptID)
			require.Equal(t, order.Amount, final.SettledRefundAmount)
			for _, prefix := range []string{"REFUND_PREP:", "REFUND_SENT:", "REFUND_SUCCESS:"} {
				count, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)),
					paymentauditlog.ActionEQ(prefix+final.RefundAttemptID)).Count(ctx)
				require.NoError(t, err)
				require.Equal(t, 1, count)
			}
			if mixed {
				assertCheckoutWallet(t, restarted, order.UserID, 25, 15)
			} else {
				assertCheckoutWallet(t, restarted, order.UserID, 20, 0)
			}
		})
	}
}

func TestSubscriptionWalletRechargeRequestRejectionRestoresOriginalPrincipal(t *testing.T) {
	ctx := context.Background()
	client, recharge, _, users, _ := newWalletPaymentTest(t)
	pay, cfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
	buyer := mustCreateUser(t, client, &service.User{Balance: 20})
	rechargeOrder := createWalletRechargeTestOrder(t, client, buyer, 50, 0, service.OrderStatusPaid)
	require.NoError(t, recharge.ExecuteBalanceFulfillment(ctx, rechargeOrder.ID))

	var gatewayCalls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "refund", r.URL.Query().Get("act"))
		assert.NoError(t, r.ParseForm())
		assert.Equal(t, "50.00", r.Form.Get("money"))
		funded, err := client.User.Get(ctx, buyer.ID)
		if assert.NoError(t, err) {
			assert.Equal(t, 20.0, funded.Balance)
			assert.Zero(t, funded.RechargedBalance)
		}
		gatewayCalls.Add(1)
		_, _ = fmt.Fprint(w, `{"code":0,"msg":"merchant definitely rejected the refund"}`)
	}))
	defer gateway.Close()
	inst, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
		ProviderKey: payment.TypeEasyPay, Name: "rejected refund", Enabled: true, RefundEnabled: true, SupportedTypes: []string{payment.TypeAlipay},
		Config: map[string]string{"pid": "recharge-rejection", "pkey": "local-fixture", "apiBase": gateway.URL, "returnUrl": gateway.URL, "notifyUrl": gateway.URL},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(inst.ID).Exec(ctx) })
	_, err = client.PaymentOrder.UpdateOneID(rechargeOrder.ID).
		SetProviderInstanceID(strconv.FormatInt(inst.ID, 10)).
		SetProviderKey(payment.TypeEasyPay).SetPaymentTradeNo("paid-recharge-001").Save(ctx)
	require.NoError(t, err)
	assertCheckoutWallet(t, pay, buyer.ID, 70, 50)

	path := fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund", rechargeOrder.ID)
	resp := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, path, `{"amount":50,"reason":"fixture","deduct_balance":true}`)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Contains(t, resp.Body.String(), "rolled back")
	require.Equal(t, int32(1), gatewayCalls.Load())
	assertCheckoutWallet(t, pay, buyer.ID, 70, 50)
	stored, err := client.PaymentOrder.Get(ctx, rechargeOrder.ID)
	require.NoError(t, err)
	require.Equal(t, service.OrderStatusCompleted, stored.Status)
	require.Zero(t, stored.RefundAmount)
	require.Zero(t, stored.SettledRefundAmount)
	require.Nil(t, stored.RefundAt)
	audit, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(stored.ID, 10)),
		paymentauditlog.ActionEQ("REFUND_REJECTED:"+stored.RefundAttemptID)).Only(ctx)
	require.NoError(t, err)
	require.Contains(t, audit.Detail, `"restoredPrincipal":50`)
	user, err := client.User.Get(ctx, buyer.ID)
	require.NoError(t, err)
	require.Equal(t, 50.0, user.TotalRecharged)
}
