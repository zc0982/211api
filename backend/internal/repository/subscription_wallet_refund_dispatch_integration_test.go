//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	stripe "github.com/stripe/stripe-go/v85"
)

func TestSubscriptionWalletRefundDispatchRecovery(t *testing.T) {
	for _, tc := range []struct {
		name         string
		provider     string
		lostACK      bool
		age          time.Duration
		manual       bool
		writeFailure string
	}{
		{"Airwallex stopped before HTTP", payment.TypeAirwallex, false, 3 * time.Minute, true, ""},
		{"Airwallex empty lookup completion write failed", payment.TypeAirwallex, false, 3 * time.Minute, true, "RFDON:"},
		{"Airwallex first SETTLED reply terminal audit failed", payment.TypeAirwallex, true, 3 * time.Minute, true, "initial-final"},
		{"Airwallex first SETTLED reply receipt failed", payment.TypeAirwallex, true, 3 * time.Minute, true, "initial-receipt"},
		{"Airwallex conflicting receipt blocks manual settlement", payment.TypeAirwallex, true, 0, true, "lookup-conflict"},
		{"Stripe conflicting receipt blocks manual settlement and replay", payment.TypeStripe, true, 0, true, "lookup-conflict"},
		{"Airwallex conflicting receipt write failed", payment.TypeAirwallex, true, 0, true, "conflict-receipt"},
		{"Stripe conflicting receipt write failed", payment.TypeStripe, true, 0, true, "conflict-receipt"},
		{"Airwallex accepted but hidden from its refund list", payment.TypeAirwallex, true, 0, true, ""},
		{"Airwallex confirmation followed by ledger rollback and concurrent manual decision", payment.TypeAirwallex, true, 0, true, "REFUND_SUCCESS:"},
		{"Airwallex query terminal receipt write failed", payment.TypeAirwallex, true, 0, true, "RFRES:"},
		{"Stripe stopped before HTTP", payment.TypeStripe, false, 3 * time.Minute, false, ""},
		{"Stripe accepted but hidden within replay window", payment.TypeStripe, true, 22 * time.Hour, false, ""},
		{"Stripe accepted after replay cutoff", payment.TypeStripe, true, 23*time.Hour + time.Second, true, ""},
		{"Stripe replay reply receipt write failed", payment.TypeStripe, true, 22 * time.Hour, false, "replay-receipt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client, recharge, _, users, plan := newWalletPaymentTest(t)
			pay, cfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
			buyer := creditCheckoutFixture(t, ctx, client, users, recharge, 15)

			var stopBeforeHTTP, loseACK, showAirwallexRefund, showStripeRefund, pauseLookup, lookupUnavailable, wrongLookupAmount atomic.Bool
			var showFailedLookup atomic.Bool
			var verifiedFailureRequest atomic.Pointer[string]
			var listReads atomic.Int32
			lookupStarted := make(chan struct{})
			releaseLookup := make(chan struct{})
			release := sync.OnceFunc(func() { close(releaseLookup) })
			defer release()
			var firstKey string
			var mu sync.Mutex
			var requests []string
			outboundPayouts := map[string]string{}
			// Every lookup is temporarily empty even if the POST completed on the merchant side.
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v1/authentication/login":
					_, _ = fmt.Fprintf(w, `{"token":"isolated","expires_at":%q}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
				case r.URL.Path == "/api/v1/pa/payment_intents/create":
					_, _ = fmt.Fprint(w, `{"id":"pi_refund_fixture","client_secret":"isolated"}`)
				case r.URL.Path == "/v1/payment_intents":
					_, _ = fmt.Fprint(w, `{"id":"pi_refund_fixture","client_secret":"isolated","currency":"usd"}`)
				case isFixtureRefundPOST(r):
					mu.Lock()
					defer mu.Unlock()
					if tc.provider == payment.TypeStripe {
						if !assert.NoError(t, r.ParseForm()) {
							w.WriteHeader(400)
							return
						}
						attempt := r.Form.Get("metadata[211api_refund_attempt]")
						key := r.Header.Get("Idempotency-Key")
						assert.Equal(t, "re-"+attempt, key)
						assert.Equal(t, "pi_refund_fixture", r.Form.Get("payment_intent"))
						assert.Equal(t, "100", r.Form.Get("amount"))
						requests = append(requests, key)
						if outboundPayouts[key] == "" {
							outboundPayouts[key] = fmt.Sprintf(`{"id":"re_fixture","amount":100,"currency":"usd","payment_intent":"pi_refund_fixture","status":"succeeded","metadata":{"211api_refund_attempt":%q}}`, attempt)
						}
						_, _ = fmt.Fprint(w, outboundPayouts[key])
						return
					}
					var body struct {
						RequestID string      `json:"request_id"`
						Amount    json.Number `json:"amount"`
					}
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					assert.NotEmpty(t, body.RequestID)
					assert.Equal(t, 1.0, requireFixtureAmount(t, body.Amount))
					requests = append(requests, body.RequestID)
					outboundPayouts[body.RequestID] = "accepted"
					_, _ = fmt.Fprintf(w, `{"id":"rfd_fixture","status":"SETTLED","request_id":%q,"payment_intent_id":"pi_refund_fixture","amount":%s,"currency":"USD"}`, body.RequestID, body.Amount)
				case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/pa/refunds" || r.URL.Path == "/api/v1/pa/refunds/rfd_fixture"):
					directLookup := r.URL.Path != "/api/v1/pa/refunds"
					if lookupUnavailable.Load() {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					listReads.Add(1)
					if pauseLookup.CompareAndSwap(true, false) {
						close(lookupStarted)
						<-releaseLookup
					}
					if failedRequestID := verifiedFailureRequest.Load(); directLookup && failedRequestID != nil {
						_, _ = fmt.Fprintf(w, `{"id":"rfd_fixture","request_id":%q,"amount":1,"currency":"USD","payment_intent_id":"pi_refund_fixture","status":"FAILED"}`, *failedRequestID)
						return
					}
					if showAirwallexRefund.Load() || directLookup {
						mu.Lock()
						if len(requests) == 0 {
							mu.Unlock()
							w.WriteHeader(http.StatusNotFound)
							return
						}
						key := requests[0]
						mu.Unlock()
						amount := "1.00"
						if wrongLookupAmount.Load() {
							amount = "0.50"
						}
						status := "SETTLED"
						if showFailedLookup.Load() {
							status = "FAILED"
						}
						receipt := fmt.Sprintf(`{"id":"rfd_fixture","request_id":%q,"amount":%s,"currency":"USD","payment_intent_id":"pi_refund_fixture","status":%q}`, key, amount, status)
						if directLookup {
							_, _ = fmt.Fprint(w, receipt)
						} else {
							_, _ = fmt.Fprintf(w, `{"items":[%s],"has_more":false}`, receipt)
						}
					} else {
						_, _ = fmt.Fprint(w, `{"items":[],"has_more":false}`)
					}
				case r.Method == http.MethodGet && (r.URL.Path == "/v1/refunds" || r.URL.Path == "/v1/refunds/re_fixture"):
					if lookupUnavailable.Load() {
						w.WriteHeader(http.StatusServiceUnavailable)
						_, _ = fmt.Fprint(w, `{"error":{"type":"api_error","message":"isolated Stripe outage"}}`)
						return
					}
					directLookup := r.URL.Path != "/v1/refunds"
					if showStripeRefund.Load() || directLookup {
						mu.Lock()
						receipt := outboundPayouts[requests[0]]
						mu.Unlock()
						if wrongLookupAmount.Load() {
							receipt = strings.Replace(receipt, `"amount":100`, `"amount":50`, 1)
						}
						if showFailedLookup.Load() {
							receipt = strings.Replace(receipt, `"status":"succeeded"`, `"status":"failed"`, 1)
						}
						if directLookup {
							_, _ = fmt.Fprint(w, receipt)
						} else {
							_, _ = fmt.Fprintf(w, `{"object":"list","data":[%s],"has_more":false,"url":"/v1/refunds"}`, receipt)
						}
					} else {
						_, _ = fmt.Fprint(w, `{"object":"list","data":[],"has_more":false,"url":"/v1/refunds"}`)
					}
				case r.Method == http.MethodGet && (strings.HasPrefix(r.URL.Path, "/api/v1/pa/refunds/") || strings.HasPrefix(r.URL.Path, "/v1/refunds/")):
					w.WriteHeader(http.StatusNotFound)
					_, _ = fmt.Fprint(w, `{"error":{"type":"invalid_request_error","message":"missing refund"}}`)
				default:
					t.Errorf("unexpected path %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
				}
			}))
			t.Cleanup(gateway.Close)
			local, err := url.Parse(gateway.URL)
			require.NoError(t, err)
			original := http.DefaultTransport
			transport := walletRefundHTTPTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api-demo.airwallex.com" && r.URL.Host != local.Host {
					return nil, fmt.Errorf("refusing non-fixture destination %s", r.URL.Host)
				}
				if isFixtureRefundPOST(r) && stopBeforeHTTP.CompareAndSwap(true, false) {
					firstKey = r.Header.Get("Idempotency-Key")
					runtime.Goexit() // The durable send audit committed, but the POST never left the process.
				}
				copy := r.Clone(r.Context())
				copy.URL.Scheme, copy.URL.Host, copy.Host = local.Scheme, local.Host, local.Host
				resp, err := original.RoundTrip(copy)
				if isFixtureRefundPOST(r) && loseACK.CompareAndSwap(true, false) && err == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
					return nil, io.ErrUnexpectedEOF
				}
				return resp, err
			})
			oldStripeBackend := stripe.GetBackend(stripe.APIBackend)
			stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
				HTTPClient: &http.Client{Transport: transport},
				URL:        stripe.String(gateway.URL), MaxNetworkRetries: stripe.Int64(0),
			}))
			http.DefaultTransport = transport
			t.Cleanup(func() {
				stripe.SetBackend(stripe.APIBackend, oldStripeBackend)
				http.DefaultTransport = original
			})

			instance, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
				ProviderKey: tc.provider, Name: "isolated refund recovery",
				Enabled: true, RefundEnabled: true, SupportedTypes: []string{tc.provider},
				Config: map[string]string{
					"clientId": uuid.NewString(), "apiKey": "isolated", "webhookSecret": "isolated",
					"apiBase": "https://api-demo.airwallex.com/api/v1", "currency": "USD",
					"secretKey": "sk_test_isolated_recovery", "publishableKey": "pk_test_isolated_recovery",
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(instance.ID).Exec(ctx) })
			res, created := submitWalletCheckout(t, pay, cfg, buyer.ID, plan.ID, tc.provider, true, nil)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			require.Equal(t, 15.0, created.BalanceAmount)
			require.NoError(t, pay.HandlePaymentNotification(ctx, &payment.PaymentNotification{
				OrderID: created.OutTradeNo, TradeNo: "pi_refund_fixture", Amount: created.PayAmount,
				Status: payment.ProviderStatusSuccess, Metadata: map[string]string{"currency": "USD"},
			}, tc.provider))

			base := fmt.Sprintf("/api/v1/admin/payment/orders/%d/refund", created.OrderID)
			body := `{"amount":16,"reason":"original merchant verification","deduct_balance":false}`
			var failAudit atomic.Bool
			initialFailure := strings.HasPrefix(tc.writeFailure, "initial-")
			client.PaymentAuditLog.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(ctx context.Context, mutation dbent.Mutation) (dbent.Value, error) {
					if log, ok := mutation.(*dbent.PaymentAuditLogMutation); ok && failAudit.Load() {
						action, _ := log.Action()
						detail, _ := log.Detail()
						var fail bool
						switch tc.writeFailure {
						case "initial-final":
							fail = strings.HasPrefix(action, "REFUND_FINAL:")
						case "initial-receipt", "replay-receipt":
							fail = strings.HasPrefix(action, "RFRES:") && strings.Contains(detail, `"status":"success"`)
						case "conflict-receipt":
							fail = strings.HasPrefix(action, "RFRES:") && strings.Contains(detail, `"status":"conflict"`)
						default:
							fail = strings.HasPrefix(action, tc.writeFailure)
						}
						if fail {
							return nil, fmt.Errorf("isolated write failure for %s", tc.writeFailure)
						}
					}
					return next.Mutate(ctx, mutation)
				})
			})
			if initialFailure {
				failAudit.Store(true)
				result := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, base, body)
				require.Equal(t, http.StatusInternalServerError, result.Code, result.Body.String())
				failAudit.Store(false)
			} else if tc.lostACK {
				loseACK.Store(true)
				result := walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, base, body)
				require.Equal(t, 200, result.Code, result.Body.String())
				require.Contains(t, result.Body.String(), "outcome is unknown")
			} else {
				stopBeforeHTTP.Store(true)
				done := make(chan struct{})
				go func() {
					defer close(done)
					walletAdminRefundRequest(pay, cfg, service.RoleAdmin, http.MethodPost, base, body)
				}()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("first refund never reached the dispatch boundary")
				}
				require.False(t, stopBeforeHTTP.Load(), "request did not reach the dispatch boundary")
			}
			originalAttempt, err := client.PaymentOrder.Get(ctx, created.OrderID)
			require.NoError(t, err)
			require.NotEmpty(t, originalAttempt.RefundAttemptID)
			wantState, initialPosts := service.OrderStatusRefunding, 0
			if tc.lostACK {
				wantState, initialPosts = service.OrderStatusRefundPending, 1
			}
			if initialFailure {
				wantState = service.OrderStatusRefunding
			}
			require.Equal(t, wantState, originalAttempt.Status)
			require.Zero(t, originalAttempt.SettledRefundAmount)
			assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
			mu.Lock()
			require.Len(t, requests, initialPosts)
			mu.Unlock()
			age := tc.age
			if age > 0 {
				count, err := integrationDB.ExecContext(ctx,
					"UPDATE payment_audit_logs SET created_at = $1 WHERE order_id = $2 AND action IN ($3, $4)",
					time.Now().Add(-age), strconv.FormatInt(created.OrderID, 10), "REFUND_SENT:"+originalAttempt.RefundAttemptID, "RFCHK:"+originalAttempt.RefundAttemptID+":send")
				require.NoError(t, err)
				rows, err := count.RowsAffected()
				require.NoError(t, err)
				require.EqualValues(t, 2, rows)
			}

			// Keep the database and build a fresh service after the interrupted request.
			restarted, restartCfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
			query := func() *httptest.ResponseRecorder {
				return walletAdminRefundRequest(restarted, restartCfg, service.RoleAdmin, http.MethodPost, base+"/query", "")
			}
			switch tc.writeFailure {
			case "conflict-receipt":
				engine, adminToken, _, _ := walletRealRefundAdminRoutes(t, client, users, restarted, restartCfg)
				showAirwallexRefund.Store(true)
				showStripeRefund.Store(true)
				wrongLookupAmount.Store(true)
				failAudit.Store(true)
				failed := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusInternalServerError, failed.Code, failed.Body.String())
				failAudit.Store(false)
				auditCount, err := client.PaymentAuditLog.Query().Where(
					paymentauditlog.OrderIDEQ(strconv.FormatInt(created.OrderID, 10)), paymentauditlog.ActionHasPrefix("RFRES:"+originalAttempt.RefundAttemptID),
					paymentauditlog.DetailContains(`"status":"conflict"`),
				).Count(ctx)
				require.NoError(t, err)
				require.Zero(t, auditCount)
				age, err := integrationDB.ExecContext(ctx,
					"UPDATE payment_audit_logs SET created_at = $1 WHERE order_id = $2 AND (action = $3 OR action LIKE $4)",
					time.Now().Add(-24*time.Hour), strconv.FormatInt(created.OrderID, 10), "REFUND_SENT:"+originalAttempt.RefundAttemptID, "RFCHK:"+originalAttempt.RefundAttemptID+":%")
				require.NoError(t, err)
				rows, err := age.RowsAffected()
				require.NoError(t, err)
				require.EqualValues(t, 3, rows)

				restartedAgain, cfgAgain := walletTestCheckoutService(t, client, users, "1", "0", nil)
				engine, adminToken, _, _ = walletRealRefundAdminRoutes(t, client, users, restartedAgain, cfgAgain)
				showAirwallexRefund.Store(false)
				showStripeRefund.Store(false)
				plainEvidence := fmt.Sprintf(`{"attempt_id":%q,"outcome":"failed","evidence":"gateway has no statement","merchant_verification_record":"MERCHANT-CASE-491"}`, originalAttempt.RefundAttemptID)
				wrongID := fmt.Sprintf(`{"attempt_id":%q,"outcome":"failed","evidence":"unverified identifier","gateway_refund_id":"rf_not_found"}`, originalAttempt.RefundAttemptID)
				for _, outage := range []bool{false, true} {
					lookupUnavailable.Store(outage)
					lookup := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
					if outage {
						require.Equal(t, http.StatusInternalServerError, lookup.Code, lookup.Body.String())
					} else {
						require.Equal(t, http.StatusOK, lookup.Code, lookup.Body.String())
						require.Contains(t, lookup.Body.String(), "pending confirmation")
					}
					rejected := runRefundAdminRoute(engine, http.MethodPost, base+"/reconciliation", plainEvidence, adminToken, "")
					require.Equal(t, http.StatusConflict, rejected.Code, rejected.Body.String())
					require.Contains(t, rejected.Body.String(), "REFUND_GATEWAY_PROOF_REQUIRED")
					if !outage {
						fake := runRefundAdminRoute(engine, http.MethodPost, base+"/reconciliation", wrongID, adminToken, "")
						require.GreaterOrEqual(t, fake.Code, 400, fake.Body.String())
					}
					duplicate := runRefundAdminRoute(engine, http.MethodPost, base, body, adminToken, "")
					require.Equal(t, http.StatusBadRequest, duplicate.Code, duplicate.Body.String())
					require.Contains(t, duplicate.Body.String(), "INVALID_STATUS")
					stored, err := client.PaymentOrder.Get(ctx, created.OrderID)
					require.NoError(t, err)
					require.Equal(t, service.OrderStatusRefundPending, stored.Status)
					require.Equal(t, originalAttempt.RefundAttemptID, stored.RefundAttemptID)
					require.Zero(t, stored.SettledRefundAmount)
					assertCheckoutWallet(t, restartedAgain, buyer.ID, 10, 0)
				}
				lookupUnavailable.Store(false)
				wrongLookupAmount.Store(false)
				showAirwallexRefund.Store(true)
				showStripeRefund.Store(true)
				gatewayID := "rfd_fixture"
				if tc.provider == payment.TypeStripe {
					gatewayID = "re_fixture"
				}
				opposite := fmt.Sprintf(`{"attempt_id":%q,"outcome":"failed","evidence":"operator believes it failed","gateway_refund_id":%q}`, originalAttempt.RefundAttemptID, gatewayID)
				verified := runRefundAdminRoute(engine, http.MethodPost, base+"/reconciliation", opposite, adminToken, "")
				require.Equal(t, http.StatusConflict, verified.Code, verified.Body.String())
				require.Contains(t, verified.Body.String(), "REFUND_OUTCOME_MISMATCH")
				assertCheckoutWallet(t, restartedAgain, buyer.ID, 10, 0)
				responses := make(chan *httptest.ResponseRecorder, 2)
				for range 2 {
					go func() {
						responses <- runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
					}()
				}
				successes := 0
				for range 2 {
					res := <-responses
					if res.Code == http.StatusOK && strings.Contains(res.Body.String(), `"success":true`) {
						successes++
					}
				}
				require.Equal(t, 1, successes)
			case "lookup-conflict":
				engine, adminToken, _, _ := walletRealRefundAdminRoutes(t, client, users, restarted, restartCfg)
				showRecord := func(show bool) {
					showAirwallexRefund.Store(show)
					showStripeRefund.Store(show)
				}
				showRecord(true)
				wrongLookupAmount.Store(true)
				manualBody := fmt.Sprintf(`{"attempt_id":%q,"outcome":"failed","evidence":"merchant support reported a differing amount","merchant_verification_record":"MERCHANT-CASE-491"}`, originalAttempt.RefundAttemptID)
				lookupPath, manualPath := base+"/query", base+"/reconciliation"
				discover := lookupPath
				discoverBody := ""
				if tc.provider == payment.TypeAirwallex {
					discover, discoverBody = manualPath, strings.TrimSuffix(manualBody, "}")+`,"gateway_refund_id":"rfd_fixture"}`
				}
				conflict := runRefundAdminRoute(engine, http.MethodPost, discover, discoverBody, adminToken, "")
				require.Equal(t, http.StatusConflict, conflict.Code, conflict.Body.String())
				require.Contains(t, conflict.Body.String(), "REFUND_EVIDENCE_CONFLICT")
				audit, err := client.PaymentAuditLog.Query().Where(
					paymentauditlog.OrderIDEQ(strconv.FormatInt(created.OrderID, 10)),
					paymentauditlog.ActionHasPrefix("RFRES:"+originalAttempt.RefundAttemptID+":"),
					paymentauditlog.DetailContains(`"status":"conflict"`),
				).Only(ctx)
				require.NoError(t, err)
				require.Contains(t, audit.Detail, `"gatewayAmount":"1.00"`)
				require.Contains(t, audit.Detail, `"amount":"0.5"`)
				require.Contains(t, audit.Detail, `"tradeNo":"pi_refund_fixture"`)

				restartedAgain, cfgAgain := walletTestCheckoutService(t, client, users, "1", "0", nil)
				engine, adminToken, _, _ = walletRealRefundAdminRoutes(t, client, users, restartedAgain, cfgAgain)
				for _, outage := range []bool{false, true} {
					showRecord(false)
					lookupUnavailable.Store(outage)
					check := runRefundAdminRoute(engine, http.MethodPost, lookupPath, "", adminToken, "")
					if outage {
						require.Equal(t, http.StatusInternalServerError, check.Code, check.Body.String())
					} else {
						require.Equal(t, http.StatusConflict, check.Code, check.Body.String())
						require.Contains(t, check.Body.String(), "REFUND_EVIDENCE_CONFLICT")
					}
					manual := runRefundAdminRoute(engine, http.MethodPost, manualPath, manualBody, adminToken, "")
					require.Equal(t, http.StatusConflict, manual.Code, manual.Body.String())
					require.Contains(t, manual.Body.String(), "REFUND_EVIDENCE_CONFLICT")
					duplicate := runRefundAdminRoute(engine, http.MethodPost, base, body, adminToken, "")
					require.Equal(t, http.StatusBadRequest, duplicate.Code, duplicate.Body.String())
					require.Contains(t, duplicate.Body.String(), "INVALID_STATUS")
					stored, err := client.PaymentOrder.Get(ctx, created.OrderID)
					require.NoError(t, err)
					require.Equal(t, originalAttempt.RefundAttemptID, stored.RefundAttemptID)
					require.Equal(t, service.OrderStatusRefundPending, stored.Status)
					require.Zero(t, stored.SettledRefundAmount)
					assertCheckoutWallet(t, restartedAgain, buyer.ID, 10, 0)
				}
				lookupUnavailable.Store(false)
				wrongLookupAmount.Store(false)
				showRecord(true)
				showFailedLookup.Store(true)
				contradiction := runRefundAdminRoute(engine, http.MethodPost, lookupPath, "", adminToken, "")
				require.Equal(t, http.StatusConflict, contradiction.Code, contradiction.Body.String())
				require.Contains(t, contradiction.Body.String(), "REFUND_EVIDENCE_CONFLICT")
				showFailedLookup.Store(false)
				done := runRefundAdminRoute(engine, http.MethodPost, lookupPath, "", adminToken, "")
				require.Equal(t, http.StatusOK, done.Code, done.Body.String())
				require.Contains(t, done.Body.String(), `"success":true`)
			case "initial-final", "initial-receipt":
				engine, adminToken, _, _ := walletRealRefundAdminRoutes(t, client, users, restarted, restartCfg)
				opposite := fmt.Sprintf(`{"attempt_id":%q,"outcome":"failed","evidence":"the list was empty"}`, originalAttempt.RefundAttemptID)
				for range 2 {
					rejected := runRefundAdminRoute(engine, http.MethodPost, base+"/reconciliation", opposite, adminToken, "")
					require.Equal(t, http.StatusConflict, rejected.Code, rejected.Body.String())
					if tc.writeFailure == "initial-final" {
						require.Contains(t, rejected.Body.String(), "REFUND_OUTCOME_NOT_UNKNOWN")
					} else {
						require.Contains(t, rejected.Body.String(), "REFUND_GATEWAY_PROOF_REQUIRED")
						empty := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
						require.Equal(t, http.StatusOK, empty.Code, empty.Body.String())
						require.Contains(t, empty.Body.String(), "still pending confirmation")
					}
				}
				same := runRefundAdminRoute(engine, http.MethodPost, base, body, adminToken, "")
				require.Equal(t, http.StatusBadRequest, same.Code, same.Body.String())
				require.Contains(t, same.Body.String(), "INVALID_STATUS")
				assertCheckoutWallet(t, restarted, buyer.ID, 10, 0)
				showAirwallexRefund.Store(tc.writeFailure == "initial-receipt")
				done := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusOK, done.Code, done.Body.String())
				require.Contains(t, done.Body.String(), `"success":true`)
				repeat := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusBadRequest, repeat.Code, repeat.Body.String())
			case "replay-receipt":
				engine, adminToken, _, _ := walletRealRefundAdminRoutes(t, client, users, restarted, restartCfg)
				failAudit.Store(true)
				failed := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusInternalServerError, failed.Code, failed.Body.String())
				failAudit.Store(false)
				restartedAgain, cfgAgain := walletTestCheckoutService(t, client, users, "1", "0", nil)
				engine, adminToken, _, _ = walletRealRefundAdminRoutes(t, client, users, restartedAgain, cfgAgain)
				empty := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusOK, empty.Code, empty.Body.String())
				require.Contains(t, empty.Body.String(), "still pending confirmation")
				opposite := fmt.Sprintf(`{"attempt_id":%q,"outcome":"failed","evidence":"the list was empty"}`, originalAttempt.RefundAttemptID)
				rejected := runRefundAdminRoute(engine, http.MethodPost, base+"/reconciliation", opposite, adminToken, "")
				require.Equal(t, http.StatusConflict, rejected.Code, rejected.Body.String())
				showStripeRefund.Store(true)
				done := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusOK, done.Code, done.Body.String())
				require.Contains(t, done.Body.String(), `"success":true`)
			case "REFUND_SUCCESS:", "RFRES:":
				engine, adminToken, _, _ := walletRealRefundAdminRoutes(t, client, users, restarted, restartCfg)
				decision := fmt.Sprintf(`{"attempt_id":%q,"outcome":"failed","evidence":"checked merchant statement fixture"}`, originalAttempt.RefundAttemptID)
				manual := func(router *gin.Engine, token string) *httptest.ResponseRecorder {
					return runRefundAdminRoute(router, http.MethodPost, base+"/reconciliation", decision, token, "")
				}
				showAirwallexRefund.Store(true)
				failAudit.Store(true)
				var failed *httptest.ResponseRecorder
				if tc.writeFailure == "REFUND_SUCCESS:" {
					pauseLookup.Store(true)
					blocked := make(chan *httptest.ResponseRecorder, 1)
					go func() {
						blocked <- runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
					}()
					select {
					case <-lookupStarted:
					case <-time.After(10 * time.Second):
						t.Fatal("gateway lookup did not reach its observation boundary")
					}
					opposite := manual(engine, adminToken)
					require.Equal(t, http.StatusConflict, opposite.Code, opposite.Body.String())
					require.Contains(t, opposite.Body.String(), "REFUND_LOOKUP_UNRESOLVED")
					release()
					failed = <-blocked
				} else {
					failed = runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				}
				require.Equal(t, http.StatusInternalServerError, failed.Code, failed.Body.String())
				stored, err := client.PaymentOrder.Get(ctx, created.OrderID)
				require.NoError(t, err)
				require.Equal(t, service.OrderStatusRefundPending, stored.Status)
				require.Equal(t, originalAttempt.RefundAttemptID, stored.RefundAttemptID)
				require.Zero(t, stored.SettledRefundAmount)
				assertCheckoutWallet(t, restarted, buyer.ID, 10, 0)
				terminalRecords, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(stored.ID, 10)),
					paymentauditlog.ActionEQ("REFUND_FINAL:"+stored.RefundAttemptID)).Count(ctx)
				require.NoError(t, err)
				failAudit.Store(false)
				showAirwallexRefund.Store(false)
				restartedAgain, cfgAgain := walletTestCheckoutService(t, client, users, "1", "0", nil)
				engine, adminToken, _, _ = walletRealRefundAdminRoutes(t, client, users, restartedAgain, cfgAgain)
				readBefore := listReads.Load()
				if tc.writeFailure == "RFRES:" {
					require.Zero(t, terminalRecords)
					empty := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
					require.Equal(t, http.StatusOK, empty.Code, empty.Body.String())
					require.Contains(t, empty.Body.String(), "still pending confirmation")
					opposite := manual(engine, adminToken)
					require.Equal(t, http.StatusConflict, opposite.Code, opposite.Body.String())
					require.Contains(t, opposite.Body.String(), "REFUND_LOOKUP_UNRESOLVED")
					showAirwallexRefund.Store(true)
				} else {
					require.Equal(t, 1, terminalRecords)
					opposite := manual(engine, adminToken)
					require.Equal(t, http.StatusConflict, opposite.Code, opposite.Body.String())
					require.Contains(t, opposite.Body.String(), "REFUND_OUTCOME_NOT_UNKNOWN")
				}
				retry := runRefundAdminRoute(engine, http.MethodPost, base, body, adminToken, "")
				require.Equal(t, http.StatusBadRequest, retry.Code, retry.Body.String())
				require.Contains(t, retry.Body.String(), "INVALID_STATUS")
				done := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusOK, done.Code, done.Body.String())
				require.Contains(t, done.Body.String(), `"success":true`)
				if terminalRecords == 1 {
					require.Equal(t, readBefore, listReads.Load(), "restart should settle the persisted confirmation without a gateway read")
				}
				repeat := runRefundAdminRoute(engine, http.MethodPost, base+"/query", "", adminToken, "")
				require.Equal(t, http.StatusBadRequest, repeat.Code, repeat.Body.String())
			default:
				if !tc.manual {
					if tc.lostACK {
						early := walletAdminRefundRequest(restarted, restartCfg, service.RoleAdmin, http.MethodGet, base+"/reconciliation", "")
						require.Equal(t, 409, early.Code, early.Body.String())
						require.Contains(t, early.Body.String(), "REFUND_REPLAY_AVAILABLE")
					}
					start := make(chan struct{})
					results := make(chan *httptest.ResponseRecorder, 2)
					for range 2 {
						go func() { <-start; results <- query() }()
					}
					close(start)
					var successes int
					for range 2 {
						r := <-results
						if strings.Contains(r.Body.String(), `"success":true`) {
							successes++
						}
					}
					require.Equal(t, 1, successes)
				} else {
					if tc.writeFailure == "RFDON:" {
						failAudit.Store(true)
						failed := query()
						require.Equal(t, http.StatusInternalServerError, failed.Code, failed.Body.String())
						failAudit.Store(false)
						restarted, restartCfg = walletTestCheckoutService(t, client, users, "1", "0", nil)
					}
					for range 2 {
						r := query()
						require.Equal(t, 200, r.Code, r.Body.String())
						require.Contains(t, r.Body.String(), "pending confirmation")
					}
					for _, requested := range []string{body, `{"amount":17,"deduct_balance":false}`} {
						r := walletAdminRefundRequest(restarted, restartCfg, service.RoleAdmin, http.MethodPost, base, requested)
						require.Equal(t, 400, r.Code, r.Body.String())
						require.Contains(t, r.Body.String(), "INVALID_STATUS")
					}
					assertCheckoutWallet(t, restarted, buyer.ID, 10, 0)

					outcome := "failed"
					if tc.lostACK {
						outcome = "success"
					}
					resolve := fmt.Sprintf(`{"attempt_id":%q,"outcome":%q,"evidence":"merchant statement fixture 491"}`, originalAttempt.RefundAttemptID, outcome)
					engine, adminToken, sharedKey, actorID := walletRealRefundAdminRoutes(t, client, users, restarted, restartCfg)
					reconcile := func(method, token, key string) *httptest.ResponseRecorder {
						return runRefundAdminRoute(engine, method, base+"/reconciliation", resolve, token, key)
					}
					shared := reconcile(http.MethodPost, "", sharedKey)
					require.Equal(t, 403, shared.Code, shared.Body.String())
					require.Contains(t, shared.Body.String(), "REFUND_RECONCILIATION_LOGIN_REQUIRED")

					details := reconcile(http.MethodGet, adminToken, "")
					require.Equal(t, 200, details.Code, details.Body.String())
					require.Contains(t, details.Body.String(), originalAttempt.RefundAttemptID)
					require.Contains(t, details.Body.String(), `"gateway_amount":"1.00"`)
					var receipt struct{ Data service.ManualRefundDetails }
					require.NoError(t, json.Unmarshal(details.Body.Bytes(), &receipt))
					require.Equal(t, tc.provider, receipt.Data.Provider)
					require.NotEmpty(t, receipt.Data.MerchantReference)
					require.False(t, receipt.Data.SubmittedAt.IsZero())
					if tc.lostACK {
						mu.Lock()
						assert.Equal(t, requests[0], receipt.Data.MerchantReference)
						mu.Unlock()
					}
					require.True(t, receipt.Data.RequiresGatewayRefundID)
					insufficient := reconcile(http.MethodPost, adminToken, "")
					require.Equal(t, http.StatusConflict, insufficient.Code, insufficient.Body.String())
					require.Contains(t, insufficient.Body.String(), "REFUND_GATEWAY_PROOF_REQUIRED")
					gatewayID := "rfd_fixture"
					if tc.provider == payment.TypeStripe {
						gatewayID = "re_fixture"
					}
					resolve = fmt.Sprintf(`{"attempt_id":%q,"outcome":%q,"evidence":"merchant statement fixture 491","merchant_verification_record":"MERCHANT-CASE-491","gateway_refund_id":%q}`,
						originalAttempt.RefundAttemptID, outcome, gatewayID)
					if !tc.lostACK {
						if tc.writeFailure == "RFDON:" {
							lookupUnavailable.Store(true)
							unavailable := reconcile(http.MethodPost, adminToken, "")
							require.Equal(t, http.StatusInternalServerError, unavailable.Code, unavailable.Body.String())
							lookupUnavailable.Store(false)
						}
						// This authenticated fixture returns a definitive rejection for the exact request.
						// Empty lists and the merchant support reference were insufficient to close it.
						verifiedFailureRequest.Store(&receipt.Data.MerchantReference)
					}
					verified := reconcile(http.MethodPost, adminToken, "")
					require.Equal(t, 200, verified.Code, verified.Body.String())
					duplicate := reconcile(http.MethodPost, adminToken, "")
					require.Equal(t, 409, duplicate.Code, duplicate.Body.String())
					manual, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(created.OrderID, 10)),
						paymentauditlog.ActionEQ("REFUND_MANUAL:"+originalAttempt.RefundAttemptID)).Only(ctx)
					require.NoError(t, err)
					require.Equal(t, fmt.Sprintf("admin:%d", actorID), manual.Operator)
					if tc.lostACK {
						require.Contains(t, manual.Detail, "merchant statement fixture 491")
					} else {
						require.Contains(t, manual.Detail, `"merchantVerificationRecord":"MERCHANT-CASE-491"`)
					}
					require.Contains(t, manual.Detail, `"authMethod":"jwt"`)
				}
			}

			final, err := client.PaymentOrder.Get(ctx, created.OrderID)
			require.NoError(t, err)
			require.Equal(t, originalAttempt.RefundAttemptID, final.RefundAttemptID)
			audits := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(created.OrderID, 10)))
			okAudits, err := audits.Clone().Where(paymentauditlog.ActionHasPrefix("REFUND_SUCCESS:")).Count(ctx)
			require.NoError(t, err)
			replayAudits, err := audits.Clone().Where(paymentauditlog.ActionHasPrefix("REFUND_REPLAY:")).Count(ctx)
			require.NoError(t, err)
			walletCredits, err := client.RedeemCode.Query().Where(redeemcode.UsedByEQ(buyer.ID),
				redeemcode.TypeEQ(service.RedeemTypeSubscriptionBalance), redeemcode.ValueGT(0)).Count(ctx)
			require.NoError(t, err)
			require.Equal(t, okAudits, walletCredits)
			mu.Lock()
			defer mu.Unlock()
			if !tc.manual {
				require.Equal(t, 1, replayAudits)
				require.Len(t, requests, initialPosts+1)
				require.Len(t, outboundPayouts, 1)
				for _, key := range requests {
					require.Equal(t, "re-"+originalAttempt.RefundAttemptID, key)
				}
				if !tc.lostACK {
					require.Equal(t, requests[0], firstKey)
				}
			} else {
				require.Zero(t, replayAudits)
				require.Len(t, requests, initialPosts)
				require.Len(t, outboundPayouts, initialPosts)
			}
			if tc.manual && !tc.lostACK {
				require.Equal(t, service.OrderStatusCompleted, final.Status)
				require.Zero(t, final.SettledRefundAmount)
				require.Zero(t, final.RefundAmount)
				require.Zero(t, okAudits)
				assertCheckoutWallet(t, restarted, buyer.ID, 10, 0)
			} else {
				require.Equal(t, service.OrderStatusPartiallyRefunded, final.Status)
				require.Equal(t, 16.0, final.SettledRefundAmount)
				require.Equal(t, 1, okAudits)
				assertCheckoutWallet(t, restarted, buyer.ID, 25, 15)
			}
		})
	}
}

func requireFixtureAmount(t *testing.T, number json.Number) float64 {
	amount, err := number.Float64()
	assert.NoError(t, err)
	return amount
}

func isFixtureRefundPOST(r *http.Request) bool {
	return r.Method == http.MethodPost && (r.URL.Path == "/api/v1/pa/refunds/create" || r.URL.Path == "/v1/refunds")
}

func walletRealRefundAdminRoutes(t *testing.T, client *dbent.Client, users service.UserRepository, pay *service.PaymentService, payConfig *service.PaymentConfigService) (*gin.Engine, string, string, int64) {
	t.Helper()
	ctx := context.Background()
	settings := NewSettingRepository(client)
	sharedKey := "fixture-" + uuid.NewString()
	oldKey, err := settings.GetValue(ctx, service.SettingKeyAdminAPIKey)
	if err != nil {
		require.ErrorIs(t, err, service.ErrSettingNotFound)
		t.Cleanup(func() { _ = settings.Delete(ctx, service.SettingKeyAdminAPIKey) })
	} else {
		t.Cleanup(func() { _ = settings.Set(ctx, service.SettingKeyAdminAPIKey, oldKey) })
	}
	require.NoError(t, settings.Set(ctx, service.SettingKeyAdminAPIKey, sharedKey))
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "local-fixture-signing-secret", ExpireHour: 1}}
	settingSvc := service.NewSettingService(settings, cfg)
	actor := mustCreateUser(t, client, &service.User{Role: service.RoleAdmin, Status: service.StatusActive})
	first, err := users.GetFirstAdmin(ctx)
	require.NoError(t, err)
	for _, id := range []int64{actor.ID, first.ID} {
		_, err := settingSvc.AcceptAdminCompliance(ctx, service.AdminComplianceAcceptInput{
			AdminUserID: id, Language: "en", Phrase: service.AdminComplianceAckPhraseEN,
		})
		require.NoError(t, err)
	}
	auth := service.NewAuthService(client, users, nil, nil, cfg, settingSvc, nil, nil, nil, nil, nil, nil, nil)
	userSvc := service.NewUserService(users, nil, nil, nil)
	token, err := auth.GenerateToken(ctx, actor)
	require.NoError(t, err)
	engine := gin.New()
	routes.RegisterPaymentRoutes(engine.Group("/api/v1"), handler.NewPaymentHandler(pay, payConfig), nil, adminhandler.NewPaymentHandler(pay, payConfig),
		middleware.NewJWTAuthMiddleware(auth, userSvc, settingSvc, nil),
		middleware.NewAdminAuthMiddleware(auth, userSvc, settingSvc, nil),
		middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), settingSvc,
		middleware.NewPanelRateLimiter(integrationRedis, settingSvc), integrationRedis)
	return engine, token, sharedKey, actor.ID
}

func runRefundAdminRoute(engine *gin.Engine, method, path, body, bearer, apiKey string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if apiKey != "" {
		req.Header.Set("x-api-key", apiKey)
	}
	engine.ServeHTTP(recorder, req)
	return recorder
}
