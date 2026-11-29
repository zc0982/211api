import { useI18n } from 'vue-i18n'
import type { PaymentOrder } from '@/types/payment'

export function usePaymentWalletLabels() {
  const { t } = useI18n()

  function walletAmountLine(order: Pick<PaymentOrder, 'balance_amount'>): string {
    const amount = order.balance_amount ?? 0
    return amount > 0 ? t('payment.wallet.amountLine', { amount: '$' + amount.toFixed(2) }) : ''
  }

  function walletMethodLabel(order: Pick<PaymentOrder, 'payment_type' | 'balance_amount'>, label?: string): string {
    const method = label || t('payment.methods.' + order.payment_type, order.payment_type)
    return (order.balance_amount ?? 0) > 0 && order.payment_type !== 'balance'
      ? t('payment.wallet.mixedMethod', { method })
      : method
  }

  return { walletAmountLine, walletMethodLabel }
}
