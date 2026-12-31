.PHONY: build build-backend build-frontend test test-backend test-frontend test-frontend-critical

FRONTEND_CRITICAL_VITEST := \
	src/components/admin/channel/__tests__/types.spec.ts \
	src/components/modelPlaza/__tests__/PlazaModelPricingTable.spec.ts \
	src/components/payment/__tests__/PaymentProviderDialog.spec.ts \
	src/components/admin/payment/__tests__/AdminRefundReconcileDialog.spec.ts \
	src/components/admin/payment/__tests__/AdminWalletHoldReleaseDialog.spec.ts \
	src/utils/__tests__/intervalPrices.spec.ts \
	src/api/__tests__/admin.emailBlacklist.spec.ts \
	src/api/__tests__/admin.accounts.upstreamBillingProbe.spec.ts \
	src/components/account/__tests__/OpenAIImageSizeTiersField.spec.ts \
	src/components/admin/settings/__tests__/AdminAccessKeysSettings.i18n.spec.ts \
	src/components/admin/settings/__tests__/RegistrationEmailBlacklistEditor.spec.ts \
	src/router/__tests__/mcp-route.spec.ts \
	src/views/auth/__tests__/MCPLoginRedirect.spec.ts \
	src/views/auth/__tests__/MCPOAuthAuthorizeView.spec.ts \
	src/views/user/__tests__/MCPView.spec.ts \
	src/utils/__tests__/registrationEmailBlacklist.spec.ts \
	src/i18n/__tests__/localeKeyCompleteness.spec.ts \
	src/i18n/__tests__/localesMessageCompile.spec.ts \
	src/i18n/__tests__/runtime.spec.ts \
	src/api/__tests__/client.spec.ts \
	src/api/__tests__/tokenRefresh.spec.ts \
	src/api/__tests__/keys.bulkUpdate.spec.ts \
	src/composables/__tests__/useModelWhitelist.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.transport.spec.ts \
	src/components/account/__tests__/OpenAIQuotaResetCell.spark_shadow.spec.ts \
	src/components/keys/__tests__/BulkEditKeysModal.spec.ts \
	src/components/admin/user/__tests__/UserPlatformQuotaModal.spec.ts \
	src/views/user/__tests__/KeysView.spec.ts \
	src/api/__tests__/channelMonitorV2.spec.ts \
	src/views/auth/__tests__/LinuxDoCallbackView.spec.ts \
	src/views/auth/__tests__/WechatCallbackView.spec.ts \
	src/views/user/__tests__/PaymentView.spec.ts \
	src/views/user/__tests__/PaymentResultView.spec.ts \
	src/views/user/__tests__/ChannelStatusView.mode.spec.ts \
	src/components/user/profile/__tests__/ProfileInfoCard.spec.ts \
	src/views/admin/__tests__/SettingsView.spec.ts \
	src/components/account/__tests__/AccountPriorityCell.spec.ts \
	src/components/account/__tests__/BulkEditAccountModal.spec.ts \
	src/components/account/__tests__/CNProviderQuotaCell.spec.ts \
	src/components/account/__tests__/CreateAccountModal.spec.ts \
	src/components/account/__tests__/HeaderOverrideEditor.spec.ts \
	src/components/payment/__tests__/AmountInput.spec.ts \
	src/components/payment/__tests__/SubscriptionPlanCard.spec.ts \
	src/components/user/__tests__/UserPlatformQuotaCell.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardStats.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardOverview.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardCharts.spec.ts \
	src/composables/__tests__/useConsoleViewport.spec.ts \
	src/components/layout/__tests__/AppSidebar.spec.ts \
	src/components/layout/__tests__/SidebarStudent.spec.ts \
	src/components/layout/__tests__/AppSidebar.interaction.spec.ts \
	src/components/layout/__tests__/AppHeader.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardRecentUsage.spec.ts \
	src/views/user/__tests__/DashboardView.spec.ts \
	src/utils/__tests__/siteBillingMode.spec.ts \
	src/constants/__tests__/platforms.spec.ts \
	src/i18n/__tests__/opsLocaleKeys.spec.ts \
	src/utils/__tests__/rechargeBonus.spec.ts \
	src/views/admin/__tests__/AccountsView.lite.spec.ts \
	src/views/admin/__tests__/AccountsView.sparkShadow.spec.ts \
	src/components/account/__tests__/UpstreamRequestIdHeaderField.spec.ts \
	src/components/admin/group/__tests__/CodexManifestAccountsField.spec.ts \
	src/features/channel-monitor-v2/__tests__/designSystem.structure.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorFormat.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorZoom.spec.ts \
	src/components/account/__tests__/AccountStatusIndicator.spec.ts \
	src/components/account/__tests__/ClaudeResetCreditsCell.spec.ts \
	src/components/account/__tests__/EditAccountModal.spec.ts \
	src/components/account/__tests__/ModelWhitelistSelector.spec.ts \
	src/components/keys/__tests__/UseKeyModal.spec.ts \
	src/views/admin/__tests__/DashboardView.spec.ts \
	src/api/__tests__/codex.spec.ts \
	src/api/__tests__/admin.accounts.grokModelDiagnostics.spec.ts \
	src/components/account/__tests__/GrokModelDiagnosticsPanel.spec.ts \
	src/components/account/__tests__/EditAccountModal.grokUpstream.spec.ts \
	src/components/admin/settings/__tests__/AdminAccessKeysSettings.spec.ts \
	src/views/admin/__tests__/ChannelsView.webSearchEmulation.spec.ts \
	src/views/admin/__tests__/ChannelsView.bedrockCompat.spec.ts \
	src/views/admin/__tests__/ChannelsView.ultrafastPricing.spec.ts \
	src/views/admin/__tests__/GroupsView.openaiForcedTier.spec.ts \
	src/views/admin/__tests__/groupsOpenAIFast.spec.ts \
	src/components/account/__tests__/credentialsBuilder.spec.ts \
	src/components/common/__tests__/PlatformTypeBadge.openaiPlans.spec.ts \
	src/components/account/__tests__/credentialsBuilder.platformCatalog.spec.ts \
	src/components/account/__tests__/OpenCodeGoProtocolRulesEditor.spec.ts \
	src/components/user/profile/__tests__/ProfileIdentityBindingsSection.spec.ts \
	src/components/admin/channel/__tests__/PricingEntryCard.modelDefaultPrice.spec.ts \
	src/api/__tests__/settings.authSourceDefaults.spec.ts \
	src/components/account/__tests__/AccountUsageCell.spec.ts \
	src/components/admin/__tests__/ErrorPassthroughRulesModal.toggle.spec.ts \
	src/components/admin/account/__tests__/ScheduledTestsPanel.results.spec.ts \
	src/components/admin/group/__tests__/GroupRPMOverridesModal.edit.spec.ts \
	src/components/admin/group/__tests__/GroupRateMultipliersModal.requests.spec.ts \
	src/components/admin/monitor/__tests__/MonitorTemplateManagerDialog.requests.spec.ts \
	src/components/admin/usage/__tests__/UsageCleanupDialog.spec.ts \
	src/components/admin/usage/__tests__/UsageTable.spec.ts \
	src/components/admin/usage/__tests__/UsageStatsCards.spec.ts \
	src/components/admin/account/__tests__/AccountStatsModal.spec.ts \
	src/components/common/__tests__/HelpTooltip.spec.ts \
	src/components/common/__tests__/ProxySelector.accountCount.spec.ts \
	src/views/admin/__tests__/ChannelsView.exposeResponseModel.spec.ts \
	src/views/admin/__tests__/RiskControlView.spec.ts \
	src/views/admin/__tests__/UsageView.spec.ts \
	src/components/admin/user/__tests__/BulkEditUserModal.spec.ts \
	src/components/auth/__tests__/PendingOAuthCreateAccountForm.spec.ts \
	src/components/common/__tests__/AnnouncementBell.spec.ts \
	src/components/common/__tests__/BaseDialog.escape.spec.ts \
	src/components/common/__tests__/disabledSelectors.spec.ts \
	src/components/user/profile/__tests__/ProfileBalanceNotifyCard.spec.ts \
	src/components/user/profile/__tests__/ProfileEditForm.draft.spec.ts \
	src/composables/__tests__/useBatchImageAccess.retry.spec.ts \
	src/composables/__tests__/useStepUp.spec.ts \
	src/stores/__tests__/adminCompliance.reset.spec.ts \
	src/utils/__tests__/formatBytes.spec.ts \
	src/utils/__tests__/latencyHealth.spec.ts \
	src/utils/__tests__/pricing.formatScaled.spec.ts \
	src/views/admin/__tests__/BackupView.spec.ts \
	src/views/admin/__tests__/ChannelsView.modelSync.spec.ts \
	src/views/admin/__tests__/PluginsView.spec.ts \
	src/views/admin/__tests__/channelPlatformOptions.spec.ts \
	src/views/admin/ops/components/__tests__/OpsAlertEventsCard.pagination.spec.ts \
	src/views/admin/ops/components/__tests__/OpsAlertRulesCard.duration.spec.ts \
	src/views/admin/ops/components/__tests__/OpsDashboardHeader.spec.ts \
	src/views/admin/ops/components/__tests__/OpsErrorDetailModal.spec.ts \
	src/views/admin/ops/utils/__tests__/errorDetailResponse.spec.ts \
	src/views/admin/ops/components/__tests__/OpsSettingsDialog.loading.spec.ts \
	src/views/user/__tests__/AirwallexPaymentView.lifecycle.spec.ts \
	src/views/user/__tests__/CustomPageView.race.spec.ts \
	src/views/user/__tests__/StripePaymentView.spec.ts \
	src/views/user/__tests__/UsageView.spec.ts \
	src/components/account/__tests__/UsageProgressBar.spec.ts \
	src/components/admin/group/__tests__/GroupI18nField.spec.ts \
	src/components/admin/group/__tests__/GroupRPMOverridesModal.requests.spec.ts \
	src/components/admin/group/__tests__/GroupRateMultipliersModal.edit.spec.ts \
	src/components/common/__tests__/LocaleSwitcher.spec.ts \
	src/components/common/__tests__/Select.ime.spec.ts \
	src/components/payment/__tests__/paymentCountdown.spec.ts \
	src/composables/__tests__/useGeminiOAuth.errors.spec.ts \
	src/features/channel-monitor-v2/__tests__/MonitorSettingsPanel.spec.ts \
	src/utils/__tests__/geminiExplicitCache.spec.ts \
	src/views/admin/ops/components/__tests__/OpsDashboardHeader.timezone.spec.ts \
	src/views/admin/ops/components/__tests__/OpsRequestDetailsModal.spec.ts \
	src/views/user/__tests__/ChannelStatusV1View.details.spec.ts \
	src/features/brand-home/__tests__/homeLogic.spec.ts \
	src/features/brand-home/__tests__/plazaCards.spec.ts \
	src/features/brand-home/__tests__/HomeEntry.spec.ts \
	src/features/brand-home/__tests__/BrandHome.spec.ts \
	src/features/brand-home/__tests__/vReveal.spec.ts \
	src/features/brand-home/__tests__/useBrandTheme.spec.ts \
	src/features/brand-home/__tests__/ThemeToggle.spec.ts \
	src/features/brand-home/__tests__/starlink.spec.ts \
	src/features/brand-home/__tests__/motion.spec.ts \
	src/features/brand-home/__tests__/sceneClock.spec.ts \
	src/features/brand-home/__tests__/RollingNumber.spec.ts \
	src/features/brand-home/__tests__/mediaQuery.spec.ts \
	src/components/user/__tests__/PlatformUsageBreakdown.spec.ts \
	src/components/account/__tests__/OllamaCloudUsageCell.spec.ts \
	src/utils/__tests__/ccswitchImport.spec.ts \
	src/components/account/__tests__/openaiServiceTierBilling.spec.ts \
	src/components/admin/usage/__tests__/UsageCleanupPreview.spec.ts \
	src/router/__tests__/payment-result-title.spec.ts \
	src/views/__tests__/KeyUsageView.spec.ts \
	src/views/admin/__tests__/ChannelsView.videoReadBridge.spec.ts \
	src/components/admin/__tests__/ErrorPassthroughRulesModal.description.spec.ts \
	src/components/admin/__tests__/TLSFingerprintProfilesModal.description.spec.ts \
	src/components/common/__tests__/VersionBadge.restart.spec.ts \
	src/components/layout/__tests__/AppSidebar.channels.spec.ts \
	src/views/admin/__tests__/ChannelsView.clearDescription.spec.ts \
	src/components/common/__tests__/Pagination.lowerBound.spec.ts \
	src/stores/__tests__/auth.spec.ts \
	src/components/admin/account/__tests__/ReAuthAccountModal.google.spec.ts \
	src/utils/__tests__/imageUsage.spec.ts \
	src/utils/__tests__/numberInput.spec.ts \
	src/views/admin/ops/utils/__tests__/emailSeverity.spec.ts

# 一键编译前后端
build: build-backend build-frontend

# 编译后端（复用 backend/Makefile）
build-backend:
	@$(MAKE) -C backend build

# 编译前端（需要已安装依赖）
build-frontend:
	@pnpm --dir frontend run build

# 运行测试（后端 + 前端）
test: test-backend test-frontend

test-backend:
	@$(MAKE) -C backend test

test-frontend:
	@pnpm --dir frontend run lint:check
	@pnpm --dir frontend run typecheck
	@$(MAKE) test-frontend-critical

test-frontend-critical:
	@pnpm --dir frontend exec vitest run $(FRONTEND_CRITICAL_VITEST)
