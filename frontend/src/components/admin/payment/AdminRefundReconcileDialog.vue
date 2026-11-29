<template>
  <BaseDialog :show="true" :title="t('payment.wallet.reconcileTitle')" width="normal" @close="close">
    <form class="space-y-4" @submit.prevent="submit">
      <dl class="space-y-2 text-sm">
        <div class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.orders.orderNo') }}</dt>
          <dd class="break-all font-mono">#{{ details.order_id }} · {{ details.order_no }}</dd>
        </div>
        <div class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.wallet.reconcileTrade') }}</dt>
          <dd class="break-all font-mono">{{ details.trade_no }}</dd>
        </div>
        <div class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.wallet.reconcileAttempt') }}</dt>
          <dd class="break-all font-mono">{{ details.attempt_id }}</dd>
        </div>
        <div v-if="details.merchant_reference" class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.wallet.reconcileMerchantReference') }}</dt>
          <dd class="break-all font-mono">{{ details.merchant_reference }}</dd>
        </div>
        <div class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.wallet.reconcileGateway') }}</dt>
          <dd class="font-mono">{{ details.currency }} {{ details.gateway_amount }}<template v-if="details.provider"> · {{ t(`payment.methods.${details.provider}`) }}</template></dd>
        </div>
        <div v-if="details.submitted_at" class="grid grid-cols-[1fr_2fr] gap-2">
          <dt>{{ t('payment.wallet.reconcileSubmittedAt') }}</dt>
          <dd><time :datetime="details.submitted_at">{{ new Date(details.submitted_at).toLocaleString(locale) }}</time></dd>
        </div>
      </dl>

      <fieldset class="space-y-2" :disabled="submitting">
        <legend class="text-sm font-medium">{{ t('payment.wallet.reconcileOutcome') }}</legend>
        <label class="flex items-center gap-2 text-sm">
          <input v-model="outcome" name="refund-outcome" type="radio" value="success" />
          {{ t('payment.wallet.reconcileSucceeded') }}
        </label>
        <label class="flex items-center gap-2 text-sm">
          <input v-model="outcome" name="refund-outcome" type="radio" value="failed" />
          {{ t('payment.wallet.reconcileFailed') }}
        </label>
      </fieldset>

      <label v-if="details.needs_merchant_verification" class="block space-y-1 text-sm">
        <span class="font-medium">{{ t('payment.wallet.reconcileMerchantRecord') }}</span>
        <span class="block text-gray-500 dark:text-gray-400">{{ t('payment.wallet.reconcileMerchantRecordHint') }}</span>
        <input v-model="merchantRecord" class="input w-full" minlength="3" maxlength="180" required :disabled="submitting" />
      </label>
      <label class="block space-y-1 text-sm">
        <span class="font-medium">{{ t('payment.wallet.reconcileEvidence') }}</span>
        <span class="block text-gray-500 dark:text-gray-400">{{ t('payment.wallet.reconcileEvidenceHint') }}</span>
        <textarea v-model="evidence" class="input w-full" maxlength="500" rows="3" required :disabled="submitting" />
      </label>
      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="close">{{ t('common.cancel') }}</button>
        <button type="submit" class="btn btn-primary" :disabled="!canSubmit">{{ t('payment.wallet.reconcileSubmit') }}</button>
      </div>
    </form>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { RefundReconciliation, RefundReconciliationRequest } from '@/api/admin/payment'

const props = defineProps<{ details: RefundReconciliation; submitting: boolean }>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'submit', request: RefundReconciliationRequest): void
}>()
const { t, locale } = useI18n()
const outcome = ref<RefundReconciliationRequest['outcome'] | ''>('')
const evidence = ref('')
const merchantRecord = ref('')
const canSubmit = computed(() => !!outcome.value && !!evidence.value.trim() && !props.submitting &&
  (!props.details.needs_merchant_verification || Array.from(merchantRecord.value.trim()).length >= 3))

function submit() {
  if (!canSubmit.value || !outcome.value) return
  const request: RefundReconciliationRequest = {
    attempt_id: props.details.attempt_id, outcome: outcome.value, evidence: evidence.value.trim(),
  }
  if (props.details.needs_merchant_verification) request.merchant_verification_record = merchantRecord.value.trim()
  emit('submit', request)
}

function close() {
  if (!props.submitting) emit('close')
}
</script>
