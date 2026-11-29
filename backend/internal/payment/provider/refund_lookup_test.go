//go:build unit

package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/smartwalle/alipay/v3"
	"github.com/stretchr/testify/require"
	"github.com/wechatpay-apiv3/wechatpay-go/core"
	"github.com/wechatpay-apiv3/wechatpay-go/services/refunddomestic"
)

func TestAirwallexRefundLookupClassifiesObservedEvidence(t *testing.T) {
	type fixtureReply struct {
		status  int
		payload string
	}
	var reply atomic.Pointer[fixtureReply]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/authentication/login" {
			_, _ = fmt.Fprint(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z"}`)
			return
		}
		response := reply.Load()
		w.WriteHeader(response.status)
		_, _ = fmt.Fprint(w, response.payload)
	}))
	defer server.Close()
	prov, err := NewAirwallex("fixture", map[string]string{
		"clientId": "fixture", "apiKey": "fixture", "webhookSecret": "fixture", "currency": "USD", "apiBase": airwallexDemoAPIBase,
	})
	require.NoError(t, err)
	prov.config["apiBase"] = server.URL + "/api/v1"
	req := payment.RefundQueryRequest{TradeNo: "pi_fixture", AttemptID: "attempt-fixture", Amount: "1.00"}
	requestID := prov.MerchantRefundReference(payment.RefundRequest{TradeNo: req.TradeNo, AttemptID: req.AttemptID})
	reply.Store(&fixtureReply{http.StatusOK, `{"items":[],"has_more":false}`})
	resp, err := prov.QueryRefund(context.Background(), req)
	require.NoError(t, err)
	require.True(t, resp.AttemptNotFound)

	reply.Store(&fixtureReply{http.StatusOK, `{}`})
	_, err = prov.QueryRefund(context.Background(), req)
	require.ErrorContains(t, err, "refund list is missing")
	require.NotErrorIs(t, err, payment.ErrRefundLookupUnavailable)

	for _, record := range []struct{ name, id, trade, amount, currency string }{
		{"wrong trade", "rf_fixture", "different_trade", "1.00", "USD"},
		{"wrong currency", "rf_fixture", req.TradeNo, "1.00", "KWD"},
		{"wrong amount", "rf_fixture", req.TradeNo, "0.50", "USD"},
		{"missing refund id", "", req.TradeNo, "1.00", "USD"},
	} {
		t.Run(record.name, func(t *testing.T) {
			payload := fmt.Sprintf(`{"items":[{"id":%q,"request_id":%q,"payment_intent_id":%q,"amount":%s,"currency":%q,"status":"SETTLED"}]}`,
				record.id, requestID, record.trade, record.amount, record.currency)
			reply.Store(&fixtureReply{http.StatusOK, payload})
			_, err := prov.QueryRefund(context.Background(), req)
			var conflict *payment.RefundEvidenceConflict
			require.ErrorAs(t, err, &conflict)
			require.Equal(t, requestID, conflict.RequestID)
			require.Equal(t, record.currency, conflict.Currency)
			require.NotErrorIs(t, err, payment.ErrRefundLookupUnavailable)
		})
	}
	reply.Store(&fixtureReply{status: http.StatusServiceUnavailable})
	_, err = prov.QueryRefund(context.Background(), req)
	require.ErrorIs(t, err, payment.ErrRefundLookupUnavailable)
}

func TestWxpayAndAlipayValidateObservedRefundEvidence(t *testing.T) {
	success := refunddomestic.STATUS_SUCCESS
	res := &refunddomestic.Refund{
		RefundId: core.String("fixture"), OutRefundNo: core.String("r-attempt"), OutTradeNo: core.String("ord"),
		TransactionId: core.String("txn"), Status: &success,
		Amount: &refunddomestic.Amount{Refund: core.Int64(100), Currency: core.String("CNY")},
	}
	require.NoError(t, validateWxpayRefundEvidence(res, "ord", "txn", "r-attempt", "1.00"))
	res.Amount.Currency = core.String("USD")
	var conflict *payment.RefundEvidenceConflict
	require.ErrorAs(t, validateWxpayRefundEvidence(res, "ord", "txn", "r-attempt", "1.00"), &conflict)
	require.Equal(t, "USD", conflict.Currency)

	previous := alipayTradeFastPayRefundQuery
	t.Cleanup(func() { alipayTradeFastPayRefundQuery = previous })
	alipayTradeFastPayRefundQuery = func(context.Context, *alipay.Client, alipay.TradeFastPayRefundQuery) (*alipay.TradeFastPayRefundQueryRsp, error) {
		return &alipay.TradeFastPayRefundQueryRsp{
			Error: alipay.Error{Code: "10000"}, TradeNo: "txn", OutTradeNo: "ord",
			OutRequestNo: "r-attempt", RefundAmount: "0.50", RefundStatus: alipayRefundStatusSucc,
		}, nil
	}
	prov := &Alipay{client: &alipay.Client{}}
	_, err := prov.QueryRefund(context.Background(), payment.RefundQueryRequest{
		OrderID: "ord", TradeNo: "txn", RefundID: "r-attempt", AttemptID: "attempt", Amount: "1.00",
	})
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, "0.50", conflict.Amount)
	require.NotErrorIs(t, err, payment.ErrRefundLookupUnavailable)
}
