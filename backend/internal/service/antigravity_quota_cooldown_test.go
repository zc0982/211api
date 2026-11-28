//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type quotaCooldownOrderCache struct {
	*quotaSwitchStickyCache
	beforeDelete func()
}

type quotaCreditFailureUpstream struct {
	HTTPUpstream
	response *http.Response
	calls    int
}

func (u *quotaCreditFailureUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	u.calls++
	return u.response, nil
}

func TestAntigravityQuotaSwitch_DiagnosticsExcludeBothResponseBodies(t *testing.T) {
	sink, stopCapture := captureStructuredLog(t)
	defer stopCapture()
	repo := &stubAntigravityAccountRepo{}
	svc := &AntigravityGatewayService{accountRepo: repo, settingService: &SettingService{cfg: &config.Config{
		Gateway: config.GatewayConfig{LogUpstreamErrorBody: true},
	}}}
	const quotaPrivate = "synthetic original quota message"
	const creditsPrivate = "synthetic credits failure detail"
	account := bare429Account(17)
	account.Extra = map[string]any{"allow_overages": true}
	upstream := &quotaCreditFailureUpstream{response: &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"X-Request-Id": {"synthetic-credit-id"}},
		Body: io.NopCloser(strings.NewReader(`{"error":{"status":"RESOURCE_EXHAUSTED","message":"insufficient credits ` + creditsPrivate + `","details":[
			{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"INSUFFICIENT_CREDITS"},
			{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"` + creditsPrivate + `"}]}}`)),
	}}
	c := newBare429TestContext()
	p := antigravityRetryLoopParams{
		ctx: context.Background(), c: c, account: account, accountRepo: repo, httpUpstream: upstream,
		requestedModel: "gemini-4-argon-high", action: "streamGenerateContent", body: []byte(`{"request":{}}`),
		handleError: svc.handleUpstreamError,
	}
	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"X-Request-Id": {"synthetic-quota-id"}}}
	body := []byte(`{"error":{"status":"RESOURCE_EXHAUSTED","message":"` + quotaPrivate + `","details":[{"reason":"QUOTA_EXHAUSTED","metadata":{"quotaResetDelay":"120s"}}]}}`)
	result := svc.handleSmartRetry(p, resp, body, "https://example.invalid", 0, nil)
	require.NotNil(t, result.switchError)
	require.Equal(t, 1, upstream.calls)
	require.NotEmpty(t, repo.modelRateLimitCalls)

	sink.mu.Lock()
	defer sink.mu.Unlock()
	wantLogs := map[string][2]string{
		"quota_exhausted_switch":   {"QUOTA_EXHAUSTED", "synthetic-quota-id"},
		"quota_exhausted_cooldown": {"QUOTA_EXHAUSTED", "synthetic-quota-id"},
		"credit_overages_failed":   {"INSUFFICIENT_CREDITS", "synthetic-credit-id"},
	}
	for _, event := range sink.events {
		encoded, err := json.Marshal(event)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), quotaPrivate)
		require.NotContains(t, string(encoded), creditsPrivate)
		reason, _ := event.Fields["reason"].(string)
		if want, ok := wantLogs[reason]; ok {
			require.Equal(t, "429", fmt.Sprint(event.Fields["upstream_status_code"]))
			require.Equal(t, "RESOURCE_EXHAUSTED", event.Fields["upstream_status"])
			require.Equal(t, want[0], event.Fields["upstream_code"])
			require.Equal(t, want[1], event.Fields["upstream_request_id"])
			delete(wantLogs, reason)
		}
	}
	require.Empty(t, wantLogs, "credits failure and quota cooldown must remain diagnosable")
	raw, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	encoded, err := json.Marshal(raw)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), quotaPrivate)
	require.NotContains(t, string(encoded), creditsPrivate)
}

func (c *quotaCooldownOrderCache) CompareAndDeleteSessionAccountID(ctx context.Context, groupID int64, session string, accountID int64) (bool, error) {
	c.beforeDelete()
	return c.quotaSwitchStickyCache.CompareAndDeleteSessionAccountID(ctx, groupID, session, accountID)
}

func TestIndependentQuotaSwitchShortMixedDelayStillCools(t *testing.T) {
	for _, delay := range []time.Duration{2 * time.Second, 30 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			repo := &stubAntigravityAccountRepo{}
			start := time.Now()
			cache := &quotaCooldownOrderCache{quotaSwitchStickyCache: &quotaSwitchStickyCache{}, beforeDelete: func() {
				require.NotEmpty(t, repo.modelRateLimitCalls, "cooldown must be written before comparing the binding")
				for _, call := range repo.modelRateLimitCalls {
					require.Equal(t, int64(17), call.accountID)
					require.True(t, call.resetAt.After(start.Add(delay-time.Second)))
					require.True(t, call.resetAt.Before(time.Now().Add(delay+time.Second)))
				}
			}}
			svc := &AntigravityGatewayService{cache: cache, accountRepo: repo}
			body := []byte(fmt.Sprintf(`{"error":{"status":"RESOURCE_EXHAUSTED","details":[
				{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED"},
				{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED","metadata":{"model":"gemini-4-argon-high"}},
				{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":%q}
			]}}`, delay.String()))
			resp := &http.Response{StatusCode: http.StatusTooManyRequests}
			p := antigravityRetryLoopParams{
				ctx: context.Background(), c: newBare429TestContext(), account: bare429Account(17), accountRepo: repo,
				groupID: 51, sessionHash: "quota-session", requestedModel: "gemini-4-argon-high", handleError: svc.handleUpstreamError,
			}
			result := svc.handleSmartRetry(p, resp, body, "https://example.invalid", 0, nil)
			require.NotNil(t, result.switchError)
			require.Equal(t, int64(17), result.switchError.OriginalAccountID)
			require.Equal(t, 1, cache.calls)
			require.Zero(t, cache.legacyDeletes)
			require.Empty(t, repo.rateCalls, "known models use model cooldown")
		})
	}
}

func TestAntigravityQuotaSwitch_CooldownFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, requested, detail, wantModel string
	}{
		{"provider model without retry delay", "gemini-other", `,"metadata":{"model":"publishers/google/models/gemini-4-argon-high"}`, "gemini-4-argon-high"},
		{"request model without provider metadata", "gemini-4-argon-high", "", "gemini-4-argon-high"},
		{"account fallback without any model", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &stubAntigravityAccountRepo{}
			svc := &AntigravityGatewayService{accountRepo: repo}
			p := antigravityRetryLoopParams{ctx: context.Background(), account: bare429Account(17), requestedModel: tc.requested, handleError: svc.handleUpstreamError}
			resp := &http.Response{StatusCode: http.StatusTooManyRequests}
			body := []byte(`{"error":{"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED"` + tc.detail + `}]}}`)
			start := time.Now()
			result := svc.handleSmartRetry(p, resp, body, "https://example.invalid", 0, nil)
			require.NotNil(t, result.switchError)
			if tc.wantModel == "" {
				require.Empty(t, repo.modelRateLimitCalls)
				require.Len(t, repo.rateCalls, 1)
				require.WithinRange(t, repo.rateCalls[0].resetAt, start.Add(antigravityDefaultRateLimitDuration), time.Now().Add(antigravityDefaultRateLimitDuration))
				return
			}
			require.Empty(t, repo.rateCalls)
			require.NotEmpty(t, repo.modelRateLimitCalls)
			require.Equal(t, tc.wantModel, repo.modelRateLimitCalls[0].modelKey)
			require.WithinRange(t, repo.modelRateLimitCalls[0].resetAt, start.Add(antigravityDefaultRateLimitDuration), time.Now().Add(antigravityDefaultRateLimitDuration))
		})
	}
}
