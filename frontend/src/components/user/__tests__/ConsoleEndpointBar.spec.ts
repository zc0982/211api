// @vitest-environment-options {"url": "https://www.211api.com"}
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ConsoleEndpointBar from '../ConsoleEndpointBar.vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => {
      if (!params) return key
      if ('status' in params) return `${key} ${params.status}`
      if ('index' in params) return `${key} ${params.index}`
      return key
    },
  }),
}))

const copyToClipboard = vi.fn().mockResolvedValue(true)
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard }),
}))

const probeButton = 'button[data-test="endpoint-speed-test"]'
const probeAllButton = 'button[data-test="endpoint-speed-test-all"]'
const probeStatus = '[data-test="endpoint-speed-status"]'
const probeResult = '[data-test="endpoint-speed-result"]'
const columnSelector = '[data-test="endpoint-column"]'

describe('ConsoleEndpointBar', () => {
  let wrapper: VueWrapper | undefined
  const fetchProbe = vi.fn<typeof fetch>()

  function render(apiBaseUrl: string, ...custom: Array<string | { endpoint: string; name?: string; description?: string }>) {
    wrapper = mount(ConsoleEndpointBar, {
      props: {
        apiBaseUrl,
        customEndpoints: custom.map((item, idx) =>
          typeof item === 'string'
            ? { endpoint: item, name: `Custom ${idx + 1}`, description: '' }
            : { endpoint: item.endpoint, name: item.name ?? '', description: item.description ?? '' }
        ),
      },
    })
    return wrapper
  }

  beforeEach(() => {
    fetchProbe.mockReset()
    copyToClipboard.mockReset()
    copyToClipboard.mockResolvedValue(true)
    vi.stubGlobal('fetch', fetchProbe)
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  it('renders nothing when no endpoints are configured', () => {
    const page = render('')
    expect(page.find('.console-endpoint-bar').exists()).toBe(false)
  })

  it('renders dynamically for 1, 2, and 3+ configured endpoints with real names and URLs', () => {
    const single = render('https://api.example.com/v1')
    expect(single.findAll(columnSelector)).toHaveLength(1)
    expect(single.get('.console-endpoint-list').attributes('data-count')).toBe('1')
    expect(single.findAll('.console-endpoint-default')).toHaveLength(1)
    expect(single.get('.console-endpoint-name').text()).toBe('keys.endpoints.primary')
    expect(single.get('.console-endpoint-url').text()).toBe('https://api.example.com/v1')
    expect(single.get(probeStatus).text()).toBe('—')
    single.unmount()

    const dual = render('https://www.211api.com', { endpoint: 'https://go.211api.com', name: 'Go 加速线路', description: '低延迟直连' })
    expect(dual.findAll(columnSelector)).toHaveLength(2)
    expect(dual.get('.console-endpoint-list').attributes('data-count')).toBe('2')
    expect(dual.findAll('.console-endpoint-name').map((n) => n.text())).toEqual(['keys.endpoints.primary', 'Go 加速线路'])
    expect(dual.findAll('.console-endpoint-default')).toHaveLength(1)
    expect(dual.findAll('.console-endpoint-url').map((n) => n.text())).toEqual([
      'https://www.211api.com',
      'https://go.211api.com',
    ])
    dual.unmount()

    const triple = render(
      'https://www.211api.com',
      { endpoint: 'https://go.211api.com', name: '线路 A' },
      { endpoint: 'https://edge.example.com/v1', name: '' },
    )
    expect(triple.findAll(columnSelector)).toHaveLength(3)
    expect(triple.get('.console-endpoint-list').attributes('data-count')).toBe('3')
    expect(triple.findAll('.console-endpoint-name').map((n) => n.text())).toEqual([
      'keys.endpoints.primary',
      '线路 A',
      'keys.endpoints.fallbackName 2',
    ])
  })

  it.each([
    ['https://go.211api.com', 'https://go.211api.com/health', 200],
    ['http://go.211api.com/v1///', 'https://go.211api.com/health', 200],
    ['https://211api.com/', 'https://www.211api.com/health', 200],
    ['https://api.example.com/', 'https://api.example.com/v1/models', 401],
    ['https://api.example.com/openai/v1///?key=test-only#anchor', 'https://api.example.com/openai/v1/models', 401],
    ['https://api.example.com/gemini/v1beta', 'https://api.example.com/gemini/v1beta/models', 401],
    ['https://api.example.com/tenant/models/', 'https://api.example.com/tenant/models', 401],
    ['https://go.211api.com/backend-api/codex', 'https://go.211api.com/backend-api/codex/models', 401],
  ])('probes %s directly, without sending credentials or following redirects', async (endpoint, url, status) => {
    fetchProbe.mockResolvedValue(new Response(null, { status }))
    const page = render('', endpoint)
    expect(fetchProbe).not.toHaveBeenCalled()
    expect(page.findAll('a')).toHaveLength(0)
    await page.get(probeButton).trigger('click')
    await flushPromises()

    expect(fetchProbe).toHaveBeenCalledTimes(1)
    expect(fetchProbe).toHaveBeenCalledWith(url, {
      method: 'GET',
      mode: 'cors',
      credentials: 'omit',
      cache: 'no-store',
      redirect: 'manual',
      referrerPolicy: 'no-referrer',
      signal: expect.any(AbortSignal),
    })
    expect(page.get(probeStatus).text()).toMatch(/^\d+ ms$/)
    expect(page.get(probeResult).text()).toBe(`keys.endpoints.probe.response ${status}`)
  })

  it.each([
    ['/relative', 'invalidUrl'],
    ['ftp://example.com/v1', 'invalidUrl'],
    ['https://name:password@example.com/v1', 'invalidUrl'],
    ['https://127.1', 'privateAddress'],
    ['https://10.0.0.7', 'privateAddress'],
    ['https://[::ffff:7f00:1]', 'privateAddress'],
    ['https://endpoint.local', 'privateAddress'],
    ['http://api.example.com/v1', 'mixedContent'],
  ])('reports unusable target %s before making a request and switches tooltip to retry', async (endpoint, reason) => {
    const page = render(endpoint)
    const button = page.get(probeButton)
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')

    await button.trigger('click')

    expect(fetchProbe).not.toHaveBeenCalled()
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.failed')
    expect(page.get(probeStatus).classes()).toEqual(expect.arrayContaining(['badge', 'badge-warning']))
    expect(page.get(probeResult).text()).toBe(`keys.endpoints.probe.${reason}`)
    expect(button.attributes('title')).toBe('keys.endpoints.retry')
  })

  it('transitions through all four states: idle, testing (disabled), latency, timeout badge + retry tooltip', async () => {
    vi.useFakeTimers()
    fetchProbe
      .mockImplementationOnce((_url, init) => new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason))
      }))
      .mockResolvedValueOnce(new Response(null, { status: 200 }))

    const page = render('https://api.example.com/v1')
    const button = page.get(probeButton)

    // 1. Idle
    expect(page.get(probeStatus).text()).toBe('—')
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')
    expect(button.attributes('disabled')).toBeUndefined()

    // 2. Testing (disabled, ignores duplicate click)
    await button.trigger('click')
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.testing')
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.testing')
    expect(button.attributes('disabled')).toBeDefined()
    await button.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(1)

    // 3. Timeout failure -> badge-warning "超时" & tooltip switches to "重试"
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)
    const errorBadge = page.get(probeStatus)
    expect(errorBadge.text()).toBe('keys.endpoints.timeout')
    expect(errorBadge.classes()).toEqual(expect.arrayContaining(['badge', 'badge-warning']))
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.timeout')
    expect(button.attributes('disabled')).toBeUndefined()
    expect(button.attributes('title')).toBe('keys.endpoints.retry')

    // 4. Retry succeeds -> monospace latency & tooltip switches back to "测速"
    await button.trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toMatch(/^\d+ ms$/)
    expect(page.get(probeStatus).classes()).toContain('console-endpoint-latency')
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')
  })

  it('tests a single endpoint without resetting or interfering with other columns', async () => {
    let resolveFirst!: (response: Response) => void
    let resolveSecond!: (response: Response) => void
    fetchProbe
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve }))

    const page = render('https://www.211api.com', 'https://go.211api.com')
    const buttons = page.findAll(probeButton)

    await buttons[0].trigger('click')
    expect(page.findAll(probeStatus).map((n) => n.text())).toEqual(['keys.endpoints.testing', '—'])
    expect(buttons[0].attributes('disabled')).toBeDefined()
    expect(buttons[1].attributes('disabled')).toBeUndefined()

    // Starting column 2 does NOT abort column 1
    await buttons[1].trigger('click')
    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(false)
    expect(page.findAll(probeStatus).map((n) => n.text())).toEqual(['keys.endpoints.testing', 'keys.endpoints.testing'])

    // Column 1 finishes; column 2 stays testing
    resolveFirst(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')

    // Column 2 finishes; column 1 retains its result
    const firstLatency = page.findAll(probeStatus)[0].text()
    resolveSecond(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toBe(firstLatency)
    expect(page.findAll(probeStatus)[1].text()).toMatch(/^\d+ ms$/)
  })

  it('tests all configured endpoints concurrently via the Test All button', async () => {
    let resolveA!: (response: Response) => void
    let resolveB!: (response: Response) => void
    fetchProbe
      .mockImplementationOnce(() => new Promise((resolve) => { resolveA = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveB = resolve }))

    const page = render('https://www.211api.com', 'https://go.211api.com')
    const testAllBtn = page.get(probeAllButton)
    expect(testAllBtn.text()).toContain('keys.endpoints.speedTestAll')

    await testAllBtn.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(2)
    expect(testAllBtn.attributes('disabled')).toBeDefined()
    expect(page.findAll(probeStatus).map((n) => n.text())).toEqual([
      'keys.endpoints.testing',
      'keys.endpoints.testing',
    ])

    resolveA(new Response(null, { status: 200 }))
    await flushPromises()
    expect(testAllBtn.attributes('disabled')).toBeUndefined()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')

    resolveB(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus).every((n) => /^\d+ ms$/.test(n.text()))).toBe(true)
  })

  it('reports redirect or unreadable response and offers retry without treating either as HTTP 200', async () => {
    const redirect = new Response(null, { status: 307 })
    Object.defineProperty(redirect, 'type', { value: 'opaqueredirect' })
    fetchProbe
      .mockResolvedValueOnce(redirect)
      .mockResolvedValueOnce(Response.error())
      .mockResolvedValueOnce(new Response(null, { status: 404 }))
    const page = render('https://api.example.com/v1')
    const button = page.get(probeButton)

    await button.trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.failed')
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.redirected')
    expect(button.attributes('title')).toBe('keys.endpoints.retry')

    await button.trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.failed')
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.unavailable')

    await button.trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toMatch(/^\d+ ms$/)
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.notFound 404')
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')
  })

  it('aborts removed endpoints and drops stale results even after removal and re-add', async () => {
    const base = 'https://api.example.com/v1'
    const custom = { endpoint: 'https://other.example.com/v1', name: 'Other', description: '' }
    let resolveCustom!: (response: Response) => void
    fetchProbe.mockImplementationOnce(() => new Promise((resolve) => { resolveCustom = resolve }))

    const page = render(base, custom)
    await page.findAll(probeButton)[1].trigger('click')
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')

    await page.setProps({ customEndpoints: [] })
    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)

    await page.setProps({ customEndpoints: [custom] })
    resolveCustom(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus).map((n) => n.text())).toEqual(['—', '—'])
  })

  it('copies the full endpoint URL and switches copy button state', async () => {
    const page = render('https://www.211api.com')
    const copyBtn = page.get('[data-test="endpoint-copy"]')
    expect(copyBtn.attributes('title')).toBe('common.copy')

    await copyBtn.trigger('click')
    await flushPromises()
    expect(copyToClipboard).toHaveBeenCalledWith('https://www.211api.com', 'keys.endpoints.copied')
    expect(copyBtn.attributes('title')).toBe('keys.endpoints.copied')
    expect(copyBtn.classes()).toContain('is-copied')
  })
})
