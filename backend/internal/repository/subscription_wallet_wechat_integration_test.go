//go:build integration

package repository

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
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
	"github.com/Wei-Shaw/sub2api/ent/usersubscription"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionWalletWechatCheckoutLimitsAndOAuthRoundTrip(t *testing.T) {
	ctx := context.Background()
	t.Setenv("PAYMENT_RESUME_SIGNING_KEY", "local-isolated-signing-test-key")
	client, recharge, _, users, plan := newWalletPaymentTest(t)
	pay, cfg := walletTestCheckoutService(t, client, users, "1", "0", nil)
	buyer := creditCheckoutFixture(t, ctx, client, users, recharge, 19)
	settings := NewSettingRepository(client)
	values := map[string]string{
		service.SettingKeyWeChatConnectEnabled:          "true",
		service.SettingKeyWeChatConnectAppID:            "compatible-app",
		service.SettingKeyWeChatConnectAppSecret:        "fixture-secret",
		service.SettingKeyWeChatConnectMode:             "mp",
		service.SettingKeyWeChatConnectScopes:           "snsapi_base",
		service.SettingKeyWeChatConnectRedirectURL:      "https://local.example.test/api/v1/auth/oauth/wechat/callback",
		service.SettingPaymentVisibleMethodWxpaySource:  service.VisibleMethodSourceOfficialWechat,
		service.SettingPaymentVisibleMethodWxpayEnabled: "true",
	}
	prior := make(map[string]string, len(values))
	for key := range values {
		value, err := settings.GetValue(ctx, key)
		if err != nil {
			require.ErrorIs(t, err, service.ErrSettingNotFound)
		}
		prior[key] = value
	}
	require.NoError(t, settings.SetMultiple(ctx, values))
	t.Cleanup(func() { _ = settings.SetMultiple(ctx, prior) })

	signingKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privDER, err := x509.MarshalPKCS8PrivateKey(signingKey)
	require.NoError(t, err)
	pubDER, err := x509.MarshalPKIXPublicKey(&signingKey.PublicKey)
	require.NoError(t, err)
	const serial = "PUB_KEY_ID_OAUTH_FIXTURE"
	addInstance := func(app string, min int) *dbent.PaymentProviderInstance {
		instance, err := cfg.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
			ProviderKey: payment.TypeWxpay, Name: app, Enabled: true, SupportedTypes: []string{payment.TypeWxpay},
			Limits: fmt.Sprintf(`{"wxpay":{"singleMin":%d}}`, min),
			Config: map[string]string{
				"appId":       app,
				"mchId":       "1234567890",
				"privateKey":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})),
				"apiV3Key":    "00000000000000000000000000000000",
				"certSerial":  "LOCALMERCHANT",
				"publicKey":   string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})),
				"publicKeyId": serial,
				"notifyUrl":   "https://local.example.test/api/v1/payment/webhook/wxpay",
			},
		})
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.PaymentProviderInstance.DeleteOneID(instance.ID).Exec(ctx) })
		return instance
	}
	addInstance("incompatible-app", 1)
	compatible := addInstance("compatible-app", 3)

	var oauthCalls, paymentCalls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/sns/oauth2/access_token":
			oauthCalls.Add(1)
			assert.Equal(t, "compatible-app", r.URL.Query().Get("appid"))
			_, _ = fmt.Fprint(w, `{"access_token":"offline-fixture","openid":"fixture-openid","scope":"snsapi_base"}`)
		case "/v3/pay/transactions/jsapi":
			paymentCalls.Add(1)
			var incoming struct {
				AppID  string `json:"appid"`
				Amount struct {
					Total int `json:"total"`
				} `json:"amount"`
				Payer struct {
					OpenID string `json:"openid"`
				} `json:"payer"`
			}
			if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&incoming)) {
				http.Error(w, "invalid payload", http.StatusBadRequest)
				return
			}
			assert.Equal(t, "compatible-app", incoming.AppID)
			assert.Equal(t, "fixture-openid", incoming.Payer.OpenID)
			assert.Equal(t, 350, incoming.Amount.Total)
			payload := `{"prepay_id":"local-prepay-id"}`
			timestamp := strconv.FormatInt(time.Now().Unix(), 10)
			nonce := "offline-nonce"
			digest := sha256.Sum256([]byte(timestamp + "\n" + nonce + "\n" + payload + "\n"))
			signature, err := rsa.SignPKCS1v15(rand.Reader, signingKey, crypto.SHA256, digest[:])
			if !assert.NoError(t, err) {
				return
			}
			w.Header().Set("Wechatpay-Timestamp", timestamp)
			w.Header().Set("Wechatpay-Nonce", nonce)
			w.Header().Set("Wechatpay-Serial", serial)
			w.Header().Set("Wechatpay-Signature", base64.StdEncoding.EncodeToString(signature))
			_, _ = fmt.Fprint(w, payload)
		default:
			t.Errorf("unexpected local WeChat fixture request %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer gateway.Close()
	local, err := url.Parse(gateway.URL)
	require.NoError(t, err)
	originalTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = originalTransport }()
	http.DefaultTransport = walletRefundHTTPTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.weixin.qq.com", "api.mch.weixin.qq.com":
			copy := r.Clone(r.Context())
			copy.URL.Scheme, copy.URL.Host, copy.Host = local.Scheme, local.Host, local.Host
			return originalTransport.RoundTrip(copy)
		default:
			return nil, fmt.Errorf("unexpected external host in isolated WeChat fixture: %s", r.URL.Host)
		}
	})

	engine := gin.New()
	h := handler.NewPaymentHandler(pay, cfg)
	auth := handler.NewAuthHandler(&config.Config{}, nil, nil, service.NewSettingService(settings, &config.Config{}), nil, nil, nil, nil)
	engine.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: buyer.ID})
	})
	engine.GET("/api/v1/payment/checkout-info", h.GetCheckoutInfo)
	engine.POST("/api/v1/payment/orders", h.CreateOrder)
	engine.GET("/api/v1/auth/oauth/wechat/payment/start", auth.WeChatPaymentOAuthStart)
	engine.GET("/api/v1/auth/oauth/wechat/payment/callback", auth.WeChatPaymentOAuthCallback)

	request := func(method, path, body, userAgent string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://local.example.test"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Referer", "https://local.example.test/purchase")
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		result := httptest.NewRecorder()
		engine.ServeHTTP(result, req)
		return result
	}
	getLimits := func(userAgent string) map[string]service.MethodLimits {
		resp := request(http.MethodGet, "/api/v1/payment/checkout-info", "", userAgent, nil)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		var envelope struct {
			Data struct {
				Methods map[string]service.MethodLimits
			}
		}
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &envelope))
		return envelope.Data.Methods
	}
	wxUA := "Mozilla/5.0 MicroMessenger/8.0.0"
	outer := getLimits("Chromium")[payment.TypeWxpay]
	inner := getLimits(wxUA)[payment.TypeWxpay]
	require.Len(t, outer.SubscriptionLimits, 2)
	require.Equal(t, 1.0, outer.SingleMin)
	require.Len(t, inner.SubscriptionLimits, 1)
	require.Equal(t, 3.0, inner.SubscriptionLimits[0].SingleMin)

	confirmation := fmt.Sprintf(`{"payment_type":"wxpay","order_type":"subscription","plan_id":%d,"use_balance":true,"expected_quote":{"currency":"CNY","balance_amount":17,"pay_amount":3}}`, plan.ID)
	initial := request(http.MethodPost, "/api/v1/payment/orders", confirmation, wxUA, nil)
	require.Equal(t, http.StatusOK, initial.Code, initial.Body.String())
	var first struct{ Data service.CreateOrderResponse }
	require.NoError(t, json.Unmarshal(initial.Body.Bytes(), &first))
	require.Equal(t, payment.CreatePaymentResultOAuthRequired, first.Data.ResultType)
	require.Zero(t, first.Data.OrderID)
	require.Equal(t, 17.0, first.Data.BalanceAmount)
	assertCheckoutWallet(t, pay, buyer.ID, 29, 19)
	require.Zero(t, paymentCalls.Load())

	authorizeCheckout := func(authorizeURL string) string {
		start := request(http.MethodGet, authorizeURL, "", wxUA, nil)
		require.Equal(t, http.StatusFound, start.Code, start.Body.String())
		authorize, err := url.Parse(start.Header().Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "compatible-app", authorize.Query().Get("appid"))
		callbackURL := "/api/v1/auth/oauth/wechat/payment/callback?code=isolated-oauth&state=" + url.QueryEscape(authorize.Query().Get("state"))
		callback := request(http.MethodGet, callbackURL, "", wxUA, start.Result().Cookies())
		require.Equal(t, http.StatusFound, callback.Code)
		location, err := url.Parse(callback.Header().Get("Location"))
		require.NoError(t, err)
		fragment, err := url.ParseQuery(location.Fragment)
		require.NoError(t, err)
		token := fragment.Get("wechat_resume_token")
		require.NotEmpty(t, token, callback.Header().Get("Location"))
		return token
	}
	token := authorizeCheckout(first.Data.OAuth.AuthorizeURL)
	require.Equal(t, int32(1), oauthCalls.Load())
	assertCheckoutWallet(t, pay, buyer.ID, 29, 19)
	count, err := client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(buyer.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	resumeBody := fmt.Sprintf(`{"payment_type":"wxpay","wechat_resume_token":%q}`, token)
	require.NoError(t, settings.Set(ctx, service.SettingKeyWeChatConnectAppID, "incompatible-app"))
	changed := request(http.MethodPost, "/api/v1/payment/orders", resumeBody, wxUA, nil)
	require.Equal(t, http.StatusConflict, changed.Code, changed.Body.String())
	require.Contains(t, changed.Body.String(), "WECHAT_CHECKOUT_CONTEXT_CHANGED")
	require.Zero(t, paymentCalls.Load())
	assertCheckoutWallet(t, pay, buyer.ID, 29, 19)
	require.NoError(t, settings.Set(ctx, service.SettingKeyWeChatConnectAppID, "compatible-app"))

	// Uses the actual wallet balance at the time of the resumed request.
	require.NoError(t, users.DeductBalance(ctx, buyer.ID, 12.50))
	resumed := request(http.MethodPost, "/api/v1/payment/orders", resumeBody, wxUA, nil)
	require.Equal(t, http.StatusOK, resumed.Code, resumed.Body.String())
	var second struct{ Data service.CreateOrderResponse }
	require.NoError(t, json.Unmarshal(resumed.Body.Bytes(), &second))
	require.Equal(t, 16.50, second.Data.BalanceAmount)
	require.Equal(t, 3.50, second.Data.PayAmount)
	require.Equal(t, "FROZEN", second.Data.BalanceStatus)
	replay := request(http.MethodPost, "/api/v1/payment/orders", resumeBody, wxUA, nil)
	require.Equal(t, http.StatusConflict, replay.Code, replay.Body.String())
	require.Equal(t, int32(1), paymentCalls.Load())
	wallet, err := client.User.Get(ctx, buyer.ID)
	require.NoError(t, err)
	require.Equal(t, 16.50, wallet.FrozenRechargedBalance)
	require.Zero(t, wallet.Balance)
	count, err = client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(buyer.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	// A valid OAuth context also fences the no-gateway pure-balance branch.
	buyer = creditCheckoutFixture(t, ctx, client, users, recharge, 19)
	initial = request(http.MethodPost, "/api/v1/payment/orders", confirmation, wxUA, nil)
	require.Equal(t, http.StatusOK, initial.Code, initial.Body.String())
	require.NoError(t, json.Unmarshal(initial.Body.Bytes(), &first))
	require.Equal(t, payment.CreatePaymentResultOAuthRequired, first.Data.ResultType)
	token = authorizeCheckout(first.Data.OAuth.AuthorizeURL)
	require.Equal(t, int32(2), oauthCalls.Load())
	resumeBody = fmt.Sprintf(`{"payment_type":"wxpay","wechat_resume_token":%q}`, token)
	topup := createWalletRechargeTestOrder(t, client, buyer, 1, 0, service.OrderStatusPaid)
	require.NoError(t, recharge.ExecuteBalanceFulfillment(ctx, topup.ID))
	assertCheckoutWallet(t, pay, buyer.ID, 30, 20)

	require.NoError(t, settings.Set(ctx, service.SettingKeyWeChatConnectAppID, "incompatible-app"))
	changed = request(http.MethodPost, "/api/v1/payment/orders", resumeBody, wxUA, nil)
	require.Equal(t, http.StatusConflict, changed.Code, changed.Body.String())
	require.Contains(t, changed.Body.String(), "WECHAT_CHECKOUT_CONTEXT_CHANGED")
	assertCheckoutWallet(t, pay, buyer.ID, 30, 20)
	count, err = client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(buyer.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	count, err = client.UserSubscription.Query().Where(usersubscription.UserIDEQ(buyer.ID), usersubscription.GroupIDEQ(plan.GroupID)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	require.NoError(t, settings.Set(ctx, service.SettingKeyWeChatConnectAppID, "compatible-app"))
	_, err = client.PaymentProviderInstance.UpdateOneID(compatible.ID).SetEnabled(false).Save(ctx)
	require.NoError(t, err)
	require.NotContains(t, getLimits(wxUA), payment.TypeWxpay)
	changed = request(http.MethodPost, "/api/v1/payment/orders", resumeBody, wxUA, nil)
	require.Equal(t, http.StatusConflict, changed.Code, changed.Body.String())
	require.Contains(t, changed.Body.String(), "WECHAT_CHECKOUT_CONTEXT_CHANGED")
	assertCheckoutWallet(t, pay, buyer.ID, 30, 20)
	count, err = client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(buyer.ID), paymentorder.OrderTypeEQ(payment.OrderTypeSubscription)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	count, err = client.UserSubscription.Query().Where(usersubscription.UserIDEQ(buyer.ID), usersubscription.GroupIDEQ(plan.GroupID)).Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	_, err = client.PaymentProviderInstance.UpdateOneID(compatible.ID).SetEnabled(true).Save(ctx)
	require.NoError(t, err)
	resumed = request(http.MethodPost, "/api/v1/payment/orders", resumeBody, wxUA, nil)
	require.Equal(t, http.StatusOK, resumed.Code, resumed.Body.String())
	require.NoError(t, json.Unmarshal(resumed.Body.Bytes(), &second))
	require.Equal(t, payment.CreatePaymentResultCompleted, second.Data.ResultType)
	require.Equal(t, 20.0, second.Data.BalanceAmount)
	require.Zero(t, second.Data.PayAmount)
	require.Equal(t, "CAPTURED", second.Data.BalanceStatus)
	assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
	count, err = client.UserSubscription.Query().Where(usersubscription.UserIDEQ(buyer.ID), usersubscription.GroupIDEQ(plan.GroupID)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, int32(1), paymentCalls.Load())

	_, err = client.PaymentProviderInstance.UpdateOneID(compatible.ID).SetEnabled(false).Save(ctx)
	require.NoError(t, err)
	require.NotContains(t, getLimits(wxUA), payment.TypeWxpay)
	require.Contains(t, getLimits("Chromium"), payment.TypeWxpay)
	unavailable := request(http.MethodPost, "/api/v1/payment/orders",
		fmt.Sprintf(`{"payment_type":"wxpay","order_type":"subscription","plan_id":%d}`, plan.ID), wxUA, nil)
	require.Equal(t, http.StatusTooManyRequests, unavailable.Code, unavailable.Body.String())
	buyer = creditCheckoutFixture(t, ctx, client, users, recharge, 20)
	offline := request(http.MethodPost, "/api/v1/payment/orders",
		fmt.Sprintf(`{"payment_type":"balance","order_type":"subscription","plan_id":%d,"use_balance":true}`, plan.ID), wxUA, nil)
	require.Equal(t, http.StatusOK, offline.Code, offline.Body.String())
	require.Contains(t, offline.Body.String(), `"result_type":"completed"`)
	assertCheckoutWallet(t, pay, buyer.ID, 10, 0)
	count, err = client.UserSubscription.Query().Where(usersubscription.UserIDEQ(buyer.ID), usersubscription.GroupIDEQ(plan.GroupID)).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, int32(1), paymentCalls.Load())
}
