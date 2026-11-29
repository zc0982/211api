//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type refundAttemptGateway struct {
	refundProviderTestDouble
	submissions []payment.RefundRequest
	submit      func() (string, error)
	query       func(context.Context, payment.RefundQueryRequest) (string, error)
}

func (g *refundAttemptGateway) Refund(_ context.Context, req payment.RefundRequest) (*payment.RefundResponse, error) {
	g.submissions = append(g.submissions, req)
	status, err := payment.ProviderStatusPending, error(nil)
	if g.submit != nil {
		status, err = g.submit()
	}
	if err != nil {
		return nil, err
	}
	return &payment.RefundResponse{RefundID: "rf_" + req.AttemptID, Status: status}, nil
}

func (g *refundAttemptGateway) QueryRefund(ctx context.Context, req payment.RefundQueryRequest) (*payment.RefundResponse, error) {
	status, err := g.query(ctx, req)
	if err != nil {
		return nil, err
	}
	return &payment.RefundResponse{RefundID: "rf_" + req.AttemptID, Status: status}, nil
}

func createCompletedWalletRefundFixture(t *testing.T, ctx context.Context, client *dbent.Client) *dbent.PaymentOrder {
	t.Helper()
	order := createPendingRefundOrderWithDetailForTest(t, ctx, client, "refund-attempt", "{}")
	order, err := client.PaymentOrder.UpdateOneID(order.ID).
		SetOrderType(payment.OrderTypeSubscription).SetAmount(20).SetBalanceAmount(15).
		SetBalanceStatus(walletStatusCaptured).SetPayAmount(5).SetRefundAmount(0).
		SetStatus(OrderStatusCompleted).SetCompletedAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	_, err = client.User.UpdateOneID(order.UserID).SetBalance(8).SetRechargedBalance(10).Save(ctx)
	require.NoError(t, err)
	return order
}

func assertRefundAttemptAccounting(t *testing.T, ctx context.Context, client *dbent.Client, orderID int64, status string, settled, balance, storedPrincipal float64, movements int) *dbent.PaymentOrder {
	t.Helper()
	order, err := client.PaymentOrder.Get(ctx, orderID)
	require.NoError(t, err)
	require.Equal(t, status, order.Status)
	require.Equal(t, settled, order.SettledRefundAmount)
	user, err := client.User.Get(ctx, order.UserID)
	require.NoError(t, err)
	require.Equal(t, balance, user.Balance)
	require.Equal(t, storedPrincipal, user.RechargedBalance)
	count, err := client.RedeemCode.Query().Where(redeemcode.UsedByEQ(order.UserID), redeemcode.TypeEQ(RedeemTypeSubscriptionBalance)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, movements, count)
	return order
}

func submitRefundAttempt(t *testing.T, ctx context.Context, svc *PaymentService, orderID int64, amount float64) (*RefundResult, error) {
	t.Helper()
	plan, early, err := svc.PrepareRefund(ctx, orderID, amount, "fixture", false, false)
	require.NoError(t, err)
	require.Nil(t, early)
	return svc.ExecuteRefund(ctx, plan)
}

func TestSubscriptionWalletRefundLookupAndFinalizationStayOnOriginalAttempt(t *testing.T) {
	for _, tc := range []struct {
		name       string
		lateStatus string
		nextAmount float64
	}{
		{"late success after different amount", payment.ProviderStatusSuccess, 16},
		{"late failure after different amount", payment.ProviderStatusFailed, 16},
		{"late success after identical amount", payment.ProviderStatusSuccess, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			client := newPaymentConfigServiceTestClient(t)
			order := createCompletedWalletRefundFixture(t, ctx, client)
			svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}}
			type staleQueryKey struct{}
			pause := make(chan struct{})
			resume := make(chan struct{})
			client.PaymentAuditLog.Intercept(dbent.InterceptFunc(func(next dbent.Querier) dbent.Querier {
				return dbent.QuerierFunc(func(ctx context.Context, query dbent.Query) (dbent.Value, error) {
					if ctx.Value(staleQueryKey{}) != nil {
						close(pause)
						select {
						case <-resume:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
					return next.Query(ctx, query)
				})
			}))

			var firstID, secondID string
			staleRequest := make(chan payment.RefundQueryRequest, 1)
			gw := &refundAttemptGateway{query: func(ctx context.Context, req payment.RefundQueryRequest) (string, error) {
				if ctx.Value(staleQueryKey{}) != nil {
					staleRequest <- req
					return tc.lateStatus, nil
				}
				if req.AttemptID == firstID {
					return payment.ProviderStatusFailed, nil
				}
				if req.AttemptID == secondID {
					require.Equal(t, fmt.Sprintf("%.2f", tc.nextAmount-15), req.Amount)
					require.Equal(t, "rf_"+secondID, req.RefundID)
					return payment.ProviderStatusSuccess, nil
				}
				return "", fmt.Errorf("unknown attempted refund %s", req.AttemptID)
			}}
			defer replacePaymentProviderFactoryForTest(t, gw)()

			result, err := submitRefundAttempt(t, ctx, svc, order.ID, 17)
			require.NoError(t, err)
			require.False(t, result.Success)
			first := assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusRefundPending, 0, 8, 10, 0)
			firstID = first.RefundAttemptID
			require.NotEmpty(t, firstID)
			require.Equal(t, "2.00", gw.submissions[0].Amount)
			done := make(chan error, 1)
			go func() {
				_, err := svc.QueryAndFinalizeRefund(context.WithValue(ctx, staleQueryKey{}, true), order.ID)
				done <- err
			}()
			select {
			case <-pause:
			case <-ctx.Done():
				t.Fatal("lookup did not reach the refund audit")
			}

			result, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
			require.NoError(t, err)
			require.False(t, result.Success)
			assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusRefundFailed, 0, 8, 10, 0)
			result, err = submitRefundAttempt(t, ctx, svc, order.ID, tc.nextAmount)
			require.NoError(t, err)
			require.False(t, result.Success)
			second := assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusRefundPending, 0, 8, 10, 0)
			secondID = second.RefundAttemptID
			require.NotEqual(t, firstID, secondID)
			require.Equal(t, tc.nextAmount, second.RefundAmount)
			require.Equal(t, fmt.Sprintf("%.2f", tc.nextAmount-15), gw.submissions[1].Amount)

			close(resume)
			select {
			case err := <-done:
				require.Equal(t, "CONFLICT", infraerrors.Reason(err))
			case <-ctx.Done():
				t.Fatal("stale lookup did not finish")
			}
			recorded := <-staleRequest
			require.Equal(t, firstID, recorded.AttemptID)
			require.Equal(t, "rf_"+firstID, recorded.RefundID)
			require.Equal(t, "2.00", recorded.Amount)
			current := assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusRefundPending, 0, 8, 10, 0)
			require.Equal(t, secondID, current.RefundAttemptID)
			require.Equal(t, tc.nextAmount, current.RefundAmount)

			result, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
			require.NoError(t, err)
			require.True(t, result.Success)
			finished := assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusPartiallyRefunded, tc.nextAmount, 23, 23, 1)
			require.Equal(t, tc.nextAmount, finished.RefundAmount)
			require.Len(t, gw.submissions, 2)
			audit, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)), paymentauditlog.ActionHasPrefix("REFUND_SUCCESS")).Only(ctx)
			require.NoError(t, err)
			var detail map[string]any
			require.NoError(t, json.Unmarshal([]byte(audit.Detail), &detail))
			require.Equal(t, secondID, detail["attemptID"])
			require.Equal(t, tc.nextAmount, detail["refundAmount"])
			require.Equal(t, tc.nextAmount-15, detail["gatewayRefund"])
			require.Equal(t, 15.0, detail["walletRefund"])
		})
	}
}

func TestSubscriptionWalletRefundLostAcknowledgementAndRestart(t *testing.T) {
	for _, lostResponse := range []bool{true, false} {
		t.Run(fmt.Sprintf("lost gateway response=%t", lostResponse), func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			order := createCompletedWalletRefundFixture(t, ctx, client)
			var failLocalWrite bool
			client.PaymentOrder.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(ctx context.Context, mutation dbent.Mutation) (dbent.Value, error) {
					if update, ok := mutation.(*dbent.PaymentOrderMutation); ok && failLocalWrite {
						status, _ := update.Status()
						if status == OrderStatusPartiallyRefunded {
							return nil, fmt.Errorf("local commit path unavailable after gateway accepted")
						}
					}
					return next.Mutate(ctx, mutation)
				})
			})
			gw := &refundAttemptGateway{
				submit: func() (string, error) {
					if lostResponse {
						return "", context.DeadlineExceeded
					}
					failLocalWrite = true
					return payment.ProviderStatusSuccess, nil
				},
			}
			gw.query = func(_ context.Context, req payment.RefundQueryRequest) (string, error) {
				require.Equal(t, gw.submissions[0].AttemptID, req.AttemptID)
				require.Equal(t, "1.00", req.Amount)
				return payment.ProviderStatusSuccess, nil
			}
			defer replacePaymentProviderFactoryForTest(t, gw)()

			svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}}
			result, err := submitRefundAttempt(t, ctx, svc, order.ID, 16)
			state := OrderStatusRefundPending
			if lostResponse {
				require.NoError(t, err)
				require.Contains(t, result.Warning, "outcome is unknown")
			} else {
				require.ErrorContains(t, err, "local commit path unavailable")
				failLocalWrite = false
				state = OrderStatusRefunding
				sent, err := client.PaymentAuditLog.Query().Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(order.ID, 10)),
					paymentauditlog.ActionHasPrefix(refundSubmissionAudit)).Only(ctx)
				require.NoError(t, err)
				require.NoError(t, client.PaymentAuditLog.DeleteOne(sent).Exec(ctx))
				require.NoError(t, client.PaymentAuditLog.Create().SetOrderID(sent.OrderID).SetAction(sent.Action).
					SetDetail(sent.Detail).SetOperator(sent.Operator).SetCreatedAt(time.Now().Add(-3*time.Minute)).Exec(ctx))
			}
			current := assertRefundAttemptAccounting(t, ctx, client, order.ID, state, 0, 8, 10, 0)
			require.Equal(t, 16.0, current.RefundAmount)
			require.Equal(t, gw.submissions[0].AttemptID, current.RefundAttemptID)

			restarted := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}}
			for _, amount := range []float64{16, 17} {
				_, _, err := restarted.PrepareRefund(ctx, order.ID, amount, "resubmit", true, false)
				require.Equal(t, "INVALID_STATUS", infraerrors.Reason(err))
			}
			require.Len(t, gw.submissions, 1)
			result, err = restarted.QueryAndFinalizeRefund(ctx, order.ID)
			require.NoError(t, err)
			require.True(t, result.Success)
			assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusPartiallyRefunded, 16, 23, 23, 1)
			_, err = restarted.QueryAndFinalizeRefund(ctx, order.ID)
			require.Equal(t, "INVALID_STATUS", infraerrors.Reason(err))
			require.Len(t, gw.submissions, 1)
		})
	}
}

func TestSubscriptionWalletEasyPayAcceptedWithoutAcknowledgementRemainsPending(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedWalletRefundFixture(t, ctx, client)
	instanceID, err := strconv.ParseInt(*order.ProviderInstanceID, 10, 64)
	require.NoError(t, err)
	_, err = client.PaymentProviderInstance.UpdateOneID(instanceID).
		SetProviderKey(payment.TypeEasyPay).SetSupportedTypes(payment.TypeEasyPay).Save(ctx)
	require.NoError(t, err)
	_, err = client.PaymentOrder.UpdateOneID(order.ID).SetPaymentType(payment.TypeEasyPay).Save(ctx)
	require.NoError(t, err)
	var accepted atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "refund", r.URL.Query().Get("act"))
		if !assert.NoError(t, r.ParseForm()) {
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		assert.Equal(t, "1.00", r.Form.Get("money"))
		accepted.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if assert.NoError(t, err) {
			_ = conn.Close()
		}
	}))
	defer gateway.Close()
	config := map[string]string{
		"pid": "local-fixture", "pkey": "local-key", "apiBase": gateway.URL,
		"notifyUrl": gateway.URL, "returnUrl": gateway.URL,
	}
	svc := &PaymentService{entClient: client, loadBalancer: &easyPayRefundLoadBalancer{config: config}}
	result, err := submitRefundAttempt(t, ctx, svc, order.ID, 16)
	require.NoError(t, err)
	require.Contains(t, result.Warning, "outcome is unknown")
	require.Equal(t, int32(1), accepted.Load())
	stored := assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusRefundPending, 0, 8, 10, 0)
	require.NotEmpty(t, stored.RefundAttemptID)
	detail, err := svc.latestRefundPendingDetail(ctx, stored)
	require.NoError(t, err)
	require.True(t, detail.OutcomeUnknown)
	require.Equal(t, "1.00", detail.GatewayAmount)
	for _, amount := range []float64{16, 17} {
		_, _, err = svc.PrepareRefund(ctx, order.ID, amount, "do not send again", true, false)
		require.Equal(t, "INVALID_STATUS", infraerrors.Reason(err))
	}
	_, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
	require.Equal(t, "REFUND_QUERY_UNSUPPORTED", infraerrors.Reason(err))
	assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusRefundPending, 0, 8, 10, 0)
	require.Equal(t, int32(1), accepted.Load())
}

func TestSubscriptionWalletRefundSeparatesTwoSuccessfulAttemptsForTheSameGatewayAmount(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedWalletRefundFixture(t, ctx, client)
	gw := &refundAttemptGateway{query: func(context.Context, payment.RefundQueryRequest) (string, error) {
		return payment.ProviderStatusSuccess, nil
	}}
	defer replacePaymentProviderFactoryForTest(t, gw)()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}}
	for _, amount := range []float64{16, 1} {
		result, err := submitRefundAttempt(t, ctx, svc, order.ID, amount)
		require.NoError(t, err)
		require.False(t, result.Success)
		result, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
		require.NoError(t, err)
		require.True(t, result.Success)
	}
	require.Len(t, gw.submissions, 2)
	require.Equal(t, "1.00", gw.submissions[0].Amount)
	require.Equal(t, "1.00", gw.submissions[1].Amount)
	require.NotEqual(t, gw.submissions[0].AttemptID, gw.submissions[1].AttemptID)
	assertRefundAttemptAccounting(t, ctx, client, order.ID, OrderStatusPartiallyRefunded, 17, 23, 23, 1)
}
