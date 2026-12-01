import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const copyToClipboard = vi.fn().mockResolvedValue(true)

const messages: Record<string, string> = {
  'keys.endpoints.title': 'API 端点',
  'keys.endpoints.default': '默认',
  'keys.endpoints.copied': '已复制',
  'keys.endpoints.copiedHint': '已复制到剪贴板',
  'keys.endpoints.clickToCopy': '点击可复制此端点',
  'keys.endpoints.speedTest': '测速',
}

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => messages[key] ?? key,
  }),
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard,
  }),
}))

import EndpointPopover from '../EndpointPopover.vue'

describe('EndpointPopover', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('将说明提示渲染到 URL 上方而不是旧的 title 图标上', () => {
    const wrapper = mount(EndpointPopover, {
      props: {
        apiBaseUrl: 'https://default.example.com/v1',
        customEndpoints: [
          {
            name: '备用线路',
            endpoint: 'https://backup.example.com/v1',
            description: '自定义说明',
          },
        ],
      },
    })

    expect(wrapper.text()).toContain('自定义说明')
    expect(wrapper.text()).toContain('点击可复制此端点')
    expect(wrapper.find('[role="button"]').attributes('title')).toBeUndefined()
    expect(wrapper.find('[title="自定义说明"]').exists()).toBe(false)
  })

  it('点击 URL 后会复制并在复制图标的 aria-label 中保留线路名与地址', async () => {
    const wrapper = mount(EndpointPopover, {
      props: {
        apiBaseUrl: 'https://default.example.com/v1',
        customEndpoints: [
          {
            name: '同名线路',
            endpoint: 'https://alt-a.example.com/v1',
            description: '',
          },
          {
            name: '同名线路',
            endpoint: 'https://alt-b.example.com/v1',
            description: '',
          },
        ],
      },
    })

    expect(wrapper.find('button[aria-label="点击可复制此端点 同名线路 https://alt-a.example.com/v1"]').exists()).toBe(true)
    expect(wrapper.find('button[aria-label="点击可复制此端点 同名线路 https://alt-b.example.com/v1"]').exists()).toBe(true)

    await wrapper.find('[role="button"]').trigger('click')
    await flushPromises()

    expect(copyToClipboard).toHaveBeenCalledWith('https://default.example.com/v1', '已复制')
    expect(wrapper.text()).toContain('已复制到剪贴板')
    expect(wrapper.find('button[aria-label="已复制到剪贴板 API 端点 https://default.example.com/v1"]').exists()).toBe(true)
  })

  it('复用 useEndpointSpeedTest 时支持按端点独立测速而不清除其他端点结果', async () => {
    const fetchMock = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(null, { status: 200 }))
      .mockResolvedValueOnce(new Response(null, { status: 401 }))
    vi.stubGlobal('fetch', fetchMock)
    try {
      const wrapper = mount(EndpointPopover, {
        props: {
          apiBaseUrl: 'https://default.example.com/v1',
          customEndpoints: [
            {
              name: '备用线路',
              endpoint: 'https://backup.example.com/v1',
              description: '',
            },
          ],
        },
      })

      const buttons = wrapper.findAll('button[title="测速"]')
      expect(buttons).toHaveLength(2)
      await buttons[0].trigger('click')
      await flushPromises()
      await buttons[1].trigger('click')
      await flushPromises()

      const results = wrapper.findAll('[data-test="endpoint-speed-result"]').map((n) => n.text())
      expect(results[0]).toBe('keys.endpoints.probe.response')
      expect(results[1]).toBe('keys.endpoints.probe.response')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('同 URL 不同名称的端点在 EndpointPopover 中互不串栏', async () => {
    let resolveFirst!: (response: Response) => void
    const fetchMock = vi.fn<typeof fetch>()
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve }))
    vi.stubGlobal('fetch', fetchMock)
    try {
      const shared = 'https://same.example.com/v1'
      const wrapper = mount(EndpointPopover, {
        props: {
          apiBaseUrl: shared,
          customEndpoints: [
            {
              name: '别名线路',
              endpoint: shared,
              description: '',
            },
          ],
        },
      })

      const buttons = wrapper.findAll('button[title="测速"]')
      await buttons[0].trigger('click')
      expect(buttons[0].attributes('disabled')).toBeDefined()
      expect(buttons[1].attributes('disabled')).toBeUndefined()

      resolveFirst(new Response(null, { status: 200 }))
      await flushPromises()
      const results = wrapper.findAll('[data-test="endpoint-speed-result"]').map((n) => n.text())
      expect(results[0]).toBe('keys.endpoints.probe.response')
      expect(results[1]).toBe('')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('配置替换含冒号碰撞形状时取消旧请求且不把旧结果挂给新地址，调序时保留结果', async () => {
    const u1 = 'https://a.example.com/v1/'
    const u2 = 'https://c.example.com/v1/'
    let resolveOld!: (response: Response) => void
    let resolveB!: (response: Response) => void
    const fetchMock = vi.fn<typeof fetch>()
      .mockImplementationOnce(() => new Promise((resolve) => { resolveOld = resolve }))
      .mockResolvedValueOnce(new Response(null, { status: 200 }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveB = resolve }))
    vi.stubGlobal('fetch', fetchMock)
    try {
      const wrapper = mount(EndpointPopover, {
        props: {
          apiBaseUrl: '',
          customEndpoints: [{ name: 'A', endpoint: `${u1}:${u2}`, description: '' }],
        },
      })

      await wrapper.get('button[title="测速"]').trigger('click')
      await wrapper.setProps({
        customEndpoints: [{ name: `A:${u1}`, endpoint: u2, description: '' }],
      })
      expect(fetchMock.mock.calls[0][1]?.signal?.aborted).toBe(true)
      resolveOld(new Response(null, { status: 200 }))
      await flushPromises()
      expect(wrapper.get('[data-test="endpoint-speed-result"]').text()).toBe('')

      // 调序保留已完成结果与在途请求
      const epA = { name: '线路 A', endpoint: 'https://a.example.com/v1', description: '' }
      const epB = { name: '线路 B', endpoint: 'https://b.example.com/v1', description: '' }
      const epC = { name: '线路 C', endpoint: 'https://c.example.com/v1', description: '' }
      await wrapper.setProps({ customEndpoints: [epA, epB, epC] })
      const buttons = wrapper.findAll('button[title="测速"]')
      await buttons[0].trigger('click')
      await flushPromises()
      await buttons[1].trigger('click')

      await wrapper.setProps({ customEndpoints: [epC, epA, epB] })
      expect(fetchMock.mock.calls[2][1]?.signal?.aborted).toBe(false)
      expect(wrapper.findAll('[data-test="endpoint-speed-result"]').map((n) => n.text())).toEqual([
        '',
        'keys.endpoints.probe.response',
        'keys.endpoints.probe.testing',
      ])

      resolveB(new Response(null, { status: 200 }))
      await flushPromises()
      expect(wrapper.findAll('[data-test="endpoint-speed-result"]').map((n) => n.text())).toEqual([
        '',
        'keys.endpoints.probe.response',
        'keys.endpoints.probe.response',
      ])
    } finally {
      vi.unstubAllGlobals()
    }
  })
})
