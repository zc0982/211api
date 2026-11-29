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
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/ent/usersubscription"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionWalletRefundGatewayRoundingRequests(t *testing.T) {
	for _, tc := range []struct {
		name      string
		currency  string
		price     float64
		principal float64
		invalid   float64
		partial   []float64
		payouts   []json.Number
	}{
		{"JPY online only", "JPY", 20, 0, 0.01, []float64{2.49, 2.49}, []json.Number{"2", "3", "15"}},
		{"JPY mixed wallet and gateway", "JPY", 20, 15, 15.01, []float64{8, 9.49}, []json.Number{"2", "3"}},
		{"wallet only", "JPY", 20, 20, 0, []float64{8}, nil},
		{"USD payable cent tail", "USD", 10, 0, 0, []float64{9.99}, []json.Number{"9.99", "0.01"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client, recharge, _, users, plan := newWalletPaymentTest(t)
			plan, err := client.SubscriptionPlan.UpdateOneID(plan.ID).SetPrice(tc.price).Save(ctx)
			require.NoError(t, err)
			pay, cfg := walletTestCheckoutService(t, client, users, "0", "0", nil)
			buyer := mustCreateUser(t, client, &service.User{Balance: 10})
			if tc.principal > 0 {
				paid := createWalletRechargeTestOrder(t, client, buyer, tc.principal, 0, service.OrderStatusPaid)
				require.NoError(t, recharge.ExecuteBalanceFulfillment(ctx, paid.ID))
			}

			var gatewayPayouts []json.Number
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/authentication/login":
					_, _ = fmt.Fprintf(w, `{"token":"offline-fixture","expires_at":%q}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
				case "/api/v1/pa/payment_intents/create":
					_, _ = fmt.Fprint(w, `{"id":"int_rounding_fixture","client_secret":"offline-fixture"}`)
				case "/api/v1/pa/refunds/create":
					var body struct {
						Amount    json.Number `json:"amount"`
						RequestID string      `json:"request_id"`
					}
					if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
						http.Error(w, "invalid payload", http.StatusBadRequest)
						return
					}
					gatewayPayouts = append(gatewayPayouts, body.Amount)
					_, _ = fmt.Fprintf(w, `{"id":"rfd_rounding_%d","status":"SETTLED","request_id":%q,"payment_intent_id":"int_rounding_fixture","amount":%s,"currency":%q}`, len(gatewayPayouts), body.RequestID, body.Amount, tc.currency)
				default:
					t.Errorf("unexpected request to isolated gateway: %s", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer gateway.Close()
			local, err := url.Parse(gateway.URL)
			require.NoError(t, err)
			original := http.DefaultTransport
			defer func() { http.DefaultTransport = original }()
			http.DefaultTransport = walletRefundHTTPTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api-demo.airwallex.com" {
					return nil, fmt.Errorf("refusing non-fixture destination %s", r.URL.Host)
				}
				copy := r.Clone(r.Context())
				copy.URL.Scheme, copy.URL.Host, copy.Host = local.Scheme, local.Host, local.Host
				return original.RoundTrip(copy)
			})
			inst, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
				ProviderKey: payment.TypeAirwallex, Name: "Refund rounding fixture",
				Enabled: true, RefundEnabled: true, SupportedTypes: []string{payment.TypeAirwallex},
				Config: map[string]string{
					"clientId": uuid.NewString(), "apiKey": "local-fixture", "webhookSecret": "local-fixture",
					"apiBase": "https://api-demo.airwallex.com/api/v1", "currency": tc.currency,
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(inst.ID).Exec(ctx) })
			recorder, created := submitWalletCheckout(t, pay, cfg, buyer.ID, plan.ID, payment.TypeAirwallex, tc.principal > 0, nil)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			if tc.principal < tc.price {
				require.NoError(t, pay.HandlePaymentNotification(ctx, &payment.PaymentNotification{
					OrderID: created.OutTradeNo, TradeNo: "int_rounding_fixture", Amount: created.PayAmount,
					Status: payment.ProviderStatusSuccess, Metadata: map[string]string{"currency": tc.currency},
				}, payment.TypeAirwallex))
			}
			before, err := client.PaymentOrder.Get(ctx, created.OrderID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusCompleted, before.Status)
			sub, err := client.UserSubscription.Query().Where(usersubscription.UserIDEQ(buyer.ID), usersubscription.GroupIDEQ(plan.GroupID)).Only(ctx)
			require.NoError(t, err)
			adminPath := fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund", created.OrderID)
			checkRejected := func(amount float64, reason string, status string, cumulative, walletTotal, walletPrincipal float64, calls int) {
				t.Helper()
				res := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, adminPath,
					fmt.Sprintf(`{"amount":%.2f,"deduct_balance":true,"reason":"fixture"}`, amount))
				require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
				require.Contains(t, res.Body.String(), reason)
				current, err := client.PaymentOrder.Get(ctx, created.OrderID)
				require.NoError(t, err)
				require.Equal(t, status, current.Status)
				require.Equal(t, cumulative, current.SettledRefundAmount)
				assertCheckoutWallet(t, pay, buyer.ID, walletTotal, walletPrincipal)
				storedSub, err := client.UserSubscription.Get(ctx, sub.ID)
				require.NoError(t, err)
				require.True(t, sub.ExpiresAt.Equal(storedSub.ExpiresAt))
				require.Len(t, gatewayPayouts, calls)
			}
			if tc.invalid > 0 {
				checkRejected(tc.invalid, "REFUND_BELOW_GATEWAY_UNIT", service.OrderStatusCompleted, 0, 10, 0, 0)
				checkRejected(19.99, "REFUND_REQUIRES_FULL_AMOUNT", service.OrderStatusCompleted, 0, 10, 0, 0)
				current, err := client.PaymentOrder.Get(ctx, created.OrderID)
				require.NoError(t, err)
				require.Equal(t, before.RefundAttemptID, current.RefundAttemptID)
				require.Equal(t, before.RefundAmount, current.RefundAmount)
				require.Nil(t, current.RefundAt)
				require.Equal(t, before.BalanceStatus, current.BalanceStatus)
			}

			var settled float64
			for i, part := range tc.partial {
				res := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, adminPath,
					fmt.Sprintf(`{"amount":%.2f,"deduct_balance":false,"reason":"partial"}`, part))
				require.Equal(t, http.StatusOK, res.Code, res.Body.String())
				require.Contains(t, res.Body.String(), `"success":true`)
				current, err := client.PaymentOrder.Get(ctx, created.OrderID)
				require.NoError(t, err)
				settled += part
				require.InDelta(t, settled, current.SettledRefundAmount, 1e-10)
				require.Equal(t, service.OrderStatusPartiallyRefunded, current.Status)
				if tc.principal == 15 && i == 0 {
					checkRejected(7.01, "REFUND_BELOW_GATEWAY_UNIT", service.OrderStatusPartiallyRefunded, 8, 18, 8, 0)
				}
			}

			final := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, adminPath, `{"deduct_balance":false,"reason":"final remainder"}`)
			require.Equal(t, http.StatusOK, final.Code, final.Body.String())
			require.Contains(t, final.Body.String(), `"success":true`)
			after, err := client.PaymentOrder.Get(ctx, created.OrderID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusRefunded, after.Status)
			require.Equal(t, tc.price, after.SettledRefundAmount)
			require.Equal(t, tc.payouts, gatewayPayouts)
			var emitted float64
			for _, amount := range gatewayPayouts {
				value, err := strconv.ParseFloat(amount.String(), 64)
				require.NoError(t, err)
				emitted += value
			}
			require.Equal(t, created.PayAmount, emitted)
			assertCheckoutWallet(t, pay, buyer.ID, 10+tc.principal, tc.principal)
			if tc.principal > 0 {
				require.Equal(t, "REFUNDED", after.BalanceStatus)
			}
			remaining, err := client.UserSubscription.Get(ctx, sub.ID)
			require.NoError(t, err)
			require.True(t, sub.ExpiresAt.Equal(remaining.ExpiresAt))
		})
	}
}
