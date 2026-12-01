<template>
  <AppLayout>
    <div class="console-purchase">
      <div class="console-page-heading">
        <div>
          <h1 class="page-title">{{ t('payment.console.title') }}</h1>
          <p class="page-description">{{ t('payment.console.description') }}</p>
        </div>
        <router-link v-if="tabs.length > 0" to="/orders" class="console-link" data-testid="purchase-orders-link">
          {{ t('payment.console.myOrders') }} <span aria-hidden="true">→</span>
        </router-link>
      </div>
      <div v-if="loading" class="flex items-center justify-center py-20">
        <div class="h-8 w-8 animate-spin rounded-full border-4 border-primary-500 border-t-transparent"></div>
      </div>
      <template v-else>
        <!-- Tab Switcher (hide during payment and subscription confirm) -->
        <div v-if="tabs.length > 1 && paymentPhase === 'select' && !selectedPlan" class="tabs console-purchase-tabs self-start" role="tablist">
          <button v-for="tab in tabs" :key="tab.key"
            type="button" role="tab" :aria-selected="activeTab === tab.key"
            class="tab"
            :class="{ 'tab-active': activeTab === tab.key }"
            @click="activeTab = tab.key">{{ tab.label }}</button>
        </div>
        <!-- Payment in progress (shared by recharge and subscription) -->
        <template v-if="paymentPhase === 'paying'">
          <PaymentStatusPanel
            :order-id="paymentState.orderId"
            :amount="paymentState.amount"
            :pay-amount="paymentState.payAmount"
            :qr-code="paymentState.qrCode"
            :expires-at="paymentState.expiresAt"
            :payment-type="paymentState.paymentType"
            :pay-url="paymentState.payUrl"
            :order-type="paymentState.orderType"
            :currency="paymentState.currency || selectedCurrency"
            :out-trade-no="paymentState.outTradeNo"
            :mobile-alipay-deep-link="paymentState.alipayMobilePrecreateDeepLink"
            @done="onPaymentDone"
            @success="onPaymentSuccess"
            @settled="onPaymentSettled"
          />
        </template>
        <!-- Tab content (select phase) -->
        <template v-else>
          <!-- Neither top-up nor subscriptions available (balance recharge disabled via API while subscriptions are off) -->
          <div v-if="tabs.length === 0" class="card py-16 text-center">
            <p class="text-gray-500 dark:text-gray-400">{{ t('payment.billingUnavailable') }}</p>
          </div>
          <!-- Top-up Tab -->
          <template v-else-if="activeTab === 'recharge'">
            <div v-if="enabledMethods.length === 0" class="card py-16 text-center">
              <p class="text-gray-500 dark:text-gray-400">{{ t('payment.notAvailable') }}</p>
            </div>
            <div v-else class="console-purchase-grid">
              <div class="console-purchase-main">
                <!-- 充值赠送活动文案（后台 Markdown 配置，空则不渲染） -->
                <div
                  v-if="renderedBonusNotice"
                  class="rounded-xl border border-star-bronze/30 bg-star-gold/10 px-4 py-3 text-sm leading-relaxed text-gray-800 dark:text-gray-100 [&_a]:font-medium [&_a]:underline [&_h1]:text-base [&_h1]:font-semibold [&_h2]:text-base [&_h2]:font-semibold [&_h3]:text-sm [&_h3]:font-semibold [&_ol]:my-1 [&_ol]:ml-5 [&_ol]:list-decimal [&_p]:my-1 [&_strong]:font-semibold [&_ul]:my-1 [&_ul]:ml-5 [&_ul]:list-disc"
                  data-testid="recharge-bonus-notice"
                  v-html="renderedBonusNotice"
                ></div>
                <section>
                  <h2 class="console-section-title">{{ t('payment.console.chooseAmount') }}</h2>
                  <AmountInput
                    v-model="amount"
                    console
                    :amounts="[50, 100, 200, 500, 1000]"
                    :min="globalMinAmount"
                    :max="globalMaxAmount"
                    :bonus-tiers="rechargeBonusTiers"
                    :bonus-mode="rechargeBonusMode"
                    :multiplier="balanceRechargeMultiplier"
                    :currency="selectedCurrency"
                  />
                  <p v-if="amountError" class="mt-2 text-xs text-star-bronze dark:text-star-bronze-night">{{ amountError }}</p>
                </section>
                <section v-if="enabledMethods.length >= 1">
                  <h2 class="console-section-title">{{ t('payment.console.colMethod') }}</h2>
                  <PaymentMethodSelector
                    console
                    :methods="methodOptions"
                    :selected="selectedMethod"
                    @select="selectedMethod = $event"
                  />
                </section>
              </div>
              <aside class="console-summary" :aria-label="t('payment.console.summary')">
                <h2 class="console-summary__title">{{ t('payment.console.summary') }}</h2>
                <dl class="console-summary__rows">
                  <div>
                    <dt>{{ t('payment.rechargeAccount') }}</dt>
                    <dd>{{ user?.username || '' }}</dd>
                  </div>
                  <div>
                    <dt>{{ t('payment.currentBalance') }}</dt>
                    <dd class="font-mono">${{ currentBalance.toFixed(2) }}</dd>
                  </div>
                  <div>
                    <dt>{{ t('payment.paymentAmount') }}</dt>
                    <dd class="font-mono" :class="{ 'is-struck': discountAmount > 0 }">{{ validAmount > 0 ? formatSelectedPaymentAmount(validAmount) : '—' }}</dd>
                  </div>
                  <div v-if="validAmount > 0 && discountAmount > 0" data-testid="recharge-discount-row">
                    <dt>{{ t('payment.rechargeBonus.discountLabelWithPercent', { percent: formatRechargeBonusNumber(bonusQuote.percent) }) }}</dt>
                    <dd class="font-mono">-{{ formatSelectedPaymentAmount(discountAmount) }}</dd>
                  </div>
                  <div v-if="validAmount > 0 && feeRate > 0">
                    <dt>{{ t('payment.fee') }} ({{ feeRate }}%)</dt>
                    <dd class="font-mono">{{ formatSelectedPaymentAmount(feeAmount) }}</dd>
                  </div>
                  <div v-if="validAmount > 0 && showActualPay" class="console-summary__rule">
                    <dt>{{ t('payment.actualPay') }}</dt>
                    <dd class="font-mono">{{ formatSelectedPaymentAmount(totalAmount) }}</dd>
                  </div>
                  <div v-if="validAmount > 0 && showBonusRow" data-testid="recharge-bonus-row">
                    <dt>{{ t('payment.rechargeBonus.amountLabelWithPercent', { percent: formatRechargeBonusNumber(bonusQuote.percent) }) }}</dt>
                    <dd class="font-mono">+${{ bonusQuote.bonus.toFixed(2) }}</dd>
                  </div>
                  <div v-if="validAmount > 0 && showCreditedBalance" data-testid="recharge-credited-row">
                    <dt>{{ t('payment.creditedBalance') }}</dt>
                    <dd class="font-mono">${{ creditedAmount.toFixed(2) }}</dd>
                  </div>
                  <div class="console-summary__rule">
                    <dt>{{ t('payment.console.method') }}</dt>
                    <dd>{{ selectedMethodLabel }}</dd>
                  </div>
                </dl>
                <p class="console-summary__label">{{ t('payment.console.balanceAfter') }}</p>
                <p class="console-summary__total font-mono" data-testid="balance-after">${{ balanceAfter.toFixed(2) }}</p>
                <p v-if="balanceRechargeMultiplier !== 1" class="console-summary__note">
                  {{ t('payment.rechargeRatePreview', { currency: selectedCurrency, usd: formatBalanceRechargeMultiplier(balanceRechargeMultiplier) }) }}
                </p>
                <button type="button" class="console-summary__pay" :disabled="!canSubmit || submitting" @click="handleSubmitRecharge">
                  <span v-if="submitting" class="flex items-center justify-center gap-2">
                    <span class="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent"></span>
                    {{ t('common.processing') }}
                  </span>
                  <span v-else>{{ t('payment.createOrder') }} {{ formatSelectedPaymentAmount(totalAmount) }}</span>
                </button>
                <p class="console-summary__note">{{ t('payment.console.payHint') }}</p>
              </aside>
            </div>
          </template>
          <!-- Subscribe Tab -->
          <template v-else-if="activeTab === 'subscription'">
            <!-- Subscription confirm (inline, replaces plan list) -->
            <div v-if="selectedPlan" class="console-purchase-grid console-subscribe-checkout" data-testid="subscription-checkout">
              <div class="console-purchase-main">
                <section class="console-subscribe-plan">
                  <button type="button" class="console-link console-subscribe-back" @click="selectedPlan = null">
                    <span aria-hidden="true">←</span> {{ t('payment.wallet.backToPlans') }}
                  </button>
                  <div class="console-subscribe-plan__heading">
                    <span :class="['rounded-full border px-3 py-1 text-xs font-medium', planBadgeClass]">
                      {{ platformLabel(selectedPlan.group_platform || '') }}
                    </span>
                    <h2>{{ selectedPlan.name }}</h2>
                  </div>
                  <p class="console-subscribe-plan__price">
                    <del v-if="selectedPlan.original_price" class="font-mono">{{ formatWalletUSD(selectedPlan.original_price) }}</del>
                    <strong class="font-mono">{{ formatWalletUSD(selectedPlan.price) }}</strong>
                    <span>/ {{ planValiditySuffix }}</span>
                  </p>
                  <p v-if="selectedPlan.description" class="console-subscribe-plan__description">{{ selectedPlan.description }}</p>
                  <dl class="console-subscribe-plan__limits">
                    <div>
                      <dt>{{ t('payment.planCard.rate') }}</dt>
                      <dd class="font-mono">×{{ selectedPlan.rate_multiplier ?? 1 }}</dd>
                    </div>
                    <div v-if="planHasPeakRate(selectedPlan)">
                      <dt>{{ t('payment.planCard.peakRate') }}</dt>
                      <dd class="font-mono">{{ planPeakRateLabel(selectedPlan) }}</dd>
                    </div>
                    <div v-if="selectedPlan.daily_limit_usd != null">
                      <dt>{{ t('payment.planCard.dailyLimit') }}</dt>
                      <dd class="font-mono">{{ formatWalletUSD(selectedPlan.daily_limit_usd) }}</dd>
                    </div>
                    <div v-if="selectedPlan.weekly_limit_usd != null">
                      <dt>{{ t('payment.planCard.weeklyLimit') }}</dt>
                      <dd class="font-mono">{{ formatWalletUSD(selectedPlan.weekly_limit_usd) }}</dd>
                    </div>
                    <div v-if="selectedPlan.monthly_limit_usd != null">
                      <dt>{{ t('payment.planCard.monthlyLimit') }}</dt>
                      <dd class="font-mono">{{ formatWalletUSD(selectedPlan.monthly_limit_usd) }}</dd>
                    </div>
                    <div v-if="selectedPlan.daily_limit_usd == null && selectedPlan.weekly_limit_usd == null && selectedPlan.monthly_limit_usd == null">
                      <dt>{{ t('payment.planCard.quota') }}</dt>
                      <dd>{{ t('payment.planCard.unlimited') }}</dd>
                    </div>
                  </dl>
                </section>

                <section class="console-subscribe-wallet">
                  <label class="console-subscribe-wallet__toggle">
                    <span>
                      <span class="console-section-title">{{ t('payment.wallet.useBalance') }}</span>
                      <span class="console-subscribe-wallet__available">
                        {{ t('payment.wallet.deductible') }}
                        <strong class="font-mono">{{ formatWalletUSD(deductibleBalance) }}</strong>
                      </span>
                    </span>
                    <input
                      v-model="useBalance"
                      type="checkbox"
                      role="switch"
                      class="console-subscribe-wallet__switch"
                      :aria-label="t('payment.wallet.useBalance')"
                      :aria-describedby="walletTotalBalance > deductibleBalance ? 'subscription-wallet-sources' : undefined"
                      :disabled="deductibleBalance <= 0 || submitting"
                    />
                  </label>
                  <p v-if="walletTotalBalance > deductibleBalance" id="subscription-wallet-sources" class="console-subscribe-wallet__note">
                    {{ t('payment.wallet.sourceBreakdown', { total: formatWalletUSD(walletTotalBalance), deductible: formatWalletUSD(deductibleBalance) }) }}
                  </p>
                  <p v-if="subscriptionQuote.minimumLimited" class="console-subscribe-wallet__notice" role="status">
                    {{ t('payment.wallet.minimumLimited', { amount: formatWalletUSD(subscriptionQuote.balanceAmount) }) }}
                  </p>
                  <p v-if="!onlineAvailable && !subscriptionQuote.walletOnly" class="console-subscribe-wallet__notice" role="status">
                    {{ t(deductibleBalance < selectedPlan.price ? 'payment.wallet.offlineInsufficient' : 'payment.wallet.offlineEnableBalance',
                      { amount: formatWalletUSD(deductibleBalance) }) }}
                  </p>
                </section>

                <section v-if="onlineAvailable && !subscriptionQuote.walletOnly">
                  <h2 class="console-section-title">{{ t('payment.wallet.onlineMethods') }}</h2>
                  <PaymentMethodSelector console :methods="subMethodOptions" :selected="selectedMethod" @select="selectedMethod = $event" />
                </section>
              </div>

              <aside class="console-summary" :aria-label="t('payment.console.summary')">
                <h2 class="console-summary__title">{{ t('payment.console.summary') }}</h2>
                <dl class="console-summary__rows font-mono">
                  <div><dt>{{ t('payment.wallet.account') }}</dt><dd class="font-mono">{{ user?.email || '—' }}</dd></div>
                  <div><dt>{{ t('payment.wallet.plan') }}</dt><dd>{{ selectedPlan.name }}</dd></div>
                  <div><dt>{{ t('payment.wallet.planPrice') }}</dt><dd class="font-mono">{{ formatWalletUSD(selectedPlan.price) }}</dd></div>
                  <div><dt>{{ t('payment.wallet.deduction') }}</dt><dd class="font-mono" data-testid="wallet-deduction">{{ formatWalletUSD(-subscriptionQuote.balanceAmount) }}</dd></div>
                  <div v-if="subscriptionQuote.gatewayFee > 0">
                    <dt>{{ t('payment.fee') }}</dt><dd class="font-mono">{{ formatSelectedPaymentAmount(subscriptionQuote.gatewayFee) }}</dd>
                  </div>
                  <div class="console-summary__rule"><dt>{{ t('payment.console.colMethod') }}</dt><dd>{{ subscriptionMethodLabel }}</dd></div>
                </dl>
                <p class="console-summary__label">{{ t('payment.wallet.remainingOnline') }}</p>
                <p class="console-summary__total font-mono" data-testid="subscription-online-amount">
                  {{ subscriptionQuote.walletOnly ? formatWalletUSD(0) : subscriptionQuote.available ? formatSelectedPaymentAmount(subscriptionQuote.gatewayAmount) : '—' }}
                </p>
                <p v-if="subscriptionQuote.walletOnly" class="console-summary__note">
                  {{ t('payment.wallet.balanceAfter', { amount: formatWalletUSD(walletTotalBalance - subscriptionQuote.balanceAmount) }) }}
                </p>
                <div class="console-subscribe-paybar">
                  <button type="button" class="console-summary__pay" :disabled="!canSubmitSubscription || submitting" @click="confirmSubscribe">
                    <span v-if="submitting">{{ t('common.processing') }}</span>
                    <span v-else-if="subscriptionQuote.walletOnly">{{ t('payment.wallet.confirmBalance', { amount: formatWalletUSD(subscriptionQuote.balanceAmount) }) }}</span>
                    <span v-else-if="subscriptionQuote.available">{{ t('payment.wallet.createOnlineOrder', { amount: formatSelectedPaymentAmount(subscriptionQuote.gatewayAmount) }) }}</span>
                    <span v-else>{{ t('payment.wallet.checkoutUnavailable') }}</span>
                  </button>
                </div>
              </aside>
            </div>
            <!-- Plan list -->
            <template v-else>
              <div v-if="checkout.plans.length === 0" class="card py-16 text-center">
                <Icon name="gift" size="xl" class="mx-auto mb-3 text-gray-300 dark:text-dark-600" />
                <p class="text-gray-500 dark:text-gray-400">{{ t('payment.noPlans') }}</p>
              </div>
              <div v-else :class="planGridClass">
                <SubscriptionPlanCard console v-for="plan in checkout.plans" :key="plan.id" :plan="plan" :active-subscriptions="activeSubscriptions" @select="selectPlan" />
              </div>
              <!-- Active subscriptions (compact, below plan list) -->
              <div v-if="activeSubscriptions.length > 0">
                <p class="mb-2 text-xs font-medium text-gray-400 dark:text-gray-500">{{ t('payment.activeSubscription') }}</p>
                <div class="space-y-2">
                  <div v-for="sub in activeSubscriptions" :key="sub.id"
                    class="flex items-center gap-3 rounded-xl border border-gray-200 bg-white px-4 py-2.5 dark:border-dark-700 dark:bg-dark-800"
                    data-testid="active-subscription-row">
                    <div class="min-w-0 flex-1">
                      <div class="flex items-center gap-1.5">
                        <span class="truncate text-xs font-semibold text-gray-900 dark:text-white">{{ sub.group?.name || t('payment.groupFallback', { id: sub.group_id }) }}</span>
                        <span class="shrink-0 rounded-full bg-primary-100 px-2 py-0.5 text-[10px] font-medium text-primary-800 dark:bg-dark-700 dark:text-primary-300">{{ platformLabel(sub.group?.platform || '') }}</span>
                      </div>
                      <div class="flex flex-wrap gap-x-3 text-[11px] text-gray-400 dark:text-gray-500">
                        <span>{{ t('payment.planCard.rate') }}: ×{{ sub.group?.rate_multiplier ?? 1 }}</span>
                        <span v-if="subscriptionHasPeakRate(sub)">{{ t('payment.planCard.peakRate') }}: {{ subscriptionPeakRateLabel(sub) }}</span>
                        <span v-if="sub.group?.daily_limit_usd == null && sub.group?.weekly_limit_usd == null && sub.group?.monthly_limit_usd == null">{{ t('payment.planCard.quota') }}: {{ t('payment.planCard.unlimited') }}</span>
                        <span v-if="sub.expires_at">{{ t('userSubscriptions.daysRemaining', { days: getDaysRemaining(sub.expires_at) }) }}</span>
                        <span v-else>{{ t('userSubscriptions.noExpiration') }}</span>
                      </div>
                    </div>
                    <span class="badge badge-success shrink-0 text-[10px]">{{ t('userSubscriptions.status.active') }}</span>
                  </div>
                </div>
              </div>
            </template>
          </template>
        </template>
        <section
          v-if="tabs.length > 0 && paymentPhase === 'select' && !selectedPlan && recentOrders.length > 0"
          class="console-orders console-data-page"
          data-testid="recent-orders"
        >
          <header class="console-orders__head">
            <h2>{{ t('payment.console.recentOrders') }}</h2>
            <router-link to="/orders" class="console-link">{{ t('payment.console.viewAll') }} <span aria-hidden="true">→</span></router-link>
          </header>
          <ConsoleRecordList :data="recentOrders" :loading="false" :label="t('payment.console.recentOrders')" class="console-orders__list">
            <template #summary="{ row }">
              <span class="console-mobile-record-title">
                <strong class="font-mono" data-testid="order-no">{{ row.out_trade_no }}</strong>
                <span class="font-mono console-orders__amount">{{ formatOrderPaymentAmount(row.pay_amount, row.currency) }}<small v-if="walletAmountLine(row)" class="console-orders-sub">{{ walletAmountLine(row) }}</small></span>
                <Icon name="chevronDown" size="sm" />
              </span>
              <span class="console-mobile-record-meta">
                <span class="font-mono">{{ formatDateTimeToMinute(row.created_at) }}</span>
                <span :class="['badge', consoleOrderBadgeClass(row.status)]">{{ t('payment.status.' + row.status.toLowerCase(), row.status) }}</span>
              </span>
            </template>
            <template #detail="{ row }">
              <dl class="console-mobile-fields" data-testid="order-mobile-fields">
                <div>
                  <dt>{{ t('payment.console.colOrderNo') }}</dt>
                  <dd class="console-mobile-copy">
                    <code>{{ row.out_trade_no }}</code>
                    <button type="button" class="console-inline-action" :aria-label="`${t('common.copy')} ${row.out_trade_no}`" data-testid="copy-order-no" @click="copyOrderNo(row.out_trade_no)">
                      <Icon :name="copiedOrderNo === row.out_trade_no ? 'check' : 'copy'" size="xs" />
                      <span>{{ copiedOrderNo === row.out_trade_no ? t('common.copied') : t('common.copy') }}</span>
                    </button>
                  </dd>
                </div>
                <div><dt>{{ t('payment.console.colType') }}</dt><dd>{{ row.order_type === 'subscription' ? t('payment.console.typeSubscription') : t('payment.console.typeBalance') }}</dd></div>
                <div><dt>{{ t('payment.console.colMethod') }}</dt><dd>{{ walletMethodLabel(row) }}</dd></div>
              </dl>
            </template>
            <div class="console-orders__scroll">
              <table>
                <thead>
                  <tr>
                    <th>{{ t('payment.console.colOrderNo') }}</th>
                    <th>{{ t('payment.console.colType') }}</th>
                    <th>{{ t('payment.console.colAmount') }}</th>
                    <th>{{ t('payment.console.colMethod') }}</th>
                    <th>{{ t('payment.console.colStatus') }}</th>
                    <th>{{ t('payment.console.colCreated') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="order in recentOrders" :key="order.id">
                    <td class="font-mono">{{ order.out_trade_no }}</td>
                    <td>{{ order.order_type === 'subscription' ? t('payment.console.typeSubscription') : t('payment.console.typeBalance') }}</td>
                    <td class="font-mono console-orders__amount">
                      {{ formatOrderPaymentAmount(order.pay_amount, order.currency) }}
                      <small v-if="walletAmountLine(order)" class="console-orders-sub">{{ walletAmountLine(order) }}</small>
                    </td>
                    <td>{{ walletMethodLabel(order) }}</td>
                    <td><span :class="['badge', consoleOrderBadgeClass(order.status)]">{{ t('payment.status.' + order.status.toLowerCase(), order.status) }}</span></td>
                    <td class="font-mono">{{ formatDateTimeToMinute(order.created_at) }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </ConsoleRecordList>
        </section>
        <div v-if="(checkout.help_text || checkout.help_image_url) && paymentPhase === 'select' && !selectedPlan" class="card p-4">
          <div class="flex flex-col items-center gap-3">
            <img v-if="checkout.help_image_url" :src="checkout.help_image_url" alt=""
              class="h-40 max-w-full cursor-pointer rounded-lg object-contain transition-opacity hover:opacity-80"
              @click="previewImage = checkout.help_image_url" />
            <div v-if="checkout.help_text" class="markdown-body w-full overflow-x-auto break-words" v-html="renderedHelpText"></div>
          </div>
        </div>
      </template>
    </div>
    <!-- Renewal Plan Selection Modal -->
    <Teleport to="body">
      <Transition name="modal">
        <div v-if="showRenewalModal" class="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4" @click.self="closeRenewalModal">
          <div class="relative flex max-h-full w-full max-w-lg flex-col rounded-2xl border border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-900">
            <!-- Close button -->
            <button class="absolute right-4 top-4 rounded-lg p-1 text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-dark-700 dark:hover:text-gray-200" @click="closeRenewalModal">
              <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
            </button>
            <h3 class="mb-4 shrink-0 text-lg font-semibold text-gray-900 dark:text-white">{{ t('payment.selectPlan') }}</h3>
            <div class="min-h-0 space-y-4 overflow-y-auto">
              <SubscriptionPlanCard console v-for="plan in renewalPlans" :key="plan.id" :plan="plan" :active-subscriptions="activeSubscriptions" @select="selectPlanFromModal" />
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
    <!-- Image Preview Overlay -->
    <Teleport to="body">
      <Transition name="modal">
        <div v-if="previewImage" class="fixed inset-0 z-[60] flex items-center justify-center bg-black/70 backdrop-blur-sm" @click="previewImage = ''">
          <img :src="previewImage" alt="" class="max-h-[85vh] max-w-[90vw] rounded-xl object-contain shadow-2xl" />
        </div>
      </Transition>
    </Teleport>
  </AppLayout>
</template>

<script setup lang="ts">
import { usePaymentWalletLabels } from '@/components/payment/usePaymentWalletLabels'
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import '@/styles/announcement-markdown.css'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { usePaymentStore } from '@/stores/payment'
import { useSubscriptionStore } from '@/stores/subscriptions'
import { useAppStore } from '@/stores'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'
import { paymentAPI } from '@/api/payment'
import { extractApiErrorMessage, extractI18nErrorMessage } from '@/utils/apiError'
import { isMobileDevice } from '@/utils/device'
import { hasPeakRate, formatPeakRateWindow, serverTimezoneLabel, type PeakRateFields } from '@/utils/peak-rate'
import type { SubscriptionPlan, CheckoutInfoResponse, CreateOrderResult, OrderType } from '@/types/payment'
import { formatBalanceRechargeMultiplier, formatRechargeBonusNumber, normalizeRechargeBonusMode, normalizeRechargeBonusTiers, quoteRechargeBonus } from '@/utils/rechargeBonus'
import AppLayout from '@/components/layout/AppLayout.vue'
import AmountInput from '@/components/payment/AmountInput.vue'
import PaymentMethodSelector from '@/components/payment/PaymentMethodSelector.vue'
import { METHOD_ORDER, getPaymentPopupFeatures } from '@/components/payment/providerConfig'
import {
  PAYMENT_RECOVERY_STORAGE_KEY,
  buildCreateOrderPayload,
  clearPaymentRecoverySnapshot,
  decidePaymentLaunch,
  getVisibleMethods,
  normalizeVisibleMethod,
  readPaymentRecoverySnapshot,
  type PaymentRecoverySnapshot,
  writePaymentRecoverySnapshot,
} from '@/components/payment/paymentFlow'
import { platformBadgeClass, platformLabel } from '@/utils/platformColors'
import SubscriptionPlanCard from '@/components/payment/SubscriptionPlanCard.vue'
import PaymentStatusPanel from '@/components/payment/PaymentStatusPanel.vue'
import Icon from '@/components/icons/Icon.vue'
import { DEFAULT_PAYMENT_CURRENCY, currencyFractionDigits, formatOrderPaymentAmount, formatPaymentAmount, normalizePaymentCurrency } from '@/components/payment/currency'
import { consoleOrderBadgeClass } from '@/components/payment/consoleOrderStatus'
import { formatDateTimeToMinute } from '@/utils/format'
import type { PaymentOrder } from '@/types/payment'
import '@/styles/console-data-pages.css'
import '@/styles/console-purchase-pages.css'
import ConsoleRecordList from '@/components/user/ConsoleRecordList.vue'
import { useClipboard } from '@/composables/useClipboard'
import { planValiditySuffix as validitySuffixOf } from '@/components/payment/validity'
import type { PaymentMethodOption } from '@/components/payment/PaymentMethodSelector.vue'
import { buildPaymentErrorToastMessage, describePaymentScenarioError } from './paymentUx'
import { quoteSubscriptionWallet } from './subscriptionWalletQuote'
import { hasWechatResumeQuery, parseWechatResumeRoute, stripWechatResumeQuery } from './paymentWechatResume'

const i18n = useI18n()
const { t } = i18n
const { walletMethodLabel, walletAmountLine } = usePaymentWalletLabels()
const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const paymentStore = usePaymentStore()
const subscriptionStore = useSubscriptionStore()
const appStore = useAppStore()

const user = computed(() => authStore.user)
const activeSubscriptions = computed(() => subscriptionStore.activeSubscriptions)

function getDaysRemaining(expiresAt: string): number {
  const diff = new Date(expiresAt).getTime() - Date.now()
  return Math.max(0, Math.ceil(diff / (1000 * 60 * 60 * 24)))
}

function subscriptionHasPeakRate(sub: { group?: PeakRateFields | null }): boolean {
  return hasPeakRate(sub.group)
}

function subscriptionPeakRateLabel(sub: { group?: PeakRateFields | null }): string {
  return formatPeakRateWindow(sub.group, serverTimezoneLabel(appStore.cachedPublicSettings?.server_utc_offset))
}

const loading = ref(true)
const submitting = ref(false)
const errorMessage = ref('')
const errorHintMessage = ref('')
const activeTab = ref<'recharge' | 'subscription'>('recharge')
const amount = ref<number | null>(null)
const selectedMethod = ref('')
const selectedPlan = ref<SubscriptionPlan | null>(null)
const useBalance = ref(false)
const subscriptionCheckoutKey = ref('')
const previewImage = ref('')

function nextSubscriptionCheckoutKey(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `subw_${crypto.randomUUID()}`
  }
  return `subw_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 12)}`
}

const paymentPhase = ref<'select' | 'paying'>('select')

interface CreateOrderOptions {
  openid?: string
  wechatResumeToken?: string
  paymentType?: string
  isResume?: boolean
  mobileQrFallbackAttempted?: boolean
  useBalance?: boolean
  expectedQuote?: { balance_amount: number; pay_amount: number; currency: string }
  idempotencyKey?: string
}

interface WeixinJSBridgeLike {
  invoke(
    action: string,
    payload: Record<string, unknown>,
    callback: (result: Record<string, unknown>) => void,
  ): void
}

function emptyPaymentState(): PaymentRecoverySnapshot {
  return {
    orderId: 0,
    amount: 0,
    qrCode: '',
    expiresAt: '',
    paymentType: '',
    payUrl: '',
    outTradeNo: '',
    clientSecret: '',
    intentId: '',
    currency: '',
    countryCode: '',
    paymentEnv: '',
    payAmount: 0,
    orderType: '',
    paymentMode: '',
    resumeToken: '',
    alipayMobilePrecreateDeepLink: false,
    createdAt: 0,
  }
}

function getWeixinJSBridge(): WeixinJSBridgeLike | undefined {
  return (window as Window & { WeixinJSBridge?: WeixinJSBridgeLike }).WeixinJSBridge
}

function waitForWeixinJSBridge(timeoutMs = 4000): Promise<WeixinJSBridgeLike | null> {
  const existing = getWeixinJSBridge()
  if (existing) return Promise.resolve(existing)

  return new Promise((resolve) => {
    let settled = false
    const finish = (bridge: WeixinJSBridgeLike | null) => {
      if (settled) return
      settled = true
      document.removeEventListener('WeixinJSBridgeReady', handleReady)
      document.removeEventListener('onWeixinJSBridgeReady', handleReady)
      window.clearTimeout(timer)
      resolve(bridge)
    }
    const handleReady = () => finish(getWeixinJSBridge() ?? null)
    const timer = window.setTimeout(() => finish(getWeixinJSBridge() ?? null), timeoutMs)
    document.addEventListener('WeixinJSBridgeReady', handleReady, false)
    document.addEventListener('onWeixinJSBridgeReady', handleReady, false)
  })
}

async function invokeWechatJsapiPayment(payload: Record<string, unknown>): Promise<Record<string, unknown>> {
  const bridge = await waitForWeixinJSBridge()
  if (!bridge) {
    throw new Error('WECHAT_JSAPI_UNAVAILABLE')
  }
  return new Promise((resolve) => {
    bridge.invoke('getBrandWCPayRequest', payload, (result) => resolve(result || {}))
  })
}

const paymentState = ref<PaymentRecoverySnapshot>(emptyPaymentState())

function persistRecoverySnapshot(snapshot: PaymentRecoverySnapshot) {
  if (typeof window === 'undefined' || !snapshot.orderId) return
  writePaymentRecoverySnapshot(window.localStorage, snapshot, PAYMENT_RECOVERY_STORAGE_KEY)
}

function removeRecoverySnapshot() {
  if (typeof window === 'undefined') return
  clearPaymentRecoverySnapshot(window.localStorage, PAYMENT_RECOVERY_STORAGE_KEY)
}

function resetPayment() {
  paymentPhase.value = 'select'
  paymentState.value = emptyPaymentState()
  removeRecoverySnapshot()
}

async function redirectToPaymentResult(state: PaymentRecoverySnapshot): Promise<void> {
  const query: Record<string, string | undefined> = {}
  if (state.orderId > 0) {
    query.order_id = String(state.orderId)
  }
  if (state.outTradeNo) {
    query.out_trade_no = state.outTradeNo
  }
  if (state.resumeToken) {
    query.resume_token = state.resumeToken
  }
  await router.push({
    path: '/payment/result',
    query,
  })
}

function buildWechatOAuthAuthorizeUrl(
  authorizeUrl: string,
  context: { paymentType: string; orderType: OrderType; planId?: number; orderAmount: number },
): string {
  const normalizedUrl = authorizeUrl.trim()
  if (!normalizedUrl || typeof window === 'undefined') {
    return normalizedUrl
  }

  try {
    const targetUrl = new URL(normalizedUrl, window.location.origin)
    const redirectPath = targetUrl.searchParams.get('redirect') || '/purchase'
    const redirectUrl = new URL(redirectPath, window.location.origin)
    const paymentType = normalizeVisibleMethod(context.paymentType) || context.paymentType.trim() || 'wxpay'

    redirectUrl.searchParams.set('payment_type', paymentType)
    redirectUrl.searchParams.set('order_type', context.orderType)

    if (context.planId) {
      redirectUrl.searchParams.set('plan_id', String(context.planId))
    } else {
      redirectUrl.searchParams.delete('plan_id')
    }

    if (context.orderAmount > 0) {
      redirectUrl.searchParams.set('amount', String(context.orderAmount))
    } else {
      redirectUrl.searchParams.delete('amount')
    }

    targetUrl.searchParams.set('redirect', `${redirectUrl.pathname}${redirectUrl.search}`)
    return targetUrl.toString()
  } catch {
    return normalizedUrl
  }
}

async function refreshCheckoutWallet() {
  try {
    checkout.value = (await paymentAPI.getCheckoutInfo()).data
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  }
}

function onPaymentDone() {
  const wasSubscription = paymentState.value.orderType === 'subscription'
  resetPayment()
  selectedPlan.value = null
  if (wasSubscription) {
    void refreshCheckoutWallet()
    subscriptionStore.fetchActiveSubscriptions(true).catch(() => {})
  }
}

async function onPaymentSuccess() {
  const completedPayment = { ...paymentState.value }
  removeRecoverySnapshot()
  authStore.refreshUser()
  if (paymentState.value.orderType === 'subscription') {
    subscriptionStore.fetchActiveSubscriptions(true).catch(() => {})
  }
  await redirectToPaymentResult(completedPayment)
}

function onPaymentSettled() {
  removeRecoverySnapshot()
}

// All checkout data from single API call
const checkout = ref<CheckoutInfoResponse>({
  methods: {}, global_min: 0, global_max: 0,
  plans: [], balance_disabled: false, balance_recharge_multiplier: 1, subscription_usd_to_cny_rate: 0, recharge_fee_rate: 0, help_text: '', help_image_url: '', stripe_publishable_key: '',
  recharge_bonus_tiers: [], recharge_bonus_mode: 'bonus', recharge_bonus_notice: '',
})

const renderedHelpText = computed(() => DOMPurify.sanitize(
  marked.parse(checkout.value.help_text || '', { async: false, gfm: true, breaks: false }),
))

// 充值赠送活动文案：后台 Markdown 配置，空字符串时金额卡顶部不渲染
const renderedBonusNotice = computed(() => {
  const raw = (checkout.value.recharge_bonus_notice || '').trim()
  if (!raw) return ''
  return DOMPurify.sanitize(marked.parse(raw, { async: false, gfm: true, breaks: true }))
})

// 订阅功能开关（public settings 的 subscription_enabled，opt-out）。关闭后购买页只保留充值：
// 不再渲染「订阅」tab，只剩单个 tab 时顶部切换器也随之隐藏。
const subscriptionEnabled = computed(() => resolveFeatureFlag(appStore.cachedPublicSettings, FeatureFlags.subscription))

const tabs = computed(() => {
  const result: { key: 'recharge' | 'subscription'; label: string }[] = []
  if (checkout.value.payment_enabled !== false && !checkout.value.balance_disabled) result.push({ key: 'recharge', label: t('payment.tabTopUp') })
  if (subscriptionEnabled.value) result.push({ key: 'subscription', label: t('payment.tabSubscribe') })
  return result
})

// tab 列表随 checkout（balance_disabled）与订阅开关变化。当前 tab 不在列表里时收敛到第一个可用 tab，
// 两个方向都覆盖：关闭订阅 → 回到充值；仅订阅站点重新打开订阅 → 进入订阅。列表为空时模板展示不可用提示。
watch(tabs, (available) => {
  if (available.some((tab) => tab.key === activeTab.value)) return
  const leavingSubscription = activeTab.value === 'subscription'
  activeTab.value = available[0]?.key ?? 'recharge'
  if (leavingSubscription) selectedPlan.value = null
})

const visibleMethods = computed(() => checkout.value.payment_enabled === false ? {} : getVisibleMethods(checkout.value.methods))
const enabledMethods = computed(() => Object.keys(visibleMethods.value))
const validAmount = computed(() => amount.value ?? 0)
const balanceRechargeMultiplier = computed(() => {
  const multiplier = checkout.value.balance_recharge_multiplier
  return Number.isFinite(multiplier) && multiplier > 0 ? multiplier : 1
})
// 订阅 CNY 换算汇率（1 USD = X CNY）。0 = 未配置，订阅保持 price 直付（与后端 opt-in 条件严格镜像）。
const subscriptionUsdToCnyRate = computed(() => {
  const rate = checkout.value.subscription_usd_to_cny_rate
  return Number.isFinite(rate) && rate > 0 ? rate : 0
})
const rechargeBonusTiers = computed(() => normalizeRechargeBonusTiers(checkout.value.recharge_bonus_tiers))
const rechargeBonusMode = computed(() => normalizeRechargeBonusMode(checkout.value.recharge_bonus_mode))

// Adaptive grid: center single card, 2-col for 2 plans, 3-col for 3+
const planGridClass = computed(() => {
  const n = checkout.value.plans.length
  if (n <= 2) return 'grid grid-cols-1 gap-5 sm:grid-cols-2'
  return 'grid grid-cols-1 gap-5 sm:grid-cols-2 lg:grid-cols-3'
})

// Check if an amount fits a method's [min, max]. 0 = no limit.
function amountFitsMethod(amt: number, methodType: string): boolean {
  if (amt <= 0) return true
  const ml = visibleMethods.value[methodType]
  if (!ml) return false
  if (ml.single_min > 0 && amt < ml.single_min) return false
  if (ml.single_max > 0 && amt > ml.single_max) return false
  return true
}

// Visible methods decide the amount range shown to users.
const globalMinAmount = computed(() => {
  const limits = Object.values(visibleMethods.value)
  if (limits.length === 0) return 0
  if (limits.some(limit => limit.single_min <= 0)) return 0
  return Math.min(...limits.map(limit => limit.single_min))
})
const globalMaxAmount = computed(() => {
  const limits = Object.values(visibleMethods.value)
  if (limits.length === 0) return 0
  if (limits.some(limit => limit.single_max <= 0)) return 0
  return Math.max(...limits.map(limit => limit.single_max))
})

// Selected method's limits (for validation and error messages)
const selectedLimit = computed(() => visibleMethods.value[selectedMethod.value])
const selectedCurrency = computed(() => normalizePaymentCurrency(selectedLimit.value?.currency))
const localeCode = computed(() => {
  const raw = i18n.locale as unknown
  if (typeof raw === 'string') return raw
  if (raw && typeof raw === 'object' && 'value' in raw) {
    return String((raw as { value?: string }).value || '')
  }
  return undefined
})

function formatSelectedPaymentAmount(value: number): string {
  return formatPaymentAmount(value, selectedCurrency.value, localeCode.value)
}

function roundPaymentAmount(value: number, currency: string): number {
  if (!Number.isFinite(value)) return 0
  const factor = 10 ** currencyFractionDigits(currency)
  return Math.round(value * factor) / factor
}

function formatWalletUSD(value: number): string {
  return (value < 0 ? '-$' : '$') + Math.abs(value).toFixed(2)
}

// 充值优惠：阈值按输入金额命中；赠金模式按到账基数（输入 × 倍率）加赠送，折扣模式按百分比减实付。
// 与后端 quoteRechargeBonus 一致；渠道限额、手续费、实付都按折后基数（payBaseAmount）计算，提交仍发送输入金额。
const bonusQuote = computed(() => quoteRechargeBonus(rechargeBonusTiers.value, validAmount.value, {
  multiplier: balanceRechargeMultiplier.value,
  mode: rechargeBonusMode.value,
  currencyDigits: currencyFractionDigits(selectedCurrency.value),
}))
const payBaseAmount = computed(() => bonusQuote.value.payBase)
const discountAmount = computed(() => roundPaymentAmount(validAmount.value - payBaseAmount.value, selectedCurrency.value))
const creditedAmount = computed(() => bonusQuote.value.credited)
const showBonusRow = computed(() => bonusQuote.value.mode !== 'discount' && bonusQuote.value.bonus > 0)
const showCreditedBalance = computed(() => balanceRechargeMultiplier.value !== 1 || bonusQuote.value.percent > 0)

const methodOptions = computed<PaymentMethodOption[]>(() =>
  enabledMethods.value.map((type) => {
    const ml = visibleMethods.value[type]
    return {
      type,
      display_name: ml?.display_name,
      fee_rate: ml?.fee_rate ?? 0,
      available: ml?.available !== false && amountFitsMethod(payBaseAmount.value, type),
    }
  })
)

const feeRate = computed(() => checkout.value?.recharge_fee_rate ?? 0)
const feeAmount = computed(() =>
  feeRate.value > 0 && payBaseAmount.value > 0
    ? Math.ceil(((payBaseAmount.value * feeRate.value) / 100) * 100) / 100
    : 0
)
const totalAmount = computed(() =>
  feeRate.value > 0 && payBaseAmount.value > 0
    ? Math.round((payBaseAmount.value + feeAmount.value) * 100) / 100
    : payBaseAmount.value
)
const currentBalance = computed(() => user.value?.balance ?? 0)
const balanceAfter = computed(() => currentBalance.value + (validAmount.value > 0 ? creditedAmount.value : 0))
const selectedMethodLabel = computed(() => {
  const type = selectedMethod.value
  if (!type) return '—'
  return visibleMethods.value[type]?.display_name || t(`payment.methods.${type}`, type)
})

const { copyToClipboard } = useClipboard()
const copiedOrderNo = ref<string | null>(null)
let copiedOrderTimer: number | undefined
async function copyOrderNo(orderNo: string) {
  if (!(await copyToClipboard(orderNo, t('common.copied')))) return
  copiedOrderNo.value = orderNo
  window.clearTimeout(copiedOrderTimer)
  copiedOrderTimer = window.setTimeout(() => { copiedOrderNo.value = null }, 1800)
}

// 最近订单：只读展示，失败时静默隐藏，不影响下单
const recentOrders = ref<PaymentOrder[]>([])
async function loadRecentOrders() {
  try {
    const res = await paymentAPI.getMyOrders({ page: 1, page_size: 5 })
    recentOrders.value = res.data?.items ?? []
  } catch {
    recentOrders.value = []
  }
}
const showActualPay = computed(() => feeRate.value > 0 || discountAmount.value > 0)

const amountError = computed(() => {
  if (validAmount.value <= 0) return ''
  // No method can handle this amount
  if (!enabledMethods.value.some((m) => amountFitsMethod(payBaseAmount.value, m))) {
    return t('payment.amountNoMethod')
  }
  // Selected method can't handle this amount (but others can)
  const ml = selectedLimit.value
  if (ml) {
    if (ml.single_min > 0 && payBaseAmount.value < ml.single_min) return t('payment.amountTooLow', { min: formatSelectedPaymentAmount(ml.single_min) })
    if (ml.single_max > 0 && payBaseAmount.value > ml.single_max) return t('payment.amountTooHigh', { max: formatSelectedPaymentAmount(ml.single_max) })
  }
  return ''
})

const canSubmit = computed(() =>
  validAmount.value > 0
    && amountFitsMethod(payBaseAmount.value, selectedMethod.value)
    && selectedLimit.value?.available !== false
)

const deductibleBalance = computed(() => Math.max(0, checkout.value.deductible_balance ?? 0))
const walletTotalBalance = computed(() => checkout.value.total_balance ?? currentBalance.value)
const onlineAvailable = computed(() => enabledMethods.value.some(type => visibleMethods.value[type]?.available !== false))

watch([() => selectedPlan.value?.id, () => deductibleBalance.value > 0], ([planId, canDeduct]) => {
  useBalance.value = canDeduct
  subscriptionCheckoutKey.value = planId ? nextSubscriptionCheckoutKey() : ''
})

function quoteForMethod(type: string) {
  const method = visibleMethods.value[type]
  const currency = normalizePaymentCurrency(method?.currency)
  const input = {
    price: selectedPlan.value?.price ?? 0,
    deductibleBalance: deductibleBalance.value,
    useBalance: useBalance.value && deductibleBalance.value > 0,
    online: Boolean(method) && method.available !== false,
    minimum: method?.single_min ?? 0,
    maximum: method?.single_max,
    fractionDigits: method?.currency_fraction_digits ?? currencyFractionDigits(currency),
    feeRate: feeRate.value,
    exchangeRate: currency === DEFAULT_PAYMENT_CURRENCY ? subscriptionUsdToCnyRate.value || 1 : 1,
  }
  if (!input.online || !method?.subscription_limits?.length) return quoteSubscriptionWallet(input)
  const quotes = method.subscription_limits.map(limit => quoteSubscriptionWallet({
    ...input,
    minimum: limit.single_min,
    maximum: limit.single_max,
    dailyRemaining: limit.daily_remaining,
  }))
  return quotes.filter(quote => quote.available).sort((a, b) => b.balanceAmount - a.balanceAmount)[0] ?? quotes[0]
}

const subscriptionQuote = computed(() => quoteForMethod(selectedMethod.value))
const subscriptionMethodLabel = computed(() => {
  if (subscriptionQuote.value.walletOnly) return t('payment.methods.balance')
  if (!onlineAvailable.value) return '—'
  return subscriptionQuote.value.balanceAmount > 0
    ? t('payment.wallet.mixedMethod', { method: selectedMethodLabel.value })
    : selectedMethodLabel.value
})

const subMethodOptions = computed<PaymentMethodOption[]>(() =>
  enabledMethods.value.map(type => {
    const method = visibleMethods.value[type]
    const quote = quoteForMethod(type)
    return {
      type,
      display_name: method.display_name,
      fee_rate: method.fee_rate ?? 0,
      available: method.available !== false && quote.available,
    }
  }),
)

watch(subMethodOptions, options => {
  if (!selectedPlan.value || options.some(method => method.type === selectedMethod.value && method.available)) return
  const available = options.find(method => method.available)
  if (available) selectedMethod.value = available.type
})

const canSubmitSubscription = computed(() => !!selectedPlan.value &&
  (subscriptionQuote.value.walletOnly ||
    subMethodOptions.value.some(method => method.type === selectedMethod.value && method.available)))

// Auto-switch to first available method when current selection can't handle the amount
watch(() => [payBaseAmount.value, selectedMethod.value] as const, ([amt, method]) => {
  if (selectedPlan.value || amt <= 0 || amountFitsMethod(amt, method)) return
  const available = enabledMethods.value.find((m) => amountFitsMethod(amt, m))
  if (available) selectedMethod.value = available
})

const planBadgeClass = computed(() => platformBadgeClass(selectedPlan.value?.group_platform || ''))

// Renewal modal state
const showRenewalModal = ref(false)
const renewGroupId = ref<number | null>(null)
const renewalPlans = computed(() => {
  if (renewGroupId.value == null) return []
  return checkout.value.plans.filter(p => p.group_id === renewGroupId.value)
})

const planValiditySuffix = computed(() => {
  if (!selectedPlan.value) return ''
  return validitySuffixOf(selectedPlan.value, t)
})

function planHasPeakRate(plan: SubscriptionPlan): boolean {
  return hasPeakRate(plan)
}

function planPeakRateLabel(plan: SubscriptionPlan): string {
  return formatPeakRateWindow(plan, serverTimezoneLabel(appStore.cachedPublicSettings?.server_utc_offset))
}

function selectPlan(plan: SubscriptionPlan) {
  selectedPlan.value = plan
  errorMessage.value = ''
}

function selectPlanFromModal(plan: SubscriptionPlan) {
  showRenewalModal.value = false
  renewGroupId.value = null
  selectedPlan.value = plan
  errorMessage.value = ''
}

function closeRenewalModal() {
  showRenewalModal.value = false
  renewGroupId.value = null
}

async function handleSubmitRecharge() {
  if (!canSubmit.value || submitting.value) return
  await createOrder(validAmount.value, 'balance')
}

async function confirmSubscribe() {
  if (!selectedPlan.value || !canSubmitSubscription.value || submitting.value) return
  let idempotencyKey: string | undefined
  if (subscriptionQuote.value.walletOnly) {
    if (!subscriptionCheckoutKey.value) {
      subscriptionCheckoutKey.value = nextSubscriptionCheckoutKey()
    }
    idempotencyKey = subscriptionCheckoutKey.value
  }
  await createOrder(selectedPlan.value.price, 'subscription', selectedPlan.value.id, {
    paymentType: subscriptionQuote.value.walletOnly ? 'balance' : selectedMethod.value,
    useBalance: useBalance.value && deductibleBalance.value > 0,
    expectedQuote: {
      balance_amount: subscriptionQuote.value.balanceAmount,
      pay_amount: subscriptionQuote.value.gatewayAmount,
      currency: subscriptionQuote.value.walletOnly ? 'USD' : selectedCurrency.value,
    },
    idempotencyKey,
  })
}

async function createOrder(orderAmount: number, orderType: OrderType, planId?: number, options: CreateOrderOptions = {}) {
  submitting.value = true
  errorMessage.value = ''
  errorHintMessage.value = ''
  const requestType = normalizeVisibleMethod(options.paymentType || selectedMethod.value) || options.paymentType || selectedMethod.value
  try {
    const payload = buildCreateOrderPayload({
      amount: orderAmount,
      paymentType: requestType,
      orderType,
      planId,
      useBalance: options.useBalance,
      origin: typeof window !== 'undefined' ? window.location.origin : '',
      isMobile: isMobileDevice(),
      isWechatBrowser: typeof window !== 'undefined' && /MicroMessenger/i.test(window.navigator.userAgent),
      forceQRCode: !!(checkout.value.alipay_force_qrcode && normalizeVisibleMethod(requestType) === 'alipay'),
      mobilePrecreateDeepLink: checkout.value.alipay_mobile_precreate_deep_link === true,
    })
    if (options.expectedQuote) {
      payload.expected_quote = options.expectedQuote
    }
    if (options.idempotencyKey) {
      payload.idempotency_key = options.idempotencyKey
    }
    if (options.openid) {
      payload.openid = options.openid
    }
    if (options.wechatResumeToken) {
      payload.wechat_resume_token = options.wechatResumeToken
    }

    const result = await paymentStore.createOrder(payload) as CreateOrderResult & { resume_token?: string }
    const openWindow = (url: string) => {
      const win = window.open(url, 'paymentPopup', getPaymentPopupFeatures())
      if (!win || win.closed) {
        window.location.href = url
      }
    }
    const visibleMethod = result.payment_type || normalizeVisibleMethod(requestType) || requestType
    // When user clicks the dedicated Stripe button, leave method blank so the
    // landing page renders Stripe's full Payment Element (card/link/alipay/wxpay).
    const stripeMethod = visibleMethod === 'stripe'
      ? ''
      : visibleMethod === 'wxpay' ? 'wechat_pay' : 'alipay'
    const stripeRouteUrl = result.client_secret && visibleMethod !== 'airwallex'
      ? router.resolve({
        path: '/payment/stripe',
        query: {
          order_id: String(result.order_id),
          method: stripeMethod || undefined,
          resume_token: result.resume_token || undefined,
        },
      }).href
      : ''
    const airwallexRouteUrl = result.client_secret && result.intent_id
      ? router.resolve({
        path: '/payment/airwallex',
        query: {
          order_id: String(result.order_id),
          out_trade_no: result.out_trade_no || undefined,
          resume_token: result.resume_token || undefined,
        },
      }).href
      : ''
    const decision = decidePaymentLaunch(result, {
      visibleMethod,
      orderType,
      isMobile: isMobileDevice(),
      isWechatBrowser: typeof window !== 'undefined' && /MicroMessenger/i.test(window.navigator.userAgent),
      forceQRCode: !!(checkout.value.alipay_force_qrcode && visibleMethod === 'alipay'),
      mobilePrecreateDeepLink: checkout.value.alipay_mobile_precreate_deep_link === true,
      stripePopupUrl: stripeRouteUrl,
      stripeRouteUrl,
      airwallexRouteUrl,
    })

    if (decision.kind === 'wechat_oauth' && decision.oauth?.authorize_url) {
      window.location.href = buildWechatOAuthAuthorizeUrl(decision.oauth.authorize_url, {
        paymentType: visibleMethod,
        orderType,
        planId,
        orderAmount,
      })
      return
    }

    if (decision.kind === 'completed') {
      subscriptionCheckoutKey.value = ''
      paymentState.value = decision.paymentState
      await onPaymentSuccess()
      return
    }

    if (decision.kind === 'unhandled') {
      applyScenarioError({ reason: 'UNHANDLED_PAYMENT_SCENARIO' }, visibleMethod)
      return
    }

    paymentState.value = decision.paymentState
    paymentPhase.value = 'paying'
    persistRecoverySnapshot(decision.recovery)

    if (decision.kind === 'stripe_popup') {
      openWindow(decision.paymentState.payUrl)
      return
    }
    if (decision.kind === 'stripe_route') {
      window.location.href = decision.paymentState.payUrl
      return
    }
    if (decision.kind === 'airwallex_route') {
      window.location.href = decision.paymentState.payUrl
      return
    }
    if (decision.kind === 'wechat_jsapi' && decision.jsapi) {
      try {
        const jsapiResult = await invokeWechatJsapiPayment(decision.jsapi as Record<string, unknown>)
        const errMsg = String(jsapiResult.err_msg || '').toLowerCase()
        if (errMsg.includes('cancel')) {
          appStore.showInfo(t('payment.qr.cancelled'))
          if ((result.balance_amount ?? 0) > 0) return
          resetPayment()
        } else if (errMsg && !errMsg.includes('ok')) {
          if ((result.balance_amount ?? 0) > 0) {
            applyScenarioError({ reason: 'WECHAT_JSAPI_FAILED', message: errMsg }, visibleMethod)
            return
          }
          resetPayment()
          const fallbackApplied = await attemptMobileQrFallback(
            { reason: 'WECHAT_JSAPI_FAILED', message: errMsg },
            {
              orderAmount,
              orderType,
              planId,
              paymentType: visibleMethod,
              attempted: options.mobileQrFallbackAttempted === true,
            },
          )
          if (!fallbackApplied) {
            applyScenarioError({ reason: 'WECHAT_JSAPI_FAILED', message: errMsg }, visibleMethod)
          }
        } else {
          const resultState = { ...decision.paymentState }
          resetPayment()
          await redirectToPaymentResult(resultState)
        }
      } catch (err: unknown) {
        if ((result.balance_amount ?? 0) > 0) {
          applyScenarioError(err, visibleMethod)
          return
        }
        resetPayment()
        const fallbackApplied = await attemptMobileQrFallback(err, {
          orderAmount,
          orderType,
          planId,
          paymentType: visibleMethod,
          attempted: options.mobileQrFallbackAttempted === true,
        })
        if (!fallbackApplied) {
          throw err
        }
      }
      return
    }
    if (decision.kind === 'redirect_waiting' && decision.paymentState.payUrl) {
      if (isMobileDevice()) {
        window.location.href = decision.paymentState.payUrl
        return
      }
      openWindow(decision.paymentState.payUrl)
    }
  } catch (err: unknown) {
    const apiErr = err as Record<string, unknown>
    if (apiErr.reason === 'TOO_MANY_PENDING') {
      const metadata = apiErr.metadata as Record<string, unknown> | undefined
      errorMessage.value = t('payment.errors.tooManyPending', { max: metadata?.max || '' })
      errorHintMessage.value = ''
    } else if (apiErr.reason === 'CANCEL_RATE_LIMITED') {
      errorMessage.value = t('payment.errors.cancelRateLimited')
      errorHintMessage.value = ''
    } else if (apiErr.reason === 'RECHARGED_BALANCE_NOT_ENOUGH' || apiErr.reason === 'WALLET_QUOTE_CHANGED') {
      errorMessage.value = t('payment.wallet.balanceChanged')
      void refreshCheckoutWallet()
    } else if (apiErr.reason === 'WECHAT_CHECKOUT_CONTEXT_CHANGED') {
      errorMessage.value = t('payment.wallet.wechatContextChanged')
      void refreshCheckoutWallet()
    } else if (apiErr.reason === 'WECHAT_CHECKOUT_ALREADY_CREATED') {
      errorMessage.value = t('payment.wallet.wechatAlreadyCreated')
      void refreshCheckoutWallet()
    } else if (orderType === 'subscription' && apiErr.reason === 'NO_AVAILABLE_INSTANCE') {
      errorMessage.value = t('payment.wallet.checkoutUnavailable')
      void refreshCheckoutWallet()
    } else if (!options.useBalance && (!options.wechatResumeToken || orderType === 'balance') && await attemptMobileQrFallback(err, {
      orderAmount,
      orderType,
      planId,
      paymentType: requestType,
      attempted: options.mobileQrFallbackAttempted === true,
    })) {
      return
    } else {
      const handled = applyScenarioError(
        err,
        normalizeVisibleMethod(options.paymentType || selectedMethod.value) || selectedMethod.value,
      )
      if (!handled) {
        errorMessage.value = extractI18nErrorMessage(err, t, 'payment.errors', extractApiErrorMessage(err, t('payment.result.failed')))
        errorHintMessage.value = ''
      }
      if (handled) {
        return
      }
    }
    appStore.showError(buildPaymentErrorToastMessage(errorMessage.value, errorHintMessage.value))
  } finally {
    submitting.value = false
  }
}

interface MobileQrFallbackContext {
  orderAmount: number
  orderType: OrderType
  planId?: number
  paymentType: string
  attempted: boolean
}

function shouldFallbackToDesktopQr(err: unknown, paymentMethod: string, attempted: boolean): boolean {
  if (attempted || !isMobileDevice()) {
    return false
  }

  const normalizedMethod = normalizeVisibleMethod(paymentMethod) || paymentMethod
  const reason = typeof err === 'object' && err && 'reason' in err && typeof err.reason === 'string'
    ? err.reason
    : ''
  const message = err instanceof Error
    ? err.message
    : (typeof err === 'object' && err && 'message' in err && typeof err.message === 'string'
      ? err.message
      : '')
  const normalizedMessage = message.toLowerCase()

  if (normalizedMethod === 'wxpay') {
    return reason === 'WECHAT_H5_NOT_AUTHORIZED'
      || reason === 'WECHAT_PAYMENT_MP_NOT_CONFIGURED'
      || reason === 'WECHAT_JSAPI_FAILED'
      || reason === 'PAYMENT_GATEWAY_ERROR'
      || reason === 'UNHANDLED_PAYMENT_SCENARIO'
      || normalizedMessage.includes('weixinjsbridge is unavailable')
      || normalizedMessage.includes('wechat_jsapi_unavailable')
  }

  if (normalizedMethod === 'alipay') {
    return reason === 'PAYMENT_GATEWAY_ERROR' || reason === 'UNHANDLED_PAYMENT_SCENARIO'
  }

  return false
}

async function attemptMobileQrFallback(err: unknown, context: MobileQrFallbackContext): Promise<boolean> {
  if (!shouldFallbackToDesktopQr(err, context.paymentType, context.attempted)) {
    return false
  }

  try {
    const visibleMethod = normalizeVisibleMethod(context.paymentType) || context.paymentType
    const payload = buildCreateOrderPayload({
      amount: context.orderAmount,
      paymentType: visibleMethod,
      orderType: context.orderType,
      planId: context.planId,
      origin: typeof window !== 'undefined' ? window.location.origin : '',
      isMobile: false,
      isWechatBrowser: false,
    })
    const result = await paymentStore.createOrder(payload) as CreateOrderResult & { resume_token?: string }
    const stripeMethod = visibleMethod === 'wxpay' ? 'wechat_pay' : 'alipay'
    const stripeRouteUrl = result.client_secret
      ? router.resolve({
        path: '/payment/stripe',
        query: {
          order_id: String(result.order_id),
          method: stripeMethod,
          resume_token: result.resume_token || undefined,
        },
      }).href
      : ''
    const decision = decidePaymentLaunch(result, {
      visibleMethod,
      orderType: context.orderType,
      isMobile: false,
      isWechatBrowser: false,
      stripePopupUrl: stripeRouteUrl,
      stripeRouteUrl,
    })

    if (decision.kind !== 'qr_waiting' || !decision.paymentState.qrCode) {
      return false
    }

    errorMessage.value = ''
    errorHintMessage.value = ''
    paymentState.value = decision.paymentState
    paymentPhase.value = 'paying'
    persistRecoverySnapshot(decision.recovery)
    appStore.showWarning(t('payment.errors.mobilePaymentFallbackToQr'))
    return true
  } catch {
    return false
  }
}

function applyScenarioError(err: unknown, paymentMethod: string): boolean {
  const descriptor = describePaymentScenarioError(err, {
    paymentMethod,
    isMobile: isMobileDevice(),
    isWechatBrowser: typeof window !== 'undefined' && /MicroMessenger/i.test(window.navigator.userAgent),
  })
  if (!descriptor) {
    errorMessage.value = ''
    errorHintMessage.value = ''
    return false
  }
  errorMessage.value = t(descriptor.messageKey)
  errorHintMessage.value = descriptor.hintKey ? t(descriptor.hintKey) : ''
  appStore.showError(buildPaymentErrorToastMessage(errorMessage.value, errorHintMessage.value))
  return true
}

async function resumeWechatPaymentFromQuery() {
  const resume = parseWechatResumeRoute(route.query, checkout.value.plans, validAmount.value)
  if (!resume) {
    return
  }

  selectedMethod.value = resume.paymentType
  if (resume.orderType === 'balance' && resume.orderAmount > 0) {
    amount.value = resume.orderAmount
  }
  if (resume.orderType === 'subscription' && resume.planId) {
    selectedPlan.value = checkout.value.plans.find(plan => plan.id === resume.planId) ?? null
  }

  await router.replace({ path: route.path, query: stripWechatResumeQuery(route.query) })

  if (resume.wechatResumeToken) {
    await createOrder(0, resume.orderType, resume.planId, {
      wechatResumeToken: resume.wechatResumeToken,
      paymentType: resume.paymentType,
      isResume: true,
    })
    return
  }

  if (resume.orderAmount > 0 && resume.openid) {
    await createOrder(resume.orderAmount, resume.orderType, resume.planId, {
      openid: resume.openid,
      paymentType: resume.paymentType,
      isResume: true,
    })
  }
}

onMounted(async () => {
  try {
    const res = await paymentAPI.getCheckoutInfo()
    checkout.value = res.data
    if (enabledMethods.value.length) {
      const order: readonly string[] = METHOD_ORDER
      const sorted = [...enabledMethods.value].sort((a, b) => {
        const ai = order.indexOf(a)
        const bi = order.indexOf(b)
        return (ai === -1 ? 999 : ai) - (bi === -1 ? 999 : bi)
      })
      selectedMethod.value = sorted[0]
    }
    if (typeof window !== 'undefined') {
      if (hasWechatResumeQuery(route.query)) {
        removeRecoverySnapshot()
      }
      const routeResumeToken = typeof route.query.resume_token === 'string'
        ? route.query.resume_token
        : typeof route.query.wechat_resume_token === 'string'
          ? route.query.wechat_resume_token
          : undefined
      const restored = readPaymentRecoverySnapshot(
        window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY),
        { resumeToken: routeResumeToken },
      )
      if (restored) {
        paymentState.value = restored
        paymentPhase.value = 'paying'
        const restoredMethod = normalizeVisibleMethod(restored.paymentType)
          || (visibleMethods.value[restored.paymentType] ? restored.paymentType : '')
        if (restoredMethod) {
          selectedMethod.value = restoredMethod
        }
      } else {
        removeRecoverySnapshot()
      }
    }
    await resumeWechatPaymentFromQuery()
    // balance_disabled → the tabs watcher above moves activeTab to the subscription tab (when enabled).
    // Handle renewal navigation: ?tab=subscription&group=123 (ignored when subscriptions are disabled)
    if (route.query.tab === 'subscription' && subscriptionEnabled.value) {
      activeTab.value = 'subscription'
      if (route.query.group) {
        const groupId = Number(route.query.group)
        const groupPlans = checkout.value.plans.filter(p => p.group_id === groupId)
        if (groupPlans.length === 1) {
          selectedPlan.value = groupPlans[0]
        } else if (groupPlans.length > 1) {
          renewGroupId.value = groupId
          showRenewalModal.value = true
        }
      }
    }
  } catch (err: unknown) { appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error'))) }
  finally { loading.value = false }
  void loadRecentOrders()
  // Fetch active subscriptions (uses cache, non-blocking); skipped when the subscription feature is off
  if (subscriptionEnabled.value) {
    subscriptionStore.fetchActiveSubscriptions().catch(() => {})
  }
})
</script>
