import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { AdminUser } from '@/types'
import UserBalanceHistoryModal from '../UserBalanceHistoryModal.vue'

const mocks = vi.hoisted(() => ({ getUserBalanceHistory: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { users: mocks } }))
vi.mock('@/utils/format', () => ({ formatDateTime: () => 'date' }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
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
