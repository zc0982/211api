import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import AdminRefundReconcileDialog from '../AdminRefundReconcileDialog.vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key }),
}))

describe('AdminRefundReconcileDialog', () => {
  it('displays the original attempt and only submits a verified outcome with evidence', async () => {
    const wrapper = mount(AdminRefundReconcileDialog, {
      props: {
        details: {
          order_id: 77,
          order_no: 'sub2_fixture',
          trade_no: 'external-fixture',
          attempt_id: '06f69fb247134a339a7bb8348ec49cf2',
          gateway_amount: '0.251',
          currency: 'KWD',
        },
        submitting: false,
      },
      global: { stubs: { BaseDialog: { template: '<section><slot /></section>' } } },
    })

    expect(wrapper.text()).toContain('sub2_fixture')
    expect(wrapper.text()).toContain('external-fixture')
    expect(wrapper.text()).toContain('06f69fb247134a339a7bb8348ec49cf2')
    expect(wrapper.text()).toContain('KWD 0.251')
    const save = wrapper.get('button[type="submit"]')
    expect(save.attributes('disabled')).toBeDefined()
    await wrapper.get('input[value="success"]').setValue(true)
    await wrapper.get('textarea').setValue('   ')
    expect(save.attributes('disabled')).toBeDefined()
    await wrapper.get('textarea').setValue(' verified in merchant ledger ref 7 ')
    expect(save.attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toEqual([[{
      attempt_id: '06f69fb247134a339a7bb8348ec49cf2',
      evidence: 'verified in merchant ledger ref 7',
      outcome: 'success',
    }]])
    await wrapper.setProps({ submitting: true })
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')).toHaveLength(1)

    await wrapper.setProps({
      submitting: false,
      details: { ...wrapper.props('details'), needs_merchant_verification: true },
    })
    expect(save.attributes('disabled')).toBeDefined()
    await wrapper.get('input[minlength="3"]').setValue(' MERCHANT-CASE-491 ')
    expect(save.attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('submit')?.[1]).toEqual([{
      attempt_id: '06f69fb247134a339a7bb8348ec49cf2',
      evidence: 'verified in merchant ledger ref 7',
      merchant_verification_record: 'MERCHANT-CASE-491',
      outcome: 'success',
    }])
  })
})
