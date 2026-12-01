package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	stripe "github.com/stripe/stripe-go/v85"
	"github.com/wechatpay-apiv3/wechatpay-go/core"
)

func TestProviderOrderNotFoundMatchersAreStrict(t *testing.T) {
	t.Parallel()

	// Wxpay
	if !isWxpayOrderNotFound(&core.APIError{StatusCode: http.StatusNotFound, Code: "ORDER_NOT_EXIST"}) {
		t.Fatal("expected ORDER_NOT_EXIST to match wxpay order not found")
	}
	if isWxpayOrderNotFound(&core.APIError{StatusCode: http.StatusNotFound, Code: "MCH_NOT_EXIST"}) {
		t.Fatal("MCH_NOT_EXIST must not match wxpay order not found")
	}
	if isWxpayOrderNotFound(errors.New("ORDER_NOT_EXIST")) {
		t.Fatal("plain string error must not match wxpay order not found")
	}

	// Stripe
	if !isStripePaymentIntentNotFound(&stripe.Error{
		HTTPStatusCode: http.StatusNotFound,
		Code:           stripe.ErrorCodeResourceMissing,
		Msg:            "No such payment_intent: 'pi_123'",
	}) {
		t.Fatal("expected 404 resource_missing payment_intent to match stripe order not found")
	}
	if isStripePaymentIntentNotFound(&stripe.Error{
		HTTPStatusCode: http.StatusNotFound,
		Code:           stripe.ErrorCodeResourceMissing,
		Msg:            "No such customer: 'cus_123'",
	}) {
		t.Fatal("missing customer must not match stripe payment intent not found")
	}
	if isStripePaymentIntentNotFound(&stripe.Error{
		HTTPStatusCode: http.StatusUnauthorized,
		Code:           stripe.ErrorCodeResourceMissing,
		Msg:            "No such payment_intent: 'pi_123'",
	}) {
		t.Fatal("401 auth error must not match stripe payment intent not found")
	}

	// Airwallex
	if !isAirwallexPaymentIntentNotFound(&airwallexHTTPError{status: http.StatusNotFound, code: "resource_not_found"}) {
		t.Fatal("expected 404 resource_not_found to match airwallex order not found")
	}
	if isAirwallexPaymentIntentNotFound(&airwallexHTTPError{status: http.StatusNotFound, code: "account_not_found"}) {
		t.Fatal("account_not_found must not match airwallex order not found")
	}
	if isAirwallexPaymentIntentNotFound(&airwallexHTTPError{status: http.StatusInternalServerError, code: "resource_not_found"}) {
		t.Fatal("500 must not match airwallex order not found")
	}
}

func TestAirwallexQueryOrderAndCancelTolerateOrderNotFound(t *testing.T) {
	t.Parallel()

	var cancelCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/authentication/login":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"token":"tok-1","expires_at":"2099-01-01T00:00:00Z"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/pa/payment_intents/int_missing":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"code":"resource_not_found","message":"Payment intent not found"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/pa/payment_intents/int_bad_merchant":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"code":"merchant_not_found","message":"Merchant does not exist"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/pa/payment_intents/int_missing/cancel":
			cancelCalls++
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"code":"resource_not_found","message":"Payment intent not found"}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	prov := &Airwallex{
		instanceID: "inst-1",
		config: map[string]string{
			"clientId": "cid-notfound-test",
			"apiKey":   "key-notfound-test",
			"apiBase":  server.URL + "/api/v1",
			"currency": "USD",
		},
		httpClient: server.Client(),
	}

	_, err := prov.QueryOrder(context.Background(), "int_missing")
	if !errors.Is(err, payment.ErrOrderNotFound) {
		t.Fatalf("QueryOrder(int_missing) err = %v, want payment.ErrOrderNotFound", err)
	}
	_, err = prov.QueryOrder(context.Background(), "int_bad_merchant")
	if err == nil || errors.Is(err, payment.ErrOrderNotFound) {
		t.Fatalf("QueryOrder(int_bad_merchant) err = %v, want non-ErrOrderNotFound error", err)
	}
	if err := prov.CancelPayment(context.Background(), "int_missing"); err != nil {
		t.Fatalf("CancelPayment(int_missing) err = %v, want nil", err)
	}
	if cancelCalls != 1 {
		t.Fatalf("cancelCalls = %d, want 1", cancelCalls)
	}
}
