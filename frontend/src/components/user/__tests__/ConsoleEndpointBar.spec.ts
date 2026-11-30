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
const probeHint = '[data-test="endpoint-speed-hint"]'
const probeResult = '[data-test="endpoint-speed-result"]'
const copyButton = 'button[data-test="endpoint-copy"]'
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

  it('renders dynamically for 1, 2, 3, and 11 configured endpoints with real names and URLs', () => {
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

    const eleven = render(
      'https://www.211api.com',
      ...Array.from({ length: 10 }, (_, i) => ({
        endpoint: `https://edge-${i + 1}.example.com/v1`,
        name: i === 9 ? '' : `自定义线路 ${i + 1}`,
      })),
    )
    expect(eleven.findAll(columnSelector)).toHaveLength(11)
    expect(eleven.get('.console-endpoint-list').attributes('data-count')).toBe('11')
    expect(eleven.findAll('.console-endpoint-name')[0].text()).toBe('keys.endpoints.primary')
    expect(eleven.findAll('.console-endpoint-name')[10].text()).toBe('keys.endpoints.fallbackName 10')
  })

  it.each([
    ['https://go.211api.com', 'https://go.211api.com/health', 200],
    ['http://go.211api.com/v1///', 'https://go.211api.com/health', 200],
    ['https://211api.com/', 'https://www.211api.com/health', 200],
    ['https://api.example.com/', 'https://api.example.com/v1/models', 200],
    ['https://api.example.com/openai/v1///?key=test-only#anchor', 'https://api.example.com/openai/v1/models', 200],
    ['https://api.example.com/gemini/v1beta', 'https://api.example.com/gemini/v1beta/models', 200],
    ['https://api.example.com/tenant/models/', 'https://api.example.com/tenant/models', 200],
    ['https://go.211api.com/backend-api/codex', 'https://go.211api.com/backend-api/codex/models', 200],
  ])('probes %s directly, without sending credentials or following redirects (2xx succeeds)', async (endpoint, url, status) => {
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
    expect(page.find(probeHint).exists()).toBe(false)
    expect(page.get(probeResult).text()).toBe(`keys.endpoints.probe.response ${status}`)
  })

  it.each([
    [401, 'HTTP 401', 'keys.endpoints.probe.response 401'],
    [404, 'HTTP 404', 'keys.endpoints.probe.notFound 404'],
    [503, 'HTTP 503', 'keys.endpoints.probe.serverError 503'],
  ])('treats non-2xx HTTP %s as failure with warning badge, visible 12px hint, and retry tooltip', async (status, badgeText, expectedHint) => {
    fetchProbe.mockResolvedValueOnce(new Response(null, { status }))
    const page = render('https://api.example.com/v1')
    const button = page.get(probeButton)

    await button.trigger('click')
    await flushPromises()

    const badge = page.get(probeStatus)
    expect(badge.text()).toBe(badgeText)
    expect(badge.classes()).toEqual(expect.arrayContaining(['badge', 'badge-warning']))
    expect(page.get(probeHint).text()).toBe(expectedHint)
    expect(button.attributes('title')).toBe('keys.endpoints.retry')
    expect(button.attributes('aria-label')).toContain('keys.endpoints.retry')
    expect(button.attributes('aria-label')).toContain('https://api.example.com/v1')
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
  ])('reports unusable target %s with explicit error badge, visible hint, and retry tooltip', async (endpoint, reason) => {
    const page = render(endpoint)
    const button = page.get(probeButton)
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')

    await button.trigger('click')

    expect(fetchProbe).not.toHaveBeenCalled()
    expect(page.get(probeStatus).text()).toBe(`keys.endpoints.errorBadge.${reason}`)
    expect(page.get(probeStatus).classes()).toEqual(expect.arrayContaining(['badge', 'badge-warning']))
    expect(page.get(probeHint).text()).toBe(`keys.endpoints.probe.${reason}`)
    expect(page.get(probeResult).text()).toBe(`keys.endpoints.probe.${reason}`)
    expect(button.attributes('title')).toBe('keys.endpoints.retry')
  })

  it('isolates two columns that share the exact same URL under different names', async () => {
    let resolvePrimary!: (response: Response) => void
    let resolveAlias!: (response: Response) => void
    fetchProbe
      .mockImplementationOnce(() => new Promise((resolve) => { resolvePrimary = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveAlias = resolve }))

    const sharedUrl = 'https://api.example.com/v1'
    const page = render(sharedUrl, { endpoint: sharedUrl, name: '主线路别名' })
    const buttons = page.findAll(probeButton)
    const copies = page.findAll(copyButton)

    // Clicking column 0 only tests and disables column 0; column 1 stays idle & enabled
    await buttons[0].trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(1)
    expect(buttons[0].attributes('disabled')).toBeDefined()
    expect(buttons[1].attributes('disabled')).toBeUndefined()
    expect(page.findAll(probeStatus).map((n) => n.text())).toEqual(['keys.endpoints.testing', '—'])

    // Clicking column 1 starts a separate request for column 1
    await buttons[1].trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(2)
    expect(buttons[1].attributes('disabled')).toBeDefined()

    // Column 0 resolves 200; column 1 stays testing
    resolvePrimary(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')

    // Column 1 resolves 503; column 0 keeps its 200 latency
    resolveAlias(new Response(null, { status: 503 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('HTTP 503')
    expect(page.findAll(probeHint)).toHaveLength(1)

    // Copying column 0 only marks column 0 as copied
    await copies[0].trigger('click')
    await flushPromises()
    expect(copies[0].classes()).toContain('is-copied')
    expect(copies[1].classes()).not.toContain('is-copied')

    // Test All fires independent requests for both duplicate-URL columns
    fetchProbe.mockResolvedValue(new Response(null, { status: 200 }))
    await page.get(probeAllButton).trigger('click')
    await flushPromises()
    expect(fetchProbe).toHaveBeenCalledTimes(4)
  })

  it('gives distinct aria-labels containing name and URL when two endpoints share the same name', async () => {
    fetchProbe.mockResolvedValueOnce(new Response(null, { status: 503 }))
    const page = render(
      '',
      { endpoint: 'https://api.example.com/alt-a', name: '同名线路' },
      { endpoint: 'https://api.example.com/alt-b', name: '同名线路' },
    )
    const bolts = page.findAll(probeButton)
    const copies = page.findAll(copyButton)

    expect(bolts[0].attributes('aria-label')).toBe('keys.endpoints.speedTest 同名线路 https://api.example.com/alt-a')
    expect(bolts[1].attributes('aria-label')).toBe('keys.endpoints.speedTest 同名线路 https://api.example.com/alt-b')
    expect(copies[0].attributes('aria-label')).toBe('keys.copyToClipboard 同名线路 https://api.example.com/alt-a')
    expect(copies[1].attributes('aria-label')).toBe('keys.copyToClipboard 同名线路 https://api.example.com/alt-b')

    await bolts[0].trigger('click')
    await flushPromises()
    expect(bolts[0].attributes('aria-label')).toBe('keys.endpoints.retry 同名线路 https://api.example.com/alt-a')

    await copies[0].trigger('click')
    await flushPromises()
    expect(copies[0].attributes('aria-label')).toBe('keys.endpoints.copiedHint 同名线路 https://api.example.com/alt-a')
  })

  it('transitions through all four states: idle, testing (disabled), timeout badge + hint + retry, then 2xx latency', async () => {
    vi.useFakeTimers()
    fetchProbe
      .mockImplementationOnce((_url, init) => new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason))
      }))
      .mockResolvedValueOnce(new Response(null, { status: 200 }))

    const page = render('https://api.example.com/v1')
    const button = page.get(probeButton)

    expect(page.get(probeStatus).text()).toBe('—')
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')
    expect(button.attributes('disabled')).toBeUndefined()

    await button.trigger('click')
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.testing')
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.testing')
    expect(button.attributes('disabled')).toBeDefined()
    await button.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)
    const errorBadge = page.get(probeStatus)
    expect(errorBadge.text()).toBe('keys.endpoints.errorBadge.timeout')
    expect(errorBadge.classes()).toEqual(expect.arrayContaining(['badge', 'badge-warning']))
    expect(page.get(probeHint).text()).toBe('keys.endpoints.probe.timeout')
    expect(button.attributes('disabled')).toBeUndefined()
    expect(button.attributes('title')).toBe('keys.endpoints.retry')

    await button.trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toMatch(/^\d+ ms$/)
    expect(page.get(probeStatus).classes()).toContain('console-endpoint-latency')
    expect(page.find(probeHint).exists()).toBe(false)
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')
  })

  it('keeps Test All disabled and aria-busy until the entire batch (including joined slow probes) finishes', async () => {
    let resolveFast!: (response: Response) => void
    let resolveSlow!: (response: Response) => void
    fetchProbe
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSlow = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFast = resolve }))

    const page = render('https://www.211api.com', 'https://go.211api.com')
    const bolts = page.findAll(probeButton)
    const testAllBtn = page.get(probeAllButton)

    // Start slow column B first; Test All is still enabled to trigger remaining column A
    await bolts[1].trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(1)
    expect(testAllBtn.attributes('disabled')).toBeUndefined()

    // Click Test All: starts fast column A and joins in-flight slow column B (no duplicate fetch)
    await testAllBtn.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(2)
    expect(testAllBtn.attributes('disabled')).toBeDefined()
    expect(testAllBtn.attributes('aria-busy')).toBe('true')

    // Fast column A finishes while slow column B is still running -> Test All MUST remain disabled
    resolveFast(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')
    expect(testAllBtn.attributes('disabled')).toBeDefined()
    expect(testAllBtn.attributes('aria-busy')).toBe('true')

    // Clicking Test All while disabled is a no-op
    await testAllBtn.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(2)

    // Slow column B finishes -> whole batch complete -> Test All re-enables
    resolveSlow(new Response(null, { status: 200 }))
    await flushPromises()
    expect(testAllBtn.attributes('disabled')).toBeUndefined()
    expect(testAllBtn.attributes('aria-busy')).toBeUndefined()
    expect(page.findAll(probeStatus).every((n) => /^\d+ ms$/.test(n.text()))).toBe(true)
  })

  it('reports redirect or unreadable response with explicit badges and visible hints', async () => {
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
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.errorBadge.redirected')
    expect(page.get(probeHint).text()).toBe('keys.endpoints.probe.redirected')
    expect(button.attributes('title')).toBe('keys.endpoints.retry')

    await button.trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.errorBadge.unavailable')
    expect(page.get(probeHint).text()).toBe('keys.endpoints.probe.unavailable')

    await button.trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toBe('HTTP 404')
    expect(page.get(probeHint).text()).toBe('keys.endpoints.probe.notFound 404')
    expect(button.attributes('title')).toBe('keys.endpoints.retry')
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
    const btn = page.get(copyButton)
    expect(btn.attributes('title')).toBe('common.copy')

    await btn.trigger('click')
    await flushPromises()
    expect(copyToClipboard).toHaveBeenCalledWith('https://www.211api.com', 'keys.endpoints.copied')
    expect(btn.attributes('title')).toBe('keys.endpoints.copied')
    expect(btn.classes()).toContain('is-copied')
  })
})
