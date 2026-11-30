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

  it('点击 URL 后会复制并切换为已复制提示', async () => {
    const wrapper = mount(EndpointPopover, {
      props: {
        apiBaseUrl: 'https://default.example.com/v1',
        customEndpoints: [],
      },
    })

    await wrapper.find('[role="button"]').trigger('click')
    await flushPromises()

    expect(copyToClipboard).toHaveBeenCalledWith('https://default.example.com/v1', '已复制')
    expect(wrapper.text()).toContain('已复制到剪贴板')
    expect(wrapper.find('button[aria-label="已复制到剪贴板"]').exists()).toBe(true)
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
})
