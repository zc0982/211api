import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { AdminUser } from '@/types'
import UserBalanceHistoryModal from '../UserBalanceHistoryModal.vue'

const mocks = vi.hoisted(() => ({ getUserBalanceHistory: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { users: mocks } }))
vi.mock('@/utils/format', () => ({ formatDateTime: () => 'date' }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key}:${Object.values(params).join(',')}` : key,
  }),
}))
enableAutoUnmount(afterEach)
beforeEach(() => { vi.clearAllMocks(); vi.spyOn(console, 'error').mockImplementation(() => {}) })
afterEach(() => vi.restoreAllMocks())
function result(id: number) {
  return { items: [{ id, type: 'admin_balance', value: id, notes: `History ${id}` }], total: 1, total_recharged: id }
}
function deferred() {
  let resolve!: (value: ReturnType<typeof result>) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<ReturnType<typeof result>>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
async function openDialog() {
  const wrapper = mount(UserBalanceHistoryModal, {
    props: { show: false, user: { id: 1, email: 'one@example.com', balance: 1 } as AdminUser },
    global: { stubs: { BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' }, Icon: true, Select: true } }
  })
  await wrapper.setProps({ show: true })
  return wrapper
}

describe('UserBalanceHistoryModal request ordering', () => {
  it('keeps the new user history when an old response finishes later', async () => {
    const old = deferred()
    mocks.getUserBalanceHistory.mockReturnValueOnce(old.promise).mockResolvedValueOnce(result(20))
    const wrapper = await openDialog()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, user: { id: 2, email: 'two@example.com', balance: 2 } as AdminUser })
    await flushPromises()
    old.resolve(result(10))
    await flushPromises()
    expect(wrapper.text()).toContain('History 20')
    expect(wrapper.text()).not.toContain('History 10')
    expect(wrapper.text()).toContain('$20.00')
  })

  it('does not end the current filter loading state when an old request finishes', async () => {
    const old = deferred()
    const current = deferred()
    mocks.getUserBalanceHistory.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const wrapper = await openDialog()
    wrapper.findComponent({ name: 'Select' }).vm.$emit('change', 'balance')
    await flushPromises()
    old.resolve(result(10))
    await flushPromises()
    expect(wrapper.find('svg.animate-spin').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('History 10')
    current.resolve(result(20))
    await flushPromises()
    expect(wrapper.find('svg.animate-spin').exists()).toBe(false)
    expect(wrapper.text()).toContain('History 20')
  })

  it.each(['close', 'unmount'])('ignores failures after %s', async (action) => {
    const pending = deferred()
    mocks.getUserBalanceHistory.mockReturnValueOnce(pending.promise)
    const wrapper = await openDialog()
    if (action === 'close') await wrapper.setProps({ show: false })
    else wrapper.unmount()
    pending.reject(new Error('Stale error'))
    await flushPromises()
    expect(console.error).not.toHaveBeenCalled()
  })

  it('still reports current failures and ends loading', async () => {
    const error = new Error('Current error')
    mocks.getUserBalanceHistory.mockRejectedValueOnce(error)
    const wrapper = await openDialog()
    await flushPromises()
    expect(console.error).toHaveBeenCalledWith('Failed to load balance history:', error)
    expect(wrapper.find('svg.animate-spin').exists()).toBe(false)
  })
})

describe('UserBalanceHistoryModal subscription filter & code display', () => {
  it('requests subscription type filter and renders payment subscription order details', async () => {
    mocks.getUserBalanceHistory
      .mockResolvedValueOnce({ items: [], total: 0, total_recharged: 0 })
      .mockResolvedValueOnce({
        items: [
          {
            id: -1000000000042,
            code: 'sub2_20261206aB3kX9mQ',
            type: 'subscription',
            value: 30,
            status: 'used',
            used_by: 1,
            used_at: '2026-12-06T12:00:00Z',
            created_at: '2026-12-06T11:59:00Z',
            group_id: 3,
            validity_days: 30,
            notes: '',
            group: { id: 3, name: 'Claude Pro' },
          },
        ],
        total: 1,
        total_recharged: 25,
      })

    const wrapper = await openDialog()
    await flushPromises()

    const select = wrapper.findComponent({ name: 'Select' })
    select.vm.$emit('update:modelValue', 'subscription')
    select.vm.$emit('change', 'subscription')
    await flushPromises()

    expect(mocks.getUserBalanceHistory).toHaveBeenLastCalledWith(1, 1, 15, 'subscription')
    expect(wrapper.text()).toContain('30d - Claude Pro')
    expect(wrapper.text()).toContain('sub2_20261206aB3kX9mQ')
    const codeEl = wrapper.find('p[title="sub2_20261206aB3kX9mQ"]')
    expect(codeEl.exists()).toBe(true)
    expect(codeEl.text()).toBe('sub2_20261206aB3kX9mQ')
    expect(codeEl.classes()).toContain('truncate')
  })

  it('handles missing subscription days and missing code cleanly', async () => {
    mocks.getUserBalanceHistory.mockResolvedValueOnce({
      items: [
        {
          id: -1000000000050,
          code: 'sub2_no_days_with_group',
          type: 'subscription',
          value: 0,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-06T12:00:00Z',
          created_at: '2026-12-06T12:00:00Z',
          group_id: 3,
          validity_days: 0,
          notes: '',
          group: { id: 3, name: 'Claude Pro' },
        },
        {
          id: -1000000000051,
          code: 'sub2_no_days_no_group',
          type: 'subscription',
          value: 0,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-06T11:30:00Z',
          created_at: '2026-12-06T11:30:00Z',
          group_id: null,
          validity_days: 0,
          notes: '',
          group: null,
        },
        {
          id: 99,
          code: '',
          type: 'balance',
          value: 10,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-06T11:00:00Z',
          created_at: '2026-12-06T11:00:00Z',
          group_id: null,
          validity_days: 0,
          notes: '',
        },
      ],
      total: 3,
      total_recharged: 10,
    })

    const wrapper = await openDialog()
    await flushPromises()

    expect(wrapper.text()).toContain('Claude Pro')
    expect(wrapper.text()).not.toContain('0d')
    expect(wrapper.text()).toContain('-')
    expect(wrapper.find('p[title="sub2_no_days_with_group"]').exists()).toBe(true)
    expect(wrapper.findAll('.text-right p.font-mono')).toHaveLength(2)
  })

  it('renders subscription payment amounts, currency details, and zero-dollar edge cases', async () => {
    mocks.getUserBalanceHistory.mockResolvedValueOnce({
      items: [
        {
          id: -1000000000101,
          code: 'sub2_usd_online',
          type: 'subscription',
          value: 30,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T10:00:00Z',
          created_at: '2026-12-07T09:59:00Z',
          group_id: 3,
          validity_days: 30,
          notes: '',
          amount: 29.99,
          pay_amount: 29.99,
          balance_amount: 0,
          currency: 'USD',
          group: { id: 3, name: 'Claude Pro' },
        },
        {
          id: -1000000000102,
          code: 'sub2_cny_online',
          type: 'subscription',
          value: 30,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T09:00:00Z',
          created_at: '2026-12-07T08:59:00Z',
          group_id: 3,
          validity_days: 30,
          notes: '',
          amount: 15.01,
          pay_amount: 108.5,
          balance_amount: 0,
          currency: 'CNY',
          group: { id: 3, name: 'Claude Pro' },
        },
        {
          id: -1000000000103,
          code: 'sub2_pure_wallet',
          type: 'subscription',
          value: 30,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T08:00:00Z',
          created_at: '2026-12-07T07:59:00Z',
          group_id: 4,
          validity_days: 30,
          notes: '',
          amount: 19.8,
          pay_amount: 0,
          balance_amount: 19.8,
          currency: 'USD',
          group: { id: 4, name: 'Wallet Plan' },
        },
        {
          id: -1000000000104,
          code: 'sub2_mixed_cny',
          type: 'subscription',
          value: 60,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T07:00:00Z',
          created_at: '2026-12-07T06:59:00Z',
          group_id: 5,
          validity_days: 60,
          notes: '',
          amount: 30,
          pay_amount: 72,
          balance_amount: 20,
          currency: 'CNY',
          group: { id: 5, name: 'Mixed Plan' },
        },
        {
          id: -1000000000105,
          code: 'sub2_zero_order',
          type: 'subscription',
          value: 7,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T06:00:00Z',
          created_at: '2026-12-07T05:59:00Z',
          group_id: 6,
          validity_days: 7,
          notes: '',
          amount: 0,
          pay_amount: 0,
          balance_amount: 0,
          currency: 'USD',
          group: { id: 6, name: 'Trial Plan' },
        },
        {
          id: 88,
          code: 'SUB-REDEEM-88',
          type: 'subscription',
          value: 14,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T05:00:00Z',
          created_at: '2026-12-07T04:59:00Z',
          group_id: 7,
          validity_days: 14,
          notes: '',
          group: { id: 7, name: 'Redeem Plan' },
        },
      ],
      total: 6,
      total_recharged: 55,
    })

    const wrapper = await openDialog()
    await flushPromises()

    // Total recharged header shows $55.00
    expect(wrapper.text()).toContain('$55.00')

    const rows = wrapper.findAll('.max-h-\\[28rem\\] > div')
    expect(rows).toHaveLength(6)

    // 1) Pure online USD (no fee, pay_amount === amount -> no redundant pay_amount subline)
    expect(rows[0].text()).toContain('30d - Claude Pro')
    expect(rows[0].text()).toContain('$29.99')
    expect(rows[0].text()).not.toContain('payment.orders.payAmount')
    expect(rows[0].text()).toContain('sub2_usd_online')

    // 2) Pure online CNY
    expect(rows[1].text()).toContain('30d - Claude Pro')
    expect(rows[1].text()).toContain('$15.01')
    expect(rows[1].text()).toContain('payment.orders.payAmount ¥108.50')
    expect(rows[1].text()).toContain('sub2_cny_online')

    // 3) Pure wallet USD
    expect(rows[2].text()).toContain('30d - Wallet Plan')
    expect(rows[2].text()).toContain('$19.80')
    expect(rows[2].text()).toContain('payment.wallet.amountCaptured:$19.80')
    expect(rows[2].text()).not.toContain('payment.orders.payAmount')
    expect(rows[2].text()).toContain('sub2_pure_wallet')

    // 4) Mixed CNY + wallet
    expect(rows[3].text()).toContain('60d - Mixed Plan')
    expect(rows[3].text()).toContain('$30.00')
    expect(rows[3].text()).toContain('payment.orders.payAmount ¥72.00 · payment.wallet.amountCaptured:$20.00')
    expect(rows[3].text()).toContain('sub2_mixed_cny')

    // 5) Zero-dollar subscription payment order
    expect(rows[4].text()).toContain('7d - Trial Plan')
    expect(rows[4].text()).toContain('$0.00')
    expect(rows[4].text()).not.toContain('payment.orders.payAmount')
    expect(rows[4].text()).not.toContain('payment.wallet.amountCaptured')
    expect(rows[4].text()).toContain('sub2_zero_order')

    // 6) Plain subscription redeem code keeps original display
    expect(rows[5].text()).toContain('14d - Redeem Plan')
    expect(rows[5].text()).not.toContain('$')
    expect(rows[5].text()).toContain('SUB-REDEEM-88')

    // Keep .text-right p.font-mono strictly for code/order number
    expect(wrapper.findAll('.text-right p.font-mono')).toHaveLength(6)
  })

  it('constrains and wraps long group names on plain subscription redeem codes without breaking paid rows', async () => {
    const longGroupName = 'Claude Enterprise Ultra Long Group Name That Easily Exceeds Narrow Card Width Limit'
    mocks.getUserBalanceHistory.mockResolvedValueOnce({
      items: [
        {
          id: 90,
          code: 'SUB-LONG-GROUP',
          type: 'subscription',
          value: 14,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T10:00:00Z',
          created_at: '2026-12-07T09:59:00Z',
          group_id: 8,
          validity_days: 14,
          notes: '',
          group: { id: 8, name: longGroupName },
        },
        {
          id: -1000000000200,
          code: 'sub2_paid_normal',
          type: 'subscription',
          value: 30,
          status: 'used',
          used_by: 1,
          used_at: '2026-12-07T09:00:00Z',
          created_at: '2026-12-07T08:59:00Z',
          group_id: 9,
          validity_days: 30,
          notes: '',
          amount: 29.99,
          pay_amount: 29.99,
          balance_amount: 0,
          currency: 'USD',
          group: { id: 9, name: longGroupName },
        },
      ],
      total: 2,
      total_recharged: 29.99,
    })

    const wrapper = await openDialog()
    await flushPromises()

    const rows = wrapper.findAll('.max-h-\\[28rem\\] > div')
    expect(rows).toHaveLength(2)

    // Plain subscription redeem code right column shrinks/wraps within max-w-[55%]
    const plainRightCol = rows[0].find('.text-right')
    expect(plainRightCol.classes()).toContain('min-w-0')
    expect(plainRightCol.classes()).toContain('max-w-[55%]')
    expect(plainRightCol.classes()).not.toContain('flex-shrink-0')
    const plainValue = plainRightCol.find('p')
    expect(plainValue.classes()).toContain('break-words')
    expect(plainValue.attributes('title')).toBe(`14d - ${longGroupName}`)

    // Paid subscription order keeps flex-shrink-0 on right column and truncates group name on left column
    const paidRightCol = rows[1].find('.text-right')
    expect(paidRightCol.classes()).toContain('flex-shrink-0')
    expect(paidRightCol.classes()).not.toContain('max-w-[55%]')
    expect(rows[1].find(`p[title="30d - ${longGroupName}"]`).classes()).toContain('truncate')
  })
})

describe('UserBalanceHistoryModal error isolation & state reset', () => {
  it('clears previous user records and totalRecharged on user switch error and retries cleanly', async () => {
    mocks.getUserBalanceHistory
      .mockResolvedValueOnce(result(10))
      .mockRejectedValueOnce(new Error('Network error'))
      .mockResolvedValueOnce(result(20))

    const wrapper = await openDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('History 10')
    expect(wrapper.text()).toContain('$10.00')

    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, user: { id: 2, email: 'two@example.com', balance: 2 } as AdminUser })
    await flushPromises()

    expect(wrapper.text()).not.toContain('History 10')
    expect(wrapper.text()).not.toContain('$10.00')
    expect(wrapper.text()).toContain('$0.00')
    expect(wrapper.text()).toContain('admin.users.failedToLoadBalanceHistory')
    expect(wrapper.text()).not.toContain('admin.users.noBalanceHistory')

    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()

    expect(mocks.getUserBalanceHistory).toHaveBeenLastCalledWith(2, 1, 15, undefined)
    expect(wrapper.text()).toContain('History 20')
    expect(wrapper.text()).toContain('$20.00')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('clears stale filter items and shows error state when filter request fails', async () => {
    mocks.getUserBalanceHistory
      .mockResolvedValueOnce(result(10))
      .mockRejectedValueOnce(new Error('Filter error'))

    const wrapper = await openDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('History 10')

    const select = wrapper.findComponent({ name: 'Select' })
    select.vm.$emit('update:modelValue', 'subscription')
    select.vm.$emit('change', 'subscription')
    await flushPromises()

    expect(wrapper.text()).not.toContain('History 10')
    expect(wrapper.text()).toContain('admin.users.failedToLoadBalanceHistory')
    expect(wrapper.text()).not.toContain('admin.users.noBalanceHistory')
  })
})
