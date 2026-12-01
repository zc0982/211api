<template>
  <!-- v3 密钥页端点卡（Figma C2 119:7382/7439、状态 119:7309、C13 手机 99:34049/35657） -->
  <section v-if="endpoints.length" class="console-endpoint-bar" :aria-labelledby="headingId">
    <div class="console-endpoint-header">
      <span class="console-endpoint-icon" aria-hidden="true">
        <svg width="17" height="17" viewBox="0 0 17 17" fill="none" xmlns="http://www.w3.org/2000/svg">
          <path
            d="M3.71875 10.0938H13.2812M3.71875 10.0938C3.15516 10.0938 2.61466 9.86987 2.21615 9.47135C1.81763 9.07284 1.59375 8.53233 1.59375 7.96875M3.71875 10.0938C3.15516 10.0938 2.61466 10.3176 2.21615 10.7161C1.81763 11.1147 1.59375 11.6552 1.59375 12.2188C1.59375 12.7823 1.81763 13.3228 2.21615 13.7214C2.61466 14.1199 3.15516 14.3438 3.71875 14.3438H13.2812C13.8448 14.3438 14.3853 14.1199 14.7839 13.7214C15.1824 13.3228 15.4062 12.7823 15.4062 12.2188C15.4062 11.6552 15.1824 11.1147 14.7839 10.7161C14.3853 10.3176 13.8448 10.0938 13.2812 10.0938M13.2812 10.0938C13.8448 10.0938 14.3853 9.86987 14.7839 9.47135C15.1824 9.07284 15.4062 8.53233 15.4062 7.96875M1.59375 7.96875C1.59375 7.40516 1.81763 6.86466 2.21615 6.46615C2.61466 6.06763 3.15516 5.84375 3.71875 5.84375H13.2812C13.8448 5.84375 14.3853 6.06763 14.7839 6.46615C15.1824 6.86466 15.4062 7.40516 15.4062 7.96875M1.59375 7.96875C1.59375 7.27907 1.81744 6.60799 2.23125 6.05625L4.06371 3.6125C4.28639 3.31559 4.57514 3.07461 4.90709 2.90864C5.23904 2.74266 5.60508 2.65625 5.97621 2.65625H11.0238C11.776 2.65625 12.4844 3.01042 12.9363 3.6125L14.7688 6.05625C15.1826 6.60799 15.4062 7.27907 15.4062 7.96875M13.2812 12.2188H13.2869V12.2244H13.2812V12.2188ZM13.2812 7.96875H13.2869V7.97442H13.2812V7.96875ZM11.1562 12.2188H11.1619V12.2244H11.1562V12.2188ZM11.1562 7.96875H11.1619V7.97442H11.1562V7.96875Z"
            stroke="currentColor"
            stroke-width="1.5"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      </span>
      <div class="console-endpoint-heading">
        <h2 :id="headingId" class="console-endpoint-title">{{ t('keys.endpoints.title') }}</h2>
        <p class="console-endpoint-desc">{{ t('keys.endpoints.description') }}</p>
      </div>
      <button
        type="button"
        class="console-endpoint-test-all"
        :disabled="isTestingAll"
        :aria-busy="isTestingAll || undefined"
        data-test="endpoint-speed-test-all"
        @click="testAll()"
      >
        <svg
          class="console-endpoint-test-all-icon"
          width="14"
          height="14"
          viewBox="0 0 14 14"
          fill="none"
          aria-hidden="true"
          xmlns="http://www.w3.org/2000/svg"
        >
          <path
            d="M2.1875 7.875L8.3125 1.3125L7 6.125H11.8125L5.6875 12.6875L7 7.875H2.1875Z"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
        <span>{{ t('keys.endpoints.speedTestAll') }}</span>
      </button>
    </div>

    <ul class="console-endpoint-list" :data-count="endpoints.length">
      <li
        v-for="item in endpoints"
        :key="item.key"
        class="console-endpoint-item"
        data-test="endpoint-column"
      >
        <div class="console-endpoint-meta">
          <span class="console-endpoint-name" :title="item.description || item.name">{{ item.name }}</span>
          <span v-if="item.isDefault" class="console-endpoint-default">{{ t('keys.endpoints.default') }}</span>

          <span
            v-if="isFailure(stateOf(item))"
            class="badge badge-warning console-endpoint-error-badge"
            :title="probeSummary(stateOf(item))"
            data-test="endpoint-speed-status"
          >{{ failureBadgeLabel(stateOf(item)) }}</span>
          <span
            v-else
            class="console-endpoint-latency"
            :title="probeSummary(stateOf(item)) || undefined"
            data-test="endpoint-speed-status"
          >{{ latencyText(stateOf(item)) }}</span>

          <button
            type="button"
            class="console-endpoint-bolt"
            :title="boltTooltip(item)"
            :aria-label="`${boltTooltip(item)} ${item.name} ${item.endpoint}`"
            :disabled="stateOf(item)?.kind === 'testing'"
            data-test="endpoint-speed-test"
            @click="test(item.key, item.endpoint)"
          >
            <svg
              width="14"
              height="14"
              viewBox="0 0 14 14"
              fill="none"
              aria-hidden="true"
              xmlns="http://www.w3.org/2000/svg"
            >
              <path
                d="M2.1875 7.875L8.3125 1.3125L7 6.125H11.8125L5.6875 12.6875L7 7.875H2.1875Z"
                stroke="currentColor"
                stroke-width="1.75"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>
        </div>

        <div class="console-endpoint-url-row">
          <code class="console-endpoint-url" :title="item.endpoint">{{ item.endpoint }}</code>
          <button
            type="button"
            class="console-endpoint-copy-btn"
            :class="{ 'is-copied': copiedKey === item.key }"
            :title="copiedKey === item.key ? t('keys.endpoints.copied') : t('common.copy')"
            :aria-label="copiedKey === item.key
              ? `${t('keys.endpoints.copiedHint')} ${item.name} ${item.endpoint}`
              : `${t('keys.copyToClipboard')} ${item.name} ${item.endpoint}`"
            data-test="endpoint-copy"
            @click="copy(item.key, item.endpoint)"
          >
            <svg
              v-if="copiedKey === item.key"
              class="console-endpoint-copy-svg"
              width="14"
              height="14"
              viewBox="0 0 14 14"
              fill="none"
              aria-hidden="true"
              xmlns="http://www.w3.org/2000/svg"
            >
              <path
                d="M2.625 7.4375L5.6875 10.5L11.375 3.9375"
                stroke="currentColor"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            <svg
              v-else
              class="console-endpoint-copy-svg"
              width="14"
              height="14"
              viewBox="0 0 14 14"
              fill="none"
              aria-hidden="true"
              xmlns="http://www.w3.org/2000/svg"
            >
              <path
                d="M6.125 4.8125H10.9375C11.6624 4.8125 12.25 5.40013 12.25 6.125V10.9375C12.25 11.6624 11.6624 12.25 10.9375 12.25H6.125C5.40013 12.25 4.8125 11.6624 4.8125 10.9375V6.125C4.8125 5.40013 5.40013 4.8125 6.125 4.8125Z"
                stroke="currentColor"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
              <path
                d="M9.1875 4.8125V3.0625C9.1875 2.7144 9.04922 2.38056 8.80308 2.13442C8.55694 1.88828 8.2231 1.75 7.875 1.75H3.0625C2.7144 1.75 2.38056 1.88828 2.13442 2.13442C1.88828 2.38056 1.75 2.7144 1.75 3.0625V7.875C1.75 8.2231 1.88828 8.55694 2.13442 8.80308C2.38056 9.04922 2.7144 9.1875 3.0625 9.1875H4.8125"
                stroke="currentColor"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>
        </div>

        <p
          v-if="visibleHint(stateOf(item))"
          class="console-endpoint-hint"
          data-test="endpoint-speed-hint"
        >{{ visibleHint(stateOf(item)) }}</p>

        <EndpointSpeedResult class="sr-only" :result="stateOf(item)" />
      </li>
    </ul>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import EndpointSpeedResult from '@/components/keys/EndpointSpeedResult.vue'
import { useClipboard } from '@/composables/useClipboard'
import {
  buildEndpointRowKeys,
  useEndpointSpeedTest,
  type EndpointSpeedState,
} from '@/composables/useEndpointSpeedTest'
import type { CustomEndpoint } from '@/types'

const props = defineProps<{
  apiBaseUrl: string
  customEndpoints: CustomEndpoint[]
}>()

const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const headingId = `console-endpoints-${useId()}`
const copiedKey = ref<string | null>(null)
let resetTimer: number | undefined

const endpoints = computed(() => {
  const items: Array<{ name: string; endpoint: string; description: string; isDefault: boolean }> = []
  if (props.apiBaseUrl) {
    items.push({
      name: t('keys.endpoints.primary'),
      endpoint: props.apiBaseUrl,
      description: '',
      isDefault: true,
    })
  }
  for (const [index, ep] of props.customEndpoints.entries()) {
    items.push({
      name: ep.name || t('keys.endpoints.fallbackName', { index: index + 1 }),
      endpoint: ep.endpoint,
      description: ep.description || '',
      isDefault: false,
    })
  }
  return buildEndpointRowKeys(items)
})

const { results, test, testAll, isTestingAll } = useEndpointSpeedTest(() => endpoints.value)

function stateOf(item: { key: string; endpoint: string }): EndpointSpeedState | undefined {
  const state = results.get(item.key)
  return state && state.endpoint === item.endpoint ? state : undefined
}

function isSuccessResponse(result: EndpointSpeedState | undefined): boolean {
  return result?.kind === 'response' && result.status >= 200 && result.status < 300
}

function isAuthResponded(result: EndpointSpeedState | undefined): boolean {
  return result?.kind === 'response' && result.probeType === 'models' && result.status === 401
}

function isFailure(result: EndpointSpeedState | undefined): boolean {
  if (!result) return false
  if (result.kind === 'error') return true
  return result.kind === 'response' && !isSuccessResponse(result) && !isAuthResponded(result)
}

function latencyText(result: EndpointSpeedState | undefined): string {
  if (!result) return '—'
  if (result.kind === 'testing') return t('keys.endpoints.testing')
  if (result.kind === 'response' && (isSuccessResponse(result) || isAuthResponded(result))) {
    return `${result.ms} ms`
  }
  return ''
}

function failureBadgeLabel(result: EndpointSpeedState | undefined): string {
  if (!result) return ''
  if (result.kind === 'response' && isFailure(result)) {
    return `HTTP ${result.status}`
  }
  if (result.kind === 'error') {
    return t(`keys.endpoints.errorBadge.${result.reason}`)
  }
  return ''
}

function boltTooltip(item: { key: string; endpoint: string }): string {
  return isFailure(stateOf(item))
    ? t('keys.endpoints.retry')
    : t('keys.endpoints.speedTest')
}

function visibleHint(result: EndpointSpeedState | undefined): string {
  if (result?.kind === 'response' && isAuthResponded(result)) {
    return t(result.apiKeyRequired ? 'keys.endpoints.authRequiredHint' : 'keys.endpoints.unauthorizedHint')
  }
  if (isFailure(result)) return probeSummary(result)
  return ''
}

function probeSummary(result: EndpointSpeedState | undefined): string {
  if (!result) return ''
  if (result.kind === 'testing') return t('keys.endpoints.probe.testing')
  if (result.kind === 'error') return t(`keys.endpoints.probe.${result.reason}`)
  const { ms, status } = result
  if (status === 404) return t('keys.endpoints.probe.notFound', { ms, status })
  if (status >= 500) return t('keys.endpoints.probe.serverError', { ms, status })
  return t('keys.endpoints.probe.response', { ms, status })
}

async function copy(key: string, url: string) {
  if (!(await copyToClipboard(url, t('keys.endpoints.copied')))) return
  copiedKey.value = key
  window.clearTimeout(resetTimer)
  resetTimer = window.setTimeout(() => {
    if (copiedKey.value === key) copiedKey.value = null
  }, 1800)
}

onBeforeUnmount(() => window.clearTimeout(resetTimer))
</script>
