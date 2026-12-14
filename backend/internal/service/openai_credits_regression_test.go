//go:build unit

package service

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type credits429SnapshotRepo struct {
	oauth429RateLimitRepo
	updates map[string]any
}

// A reset-card trigger is not an administrative stop threshold. In production,
// a 99% weekly window with spendable credits and no reset card stranded the pool.
func TestOpenAICreditsScheduling_ResetTriggerWithSpendableCredits(t *testing.T) {
	for _, window := range []string{"5h", "7d"} {
		for _, state := range []string{"", OpenAIAutoResetStatusNoCredit, OpenAIAutoResetStatusChecking, OpenAIAutoResetStatusFailed, OpenAIAutoResetStatusResetting} {
			t.Run(window+"/"+state, func(t *testing.T) {
				now := time.Now()
				balance := "60000.5"
				account := &Account{ID: 8183, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Extra: map[string]any{
					"codex_" + window + "_used_percent":      99.0,
					"codex_" + window + "_reset_at":          now.Add(time.Hour).Format(time.RFC3339),
					"codex_usage_updated_at":                 now.Format(time.RFC3339),
					OpenAIAutoResetCreditEnabledExtraKey:     true,
					OpenAIAutoResetCredit5hThresholdExtraKey: 0.99,
					OpenAIAutoResetCredit7dThresholdExtraKey: 0.99,
					OpenAIAutoResetCreditStateExtraKey:       OpenAIAutoResetCreditState{Status: state, CheckedAt: now.Format(time.RFC3339)},
					openaiQuotaCreditsKey:                    openAICreditsSnapshot{Credits: &OpenAICredits{HasCredits: true, Balance: &balance}, FetchedAt: now.Unix()},
				}}
				ctx := context.Background()
				scheduler := &defaultOpenAIAccountScheduler{}
				paused, decision := shouldAutoPauseOpenAIAccountByQuota(ctx, account)
				require.False(t, paused, "reset-card state must not strand spendable credits: %+v", decision)
				compatible, reason := scheduler.isAccountRequestCompatibleReason(ctx, account, OpenAIAccountScheduleRequest{})
				require.True(t, compatible, reason)
				require.Empty(t, openAICompatibleAccountEligibilityFailureReasonBeforeProfit(ctx, account, PlatformOpenAI, "", false, ""))

				// Independent administrative limits still apply below exhaustion.
				account.Extra["auto_pause_"+window+"_threshold"] = 0.95
				paused, decision = shouldAutoPauseOpenAIAccountByQuota(ctx, account)
				require.True(t, paused)
				require.Equal(t, window, decision.window)
				require.True(t, EvaluateAccountSchedulingThreshold(account, map[string]int{PlatformOpenAI: 95}, now).ShouldPause)
				delete(account.Extra, "auto_pause_"+window+"_threshold")

				for _, snapshot := range []any{
					nil,
					openAICreditsSnapshot{Credits: &OpenAICredits{HasCredits: false}, FetchedAt: now.Unix()},
					openAICreditsSnapshot{Credits: &OpenAICredits{HasCredits: true}, FetchedAt: now.Add(-9 * time.Hour).Unix()},
				} {
					account.Extra[openaiQuotaCreditsKey] = snapshot
					paused, decision = shouldAutoPauseOpenAIAccountByQuota(ctx, account)
					require.True(t, paused, "missing, exhausted or stale credits must not bypass reset wait")
					require.Equal(t, "quota_auto_reset_pending_"+window, decision.reason)
				}
			})
		}
	}
}

func (r *credits429SnapshotRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	r.updates = updates
	return nil
}

func TestOpenAICreditsScheduling_SelectAccountAtResetTrigger(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		for _, batch := range []bool{false, true} {
			t.Run("advanced="+strconv.FormatBool(advanced)+"/batch="+strconv.FormatBool(batch), func(t *testing.T) {
				resetOpenAIAdvancedSchedulerSettingCacheForTest()
				now := time.Now()
				account := Account{ID: 8184, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 1, Extra: map[string]any{
					"codex_7d_used_percent":                  99.0,
					"codex_7d_reset_at":                      now.Add(24 * time.Hour).Format(time.RFC3339),
					"codex_usage_updated_at":                 now.Format(time.RFC3339),
					OpenAIAutoResetCreditEnabledExtraKey:     true,
					OpenAIAutoResetCredit7dThresholdExtraKey: 0.99,
					OpenAIAutoResetCreditStateExtraKey:       OpenAIAutoResetCreditState{Status: OpenAIAutoResetStatusNoCredit, CheckedAt: now.Format(time.RFC3339)},
					openaiQuotaCreditsKey:                    openAICreditsSnapshot{Credits: &OpenAICredits{HasCredits: true}, FetchedAt: now.Unix()},
				}}
				cfg := &config.Config{}
				cfg.Gateway.Scheduling.LoadBatchEnabled = batch
				svc := &OpenAIGatewayService{
					accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{account}},
					cache:       &schedulerTestGatewayCache{}, cfg: cfg,
					rateLimitService:   newOpenAIAdvancedSchedulerRateLimitService(strconv.FormatBool(advanced)),
					concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{}),
				}
				groupID := int64(8184)
				selection, _, err := svc.SelectAccountWithScheduler(context.Background(), &groupID, "", "", "gpt-5.4-mini", nil, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err, "a funded account must not turn the whole pool into a 503")
				require.NotNil(t, selection)
				require.NotNil(t, selection.Account)
				require.Equal(t, account.ID, selection.Account.ID)
				if selection.ReleaseFunc != nil {
					selection.ReleaseFunc()
				}
			})
		}
	}
}

func TestOpenAI429FastPath_ResponseCreditsOverrideCache(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cachedCredits bool
		response      string
		expired       bool
		wantRetry     bool
	}{
		{"depleted response overrides positive cache", true, "false", false, false},
		{"positive response overrides depleted cache", false, "true", false, true},
		{"missing response uses positive cache", true, "", false, true},
		{"missing response uses depleted cache", false, "", false, false},
		{"cached credits retry window expires", true, "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			account := &Account{ID: 8181, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
				"codex_5h_used_percent":  100.0,
				"codex_5h_reset_at":      now.Add(time.Hour).Format(time.RFC3339),
				"codex_usage_updated_at": now.Format(time.RFC3339),
				openaiQuotaCreditsKey: openAICreditsSnapshot{
					Credits: &OpenAICredits{HasCredits: tc.cachedCredits}, FetchedAt: now.Unix(),
				},
			}}
			headers := http.Header{}
			headers.Set("x-codex-primary-used-percent", "100")
			headers.Set("x-codex-primary-reset-after-seconds", "3600")
			headers.Set("x-codex-primary-window-minutes", "300")
			if tc.response != "" {
				headers.Set("x-codex-credits-has-credits", tc.response)
				headers.Set("x-codex-credits-unlimited", "false")
			}
			repo := &credits429SnapshotRepo{}
			limits := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			svc := &OpenAIGatewayService{rateLimitService: limits}
			limits.SetAccountRuntimeBlocker(svc)
			if tc.expired {
				svc.openaiOAuth429RetryStartedAt.Store(account.ID, now.Add(-openAIOAuth429RetryWindow-time.Second))
			}

			// Exercise each retry entry before an existing runtime block can mask it.
			require.Equal(t, tc.wantRetry, svc.ShouldRetryOpenAIOAuth429(account, headers, nil))
			require.Equal(t, tc.wantRetry, svc.shouldRetryOpenAIOAuth429OnSameAccountWithResponse(account, 429, false, headers, nil))
			require.False(t, svc.handleOpenAIAccountUpstreamError(context.Background(), account, 429, headers, nil))
			require.Equal(t, !tc.wantRetry, svc.isOpenAIAccountRuntimeBlocked(account))
			require.Equal(t, tc.wantRetry, svc.shouldRetryOpenAIOAuth429OnSameAccountWithResponse(account, 429, false, headers, nil))
			if tc.wantRetry {
				require.Zero(t, repo.setRateLimitedCalls)
			} else {
				require.False(t, svc.shouldRetryOpenAIOAuth429OnSameAccount(account, 429, false), "cached credits must not restart retries on a blocked account")
				require.Equal(t, 1, repo.setRateLimitedCalls)
				require.WithinDuration(t, now.Add(time.Hour), repo.lastRateLimitedUntil, 2*time.Second)
				if tc.response == "false" {
					snapshot := repo.updates[openaiQuotaCreditsKey].(openAICreditsSnapshot)
					require.False(t, snapshot.Credits.HasCredits)
				}
			}
		})
	}
}

func TestOpenAICreditsScheduling_PreservesOtherWindowThreshold(t *testing.T) {
	for _, exhaustedWindow := range []string{"5h", "7d"} {
		for _, autoReset := range []bool{false, true} {
			t.Run(exhaustedWindow+"/autoReset="+strconv.FormatBool(autoReset), func(t *testing.T) {
				now := time.Now()
				otherWindow := "5h"
				if exhaustedWindow == "5h" {
					otherWindow = "7d"
				}
				account := &Account{ID: 8182, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
					"codex_" + exhaustedWindow + "_used_percent": 100.0,
					"codex_" + exhaustedWindow + "_reset_at":     now.Add(24 * time.Hour).Format(time.RFC3339),
					"codex_" + otherWindow + "_used_percent":     91.0,
					"codex_" + otherWindow + "_reset_at":         now.Add(time.Hour).Format(time.RFC3339),
					"codex_usage_updated_at":                     now.Format(time.RFC3339),
					"auto_pause_5h_threshold":                    0.90,
					"auto_pause_7d_threshold":                    0.90,
					OpenAIAutoResetCreditEnabledExtraKey:         autoReset,
					openaiQuotaCreditsKey: openAICreditsSnapshot{
						Credits: &OpenAICredits{HasCredits: true}, FetchedAt: now.Unix(),
					},
				}}
				decision := EvaluateAccountSchedulingThreshold(account, map[string]int{PlatformOpenAI: 90}, now)
				require.True(t, decision.ShouldPause)
				require.Equal(t, otherWindow, decision.Window)
				paused, quotaDecision := shouldAutoPauseOpenAIAccountByQuota(context.Background(), account)
				require.True(t, paused)
				require.Equal(t, otherWindow, quotaDecision.window)
				if autoReset {
					key := OpenAIAutoResetCredit5hThresholdExtraKey
					if otherWindow == "7d" {
						key = OpenAIAutoResetCredit7dThresholdExtraKey
					}
					account.Extra[key] = 0.90
					paused, quotaDecision = shouldAutoPauseOpenAIAccountByQuota(context.Background(), account)
					require.True(t, paused)
					require.Equal(t, "quota_auto_reset_credit_check_"+otherWindow, quotaDecision.reason)
				}

				account.Extra["codex_"+otherWindow+"_used_percent"] = 80.0
				require.False(t, EvaluateAccountSchedulingThreshold(account, map[string]int{PlatformOpenAI: 90}, now).ShouldPause)
				paused, _ = shouldAutoPauseOpenAIAccountByQuota(context.Background(), account)
				require.False(t, paused, "credits still cover the exhausted window")

				account.Extra["codex_"+otherWindow+"_used_percent"] = 100.0
				require.False(t, EvaluateAccountSchedulingThreshold(account, map[string]int{PlatformOpenAI: 90}, now).ShouldPause)
				paused, _ = shouldAutoPauseOpenAIAccountByQuota(context.Background(), account)
				require.False(t, paused, "credits can cover both exhausted windows")
			})
		}
	}
}

func TestOpenAICreditsScheduling_PerWindowResetDisabledWithCredits(t *testing.T) {
	for _, tc := range []struct {
		name           string
		disabledWindow string
		enabledWindow  string
	}{
		{name: "5h_reset_disabled", disabledWindow: "5h", enabledWindow: "7d"},
		{name: "7d_reset_disabled", disabledWindow: "7d", enabledWindow: "5h"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			disabledKey := OpenAIAutoResetCredit5hDisabledExtraKey
			enabledThresholdKey := OpenAIAutoResetCredit7dThresholdExtraKey
			if tc.disabledWindow == "7d" {
				disabledKey = OpenAIAutoResetCredit7dDisabledExtraKey
				enabledThresholdKey = OpenAIAutoResetCredit5hThresholdExtraKey
			}
			newAccount := func(disabledUsed, enabledUsed float64, pauseThreshold float64) *Account {
				extra := map[string]any{
					"codex_" + tc.disabledWindow + "_used_percent": disabledUsed,
					"codex_" + tc.disabledWindow + "_reset_at":     now.Add(time.Hour).Format(time.RFC3339),
					"codex_" + tc.enabledWindow + "_used_percent":  enabledUsed,
					"codex_" + tc.enabledWindow + "_reset_at":      now.Add(24 * time.Hour).Format(time.RFC3339),
					"codex_usage_updated_at":                       now.Format(time.RFC3339),
					OpenAIAutoResetCreditEnabledExtraKey:           true,
					disabledKey:                                    true,
					enabledThresholdKey:                            0.99,
					OpenAIAutoResetCreditStateExtraKey: OpenAIAutoResetCreditState{
						Status:    OpenAIAutoResetStatusNoCredit,
						CheckedAt: now.Format(time.RFC3339),
					},
					openaiQuotaCreditsKey: openAICreditsSnapshot{
						Credits:   &OpenAICredits{HasCredits: true},
						FetchedAt: now.Unix(),
					},
				}
				if pauseThreshold > 0 {
					extra["auto_pause_"+tc.disabledWindow+"_threshold"] = pauseThreshold
				}
				return &Account{ID: 8185, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Extra: extra}
			}

			// 1) Disabled window is exhausted (100%) with spendable credits and pause threshold 0.90 -> credits exempt exhausted window.
			paused, decision := shouldAutoPauseOpenAIAccountByQuota(context.Background(), newAccount(100.0, 10.0, 0.90))
			require.False(t, paused, "spendable credits must exempt exhausted %s window even when auto-reset is disabled for it: %+v", tc.disabledWindow, decision)

			// 2) Disabled window is below exhaustion (91%) with pause threshold 0.90 -> normal pause applies directly.
			paused, decision = shouldAutoPauseOpenAIAccountByQuota(context.Background(), newAccount(91.0, 10.0, 0.90))
			require.True(t, paused)
			require.Equal(t, tc.disabledWindow, decision.window)
			require.Empty(t, decision.reason)

			// 3) Enabled window hits auto-reset threshold (99%) without pause threshold -> spendable credits do not block scheduling even with no_credit reset state.
			paused, decision = shouldAutoPauseOpenAIAccountByQuota(context.Background(), newAccount(10.0, 99.0, 0))
			require.False(t, paused, "spendable credits must keep %s window schedulable at reset threshold: %+v", tc.enabledWindow, decision)
		})
	}
}
