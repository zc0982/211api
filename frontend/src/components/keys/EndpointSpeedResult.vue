<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { EndpointSpeedState } from '@/composables/useEndpointSpeedTest'

const props = defineProps<{ result: EndpointSpeedState | undefined }>()
const { t } = useI18n()
const message = computed(() => {
  const result = props.result
  if (!result) return ''
  if (result.kind === 'testing') return t('keys.endpoints.probe.testing')
  if (result.kind === 'error') return t(`keys.endpoints.probe.${result.reason}`)
  const { ms, status } = result
  if (status === 404) return t('keys.endpoints.probe.notFound', { ms, status })
  if (status >= 500) return t('keys.endpoints.probe.serverError', { ms, status })
  return t('keys.endpoints.probe.response', { ms, status })
})
</script>

<template>
  <p
    role="status"
    class="min-w-0 break-words [contain:inline-size]"
    :class="message ? 'basis-full' : 'sr-only'"
    data-test="endpoint-speed-result"
  >{{ message }}</p>
</template>
