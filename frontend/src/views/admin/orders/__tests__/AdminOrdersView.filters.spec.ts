import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import AdminOrdersView from '../AdminOrdersView.vue'
import OrderTable from '@/components/payment/OrderTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select from '@/components/common/Select.vue'

const api = vi.hoisted(() => ({
  getOrders: vi.fn(),
}))
const showError = vi.hoisted(() => vi.fn())
const showSuccess = vi.hoisted(() => vi.fn())

vi.mock('@/api/admin/payment', () => ({
  adminPaymentAPI: api,
  default: api,
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showSuccess }),
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.clearAllMocks()
  api.getOrders.mockResolvedValue({ data: { items: [], total: 100 } })
})

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function mountAdminOrders() {
  return mount(AdminOrdersView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' },
        OrderTable: true,
        Pagination: true,
        OrderStatusBadge: true,
        AdminRefundDialog: true,
        AdminRefundReconcileDialog: true,
        AdminWalletHoldReleaseDialog: true,
        Icon: true,
        teleport: true,
      },
    },
  })
}

describe('AdminOrdersView filtering', () => {
  it('resets pagination to page 1 when order_type filter changes from page 2', async () => {
    const wrapper = mountAdminOrders()
    await flushPromises()

    wrapper.getComponent(Pagination).vm.$emit('update:page', 2)
    await flushPromises()
    expect(api.getOrders).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2 }))

    const selects = wrapper.findAllComponents(Select)
    const orderTypeSelect = selects[2]
    await orderTypeSelect.get('button').trigger('click')
    await orderTypeSelect
      .findAll('[role="option"]')
      .find((option) => option.text() === 'payment.admin.subscriptionOrder')!
      .trigger('click')
    await flushPromises()

    expect(api.getOrders).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 1, order_type: 'subscription' }),
    )
  })

  it('ignores stale page 2 response resolving after switching order_type to subscription', async () => {
    const stalePage2 = deferred<{ data: { items: { id: number; out_trade_no: string }[]; total: number } }>()
    const currentSub = deferred<{ data: { items: { id: number; out_trade_no: string }[]; total: number } }>()

    api.getOrders
      .mockResolvedValueOnce({ data: { items: [{ id: 1, out_trade_no: 'initial' }], total: 100 } })
      .mockReturnValueOnce(stalePage2.promise)
      .mockReturnValueOnce(currentSub.promise)

    const wrapper = mountAdminOrders()
    await flushPromises()

    wrapper.getComponent(Pagination).vm.$emit('update:page', 2)
    await flushPromises()

    const orderTypeSelect = wrapper.findAllComponents(Select)[2]
    await orderTypeSelect.get('button').trigger('click')
    await orderTypeSelect
      .findAll('[role="option"]')
      .find((option) => option.text() === 'payment.admin.subscriptionOrder')!
      .trigger('click')
    await flushPromises()

    expect(wrapper.getComponent(OrderTable).props('loading')).toBe(true)

    stalePage2.resolve({ data: { items: [{ id: 2, out_trade_no: 'stale-page2' }], total: 999 } })
    await flushPromises()

    // Loading remains true and stale page 2 items/total do not overwrite current request.
    expect(wrapper.getComponent(OrderTable).props('loading')).toBe(true)
    expect(wrapper.getComponent(OrderTable).props('orders')).toEqual([{ id: 1, out_trade_no: 'initial' }])

    currentSub.resolve({ data: { items: [{ id: 3, out_trade_no: 'sub-page1' }], total: 1 } })
    await flushPromises()

    expect(wrapper.getComponent(OrderTable).props('loading')).toBe(false)
    expect(wrapper.getComponent(OrderTable).props('orders')).toEqual([{ id: 3, out_trade_no: 'sub-page1' }])
    expect(wrapper.getComponent(Pagination).props('total')).toBe(1)
  })

  it('cancels pending search debounce timer when order_type filter changes', async () => {
    vi.useFakeTimers()
    try {
      const wrapper = mountAdminOrders()
      await flushPromises()
      expect(api.getOrders).toHaveBeenCalledTimes(1)

      const input = wrapper.get('input[type="text"]')
      await input.setValue('sub2_abc')

      const orderTypeSelect = wrapper.findAllComponents(Select)[2]
      await orderTypeSelect.get('button').trigger('click')
      await orderTypeSelect
        .findAll('[role="option"]')
        .find((option) => option.text() === 'payment.admin.subscriptionOrder')!
        .trigger('click')
      await flushPromises()

      expect(api.getOrders).toHaveBeenCalledTimes(2)
      expect(api.getOrders).toHaveBeenLastCalledWith(
        expect.objectContaining({ page: 1, keyword: 'sub2_abc', order_type: 'subscription' }),
      )

      vi.advanceTimersByTime(400)
      await flushPromises()
      expect(api.getOrders).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })
})
