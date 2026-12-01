import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import AdminWalletHoldReleaseDialog from '../AdminWalletHoldReleaseDialog.vue'
import type { PaymentOrder } from '@/types/payment'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key }),
}))

const sampleOrder: PaymentOrder = {
  id: 88,
  user_id: 12,
  amount: 20,
  pay_amount: 1,
  fee_rate: 0,
  balance_amount: 19.5,
  balance_status: 'FROZEN',
  payment_type: 'easypay',
  out_trade_no: 'sub2_frozen_88',
  status: 'PENDING',
  order_type: 'subscription',
  created_at: '2026-12-01T00:00:00Z',
  expires_at: '2026-12-01T00:30:00Z',
  refund_amount: 0,
}

describe('AdminWalletHoldReleaseDialog', () => {
  it('requires a non-empty verification reason and emits trimmed reason on submit', async () => {
    const wrapper = mount(AdminWalletHoldReleaseDialog, {
      props: { order: sampleOrder, submitting: false },
      global: { stubs: { BaseDialog: { template: '<section><slot /></section>' } } },
    })

    expect(wrapper.text()).toContain('sub2_frozen_88')
    expect(wrapper.text()).toContain('$19.50')

    const submitBtn = wrapper.get('button[type="submit"]')
    expect(submitBtn.attributes('disabled')).toBeDefined()

    await wrapper.get('textarea[name="release-reason"]').setValue('   ')
    expect(submitBtn.attributes('disabled')).toBeDefined()

    await wrapper.get('textarea[name="release-reason"]').setValue(' verified unpaid in merchant dashboard #402 ')
    expect(submitBtn.attributes('disabled')).toBeUndefined()

    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([['verified unpaid in merchant dashboard #402']])

    await wrapper.setProps({ submitting: true })
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toHaveLength(1)
  })
})
