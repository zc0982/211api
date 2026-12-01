<template>
  <BaseDialog :show="true" :title="t('payment.wallet.forceReleaseTitle')" width="normal" @close="close">
    <form class="space-y-4" @submit.prevent="submit">
      <p class="text-sm text-gray-600 dark:text-gray-300">
        {{ t('payment.wallet.forceReleaseHint') }}
      </p>
      <dl class="space-y-2 text-sm">
        <div class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.orders.orderNo') }}</dt>
          <dd class="break-all font-mono">#{{ order.id }} · {{ order.out_trade_no }}</dd>
        </div>
        <div class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.wallet.forceReleaseAmount') }}</dt>
          <dd class="font-mono">${{ (order.balance_amount ?? 0).toFixed(2) }}</dd>
        </div>
      </dl>

      <label class="block space-y-1 text-sm">
        <span class="font-medium">{{ t('payment.wallet.forceReleaseReason') }}</span>
        <span class="block text-gray-500 dark:text-gray-400">{{ t('payment.wallet.forceReleaseReasonHint') }}</span>
        <textarea v-model="reason" name="release-reason" class="input w-full" maxlength="500" rows="3" required :disabled="submitting" />
      </label>

      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="close">{{ t('common.cancel') }}</button>
        <button type="submit" class="btn btn-primary" :disabled="!canSubmit">{{ t('payment.wallet.forceReleaseSubmit') }}</button>
      </div>
    </form>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { PaymentOrder } from '@/types/payment'

const props = defineProps<{ order: PaymentOrder; submitting: boolean }>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'submit', reason: string): void
}>()

const { t } = useI18n()
const reason = ref('')
const canSubmit = computed(() => !!reason.value.trim() && reason.value.trim().length <= 500 && !props.submitting)

function submit() {
  if (!canSubmit.value) return
  emit('submit', reason.value.trim())
}

function close() {
  if (!props.submitting) emit('close')
}
</script>
