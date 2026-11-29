import { useI18n } from 'vue-i18n'
import type { PaymentOrder } from '@/types/payment'

export function usePaymentWalletLabels() {
  const { t } = useI18n()

  function walletAmountLine(order: Pick<PaymentOrder, 'balance_amount' | 'balance_status' | 'settled_refund_amount'>): string {
    const amount = order.balance_amount ?? 0
    if (amount <= 0) return ''
    const display = '$' + amount.toFixed(2)
    switch (order.balance_status) {
      case 'FROZEN':
        return t('payment.wallet.amountFrozen', { amount: display })
      case 'CAPTURED': {
        const refunded = Math.min(amount, order.settled_refund_amount ?? 0)
        if (refunded > 0) {
          return t('payment.wallet.amountPartiallyRefunded', {
            amount: '$' + (amount - refunded).toFixed(2),
            refunded: '$' + refunded.toFixed(2),
          })
        }
        return t('payment.wallet.amountCaptured', { amount: display })
      }
      case 'RELEASED':
        return t('payment.wallet.amountReleased', { amount: display })
      case 'REFUNDED':
        return t('payment.wallet.amountRefunded', { amount: display })
      default:
        return ''
    }
  }

  function walletMethodLabel(order: Pick<PaymentOrder, 'payment_type' | 'balance_amount'>, label?: string): string {
    const method = label || t('payment.methods.' + order.payment_type, order.payment_type)
    return (order.balance_amount ?? 0) > 0 && order.payment_type !== 'balance'
      ? t('payment.wallet.mixedMethod', { method })
      : method
  }

  return { walletAmountLine, walletMethodLabel }
}
