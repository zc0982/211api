// @vitest-environment-options {"url": "https://www.211api.com"}
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ConsoleEndpointBar from '../ConsoleEndpointBar.vue'
import { buildEndpointRowKeys } from '@/composables/useEndpointSpeedTest'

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
const gatewayMissingKey = {
  code: 'API_KEY_REQUIRED',
  message: 'API key is required in Authorization header (Bearer scheme), x-api-key header, or x-goog-api-key header',
}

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
    ['http://go.211api.com/v1///', 'https://go.211api.com/health', 204],
    ['https://211api.com/', 'https://www.211api.com/health', 200],
    ['https://api.example.com/', 'https://api.example.com/v1/models', 200],
    ['https://api.example.com/openai/v1///?key=test-only#anchor', 'https://api.example.com/openai/v1/models', 204],
    ['https://api.example.com/gemini/v1beta', 'https://api.example.com/gemini/v1beta/models', 200],
    ['https://api.example.com/tenant/models/', 'https://api.example.com/tenant/models', 200],
    ['https://go.211api.com/backend-api/codex', 'https://go.211api.com/backend-api/codex/models', 200],
  ])('probes %s directly, without sending credentials or following redirects (200/204 succeeds)', async (endpoint, url, status) => {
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
    expect(page.get(probeStatus).classes()).toContain('console-endpoint-latency')
    expect(page.find(probeHint).exists()).toBe(false)
    expect(page.get(probeButton).attributes('title')).toBe('keys.endpoints.speedTest')
    expect(page.get(probeResult).text()).toBe(`keys.endpoints.probe.response ${status}`)
  })

  it.each([
    ['gateway missing-key JSON', () => Response.json(gatewayMissingKey, { status: 401 }), 'authRequiredHint'],
    ['different code', () => Response.json({ code: 'API_KEY_DISABLED' }, { status: 401 }), 'unauthorizedHint'],
    ['missing code', () => Response.json({ message: 'Auth required' }, { status: 401 }), 'unauthorizedHint'],
    ['empty body', () => new Response(null, { status: 401 }), 'unauthorizedHint'],
    ['malformed JSON', () => new Response('{"code":"API_KEY_REQUIRED"', { status: 401 }), 'unauthorizedHint'],
    ['unreadable body', () => new Response(new ReadableStream({
      start(stream) { stream.error(new TypeError('Body read failed')) },
    }), { status: 401 }), 'unauthorizedHint'],
    ['Basic HTML', () => new Response('<h1>API_KEY_REQUIRED</h1>', {
      status: 401,
      headers: { 'Content-Type': 'text/html', 'WWW-Authenticate': 'Basic realm="Test"' },
    }), 'unauthorizedHint'],
  ])('shows the appropriate responded hint for a /models 401 with %s', async (_case, makeResponse, hint) => {
    fetchProbe.mockResolvedValueOnce(makeResponse())
    const page = render('', { endpoint: 'https://api.example.com/v1', name: '兼容线路' })
    const button = page.get(probeButton)

    await button.trigger('click')
    await flushPromises()

    expect(fetchProbe).toHaveBeenCalledWith('https://api.example.com/v1/models', expect.any(Object))
    const status = page.get(probeStatus)
    expect(status.text()).toMatch(/^\d+ ms$/)
    expect(status.classes()).toContain('console-endpoint-latency')
    expect(status.classes()).not.toContain('badge-warning')
    expect(page.get(probeHint).text()).toBe(`keys.endpoints.${hint}`)
    expect(button.attributes('title')).toBe('keys.endpoints.speedTest')
    expect(button.attributes('aria-label')).toContain('keys.endpoints.speedTest')
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.response 401')
  })

  it('falls back on the original deadline when a /models 401 body stalls, keeping the header latency', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] })
    fetchProbe.mockImplementationOnce(async (_url, init) => {
      await new Promise((resolve) => setTimeout(resolve, 37))
      return new Response(new ReadableStream({
        start(stream) {
          init?.signal?.addEventListener('abort', () => stream.error(init.signal?.reason), { once: true })
        },
      }), { status: 401 })
    })
    const page = render('https://api.example.com/v1')
    await page.get(probeButton).trigger('click')

    await vi.advanceTimersByTimeAsync(5999)
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.testing')
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)
    expect(page.get(probeStatus).text()).toBe('37 ms')
    expect(page.get(probeHint).text()).toBe('keys.endpoints.unauthorizedHint')
  })

  it('discards a /models 401 body that resolves after the target was replaced', async () => {
    let finishBody!: () => void
    const stream = new ReadableStream({
      start(controller) {
        finishBody = () => {
          controller.enqueue(new TextEncoder().encode(JSON.stringify(gatewayMissingKey)))
          controller.close()
        }
      },
    })
    fetchProbe
      .mockResolvedValueOnce(new Response(stream, { status: 401 }))
      .mockResolvedValueOnce(new Response(null, { status: 200 }))
    const page = render('https://old.example.com/v1')
    await page.get(probeButton).trigger('click')
    await flushPromises()
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.testing')

    await page.setProps({ apiBaseUrl: 'https://new.example.com/v1' })
    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)
    await page.get(probeButton).trigger('click')
    await flushPromises()
    const newLatency = page.get(probeStatus).text()

    finishBody()
    await flushPromises()
    expect(newLatency).toMatch(/^\d+ ms$/)
    expect(page.get(probeStatus).text()).toBe(newLatency)
    expect(page.find(probeHint).exists()).toBe(false)
  })

  it('still treats 401 on built-in /health probe as failure with HTTP 401 warning badge and retry tooltip', async () => {
    const response = Response.json(gatewayMissingKey, { status: 401 })
    const readBody = vi.spyOn(response, 'json')
    fetchProbe.mockResolvedValueOnce(response)
    const page = render('https://go.211api.com')
    const button = page.get(probeButton)

    await button.trigger('click')
    await flushPromises()

    expect(fetchProbe).toHaveBeenCalledWith('https://go.211api.com/health', expect.any(Object))
    expect(readBody).not.toHaveBeenCalled()
    const badge = page.get(probeStatus)
    expect(badge.text()).toBe('HTTP 401')
    expect(badge.classes()).toEqual(expect.arrayContaining(['badge', 'badge-warning']))
    expect(page.get(probeHint).text()).toBe('keys.endpoints.probe.response 401')
    expect(button.attributes('title')).toBe('keys.endpoints.retry')
  })

  it.each([
    [404, 'HTTP 404', 'keys.endpoints.probe.notFound 404'],
    [503, 'HTTP 503', 'keys.endpoints.probe.serverError 503'],
  ])('treats HTTP %s as failure with warning badge, visible 12px hint, and retry tooltip', async (status, badgeText, expectedHint) => {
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

  it('builds collision-free structured row keys even with colons, quotes, brackets, and duplicate entries', () => {
    const u1 = 'https://a.example.com/v1/'
    const u2 = 'https://c.example.com/v1/'
    const keyed = buildEndpointRowKeys([
      { name: 'A', endpoint: `${u1}:${u2}`, isDefault: false },
      { name: `A:${u1}`, endpoint: u2, isDefault: false },
      { name: 'A","B', endpoint: 'https://x.example.com/v1', isDefault: false },
      { name: 'A', endpoint: 'B","https://x.example.com/v1', isDefault: false },
      { name: '同名', endpoint: u1, isDefault: false },
      { name: '同名', endpoint: u1, isDefault: false },
    ])
    expect(new Set(keyed.map((i) => i.key)).size).toBe(keyed.length)
  })

  it('cancels in-flight probe and never writes old latency to new URL on ambiguous-colon config replacement', async () => {
    const u1 = 'https://a.example.com/v1/'
    const u2 = 'https://c.example.com/v1/'
    let resolveOld!: (response: Response) => void
    fetchProbe
      .mockImplementationOnce(() => new Promise((resolve) => { resolveOld = resolve }))
      .mockResolvedValueOnce(new Response(null, { status: 200 }))

    const page = render('', { name: 'A', endpoint: `${u1}:${u2}` })
    await page.get(probeButton).trigger('click')
    expect(page.get(probeStatus).text()).toBe('keys.endpoints.testing')
    expect(page.get(probeButton).attributes('disabled')).toBeDefined()

    // Replace same slot with a colon-shifted (name, endpoint) pair that previously collided
    await page.setProps({
      customEndpoints: [{ name: `A:${u1}`, endpoint: u2, description: '' }],
    })

    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)
    expect(page.get(probeStatus).text()).toBe('—')
    expect(page.get(probeButton).attributes('disabled')).toBeUndefined()

    // Late resolution of old request MUST NOT attach to the new URL
    resolveOld(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.get(probeStatus).text()).toBe('—')

    // Clicking now probes the new URL cleanly
    await page.get(probeButton).trigger('click')
    await flushPromises()
    expect(fetchProbe).toHaveBeenCalledTimes(2)
    expect(fetchProbe.mock.calls[1][0]).toBe('https://c.example.com/v1/models')
    expect(page.get(probeStatus).text()).toMatch(/^\d+ ms$/)
  })

  it('preserves finished results and keeps in-flight probes running when endpoints are only reordered', async () => {
    const epA = { name: '线路 A', endpoint: 'https://a.example.com/v1', description: '' }
    const epB = { name: '线路 B', endpoint: 'https://b.example.com/v1', description: '' }
    const epC = { name: '线路 C', endpoint: 'https://c.example.com/v1', description: '' }
    let resolveB!: (response: Response) => void
    fetchProbe
      .mockResolvedValueOnce(new Response(null, { status: 200 }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveB = resolve }))

    const page = render('', epA, epB, epC)
    const bolts = page.findAll(probeButton)

    // Finish A, leave B in-flight
    await bolts[0].trigger('click')
    await flushPromises()
    const latencyA = page.findAll(probeStatus)[0].text()
    expect(latencyA).toMatch(/^\d+ ms$/)

    await bolts[1].trigger('click')
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')

    // Move C to first position -> [C, A, B]
    await page.setProps({ customEndpoints: [epC, epA, epB] })

    // B's in-flight request MUST NOT be aborted; A keeps its latency; C stays idle
    expect(fetchProbe.mock.calls[1][1]?.signal?.aborted).toBe(false)
    expect(page.findAll(probeStatus).map((n) => n.text())).toEqual(['—', latencyA, 'keys.endpoints.testing'])

    // Resolving B updates B at its new position (index 2)
    resolveB(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toBe('—')
    expect(page.findAll(probeStatus)[1].text()).toBe(latencyA)
    expect(page.findAll(probeStatus)[2].text()).toMatch(/^\d+ ms$/)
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

    await buttons[0].trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(1)
    expect(buttons[0].attributes('disabled')).toBeDefined()
    expect(buttons[1].attributes('disabled')).toBeUndefined()
    expect(page.findAll(probeStatus).map((n) => n.text())).toEqual(['keys.endpoints.testing', '—'])

    await buttons[1].trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(2)
    expect(buttons[1].attributes('disabled')).toBeDefined()

    resolvePrimary(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')

    resolveAlias(new Response(null, { status: 503 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('HTTP 503')
    expect(page.findAll(probeHint)).toHaveLength(1)

    await copies[0].trigger('click')
    await flushPromises()
    expect(copies[0].classes()).toContain('is-copied')
    expect(copies[1].classes()).not.toContain('is-copied')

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

    await bolts[1].trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(1)
    expect(testAllBtn.attributes('disabled')).toBeUndefined()

    await testAllBtn.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(2)
    expect(testAllBtn.attributes('disabled')).toBeDefined()
    expect(testAllBtn.attributes('aria-busy')).toBe('true')

    resolveFast(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeStatus)[0].text()).toMatch(/^\d+ ms$/)
    expect(page.findAll(probeStatus)[1].text()).toBe('keys.endpoints.testing')
    expect(testAllBtn.attributes('disabled')).toBeDefined()
    expect(testAllBtn.attributes('aria-busy')).toBe('true')

    await testAllBtn.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(2)

    resolveSlow(new Response(null, { status: 200 }))
    await flushPromises()
    expect(testAllBtn.attributes('disabled')).toBeUndefined()
    expect(testAllBtn.attributes('aria-busy')).toBeUndefined()
    expect(page.findAll(probeStatus).every((n) => /^\d+ ms$/.test(n.text()))).toBe(true)
  })

  it('reports 302 redirect and unreadable response with explicit badges and visible hints', async () => {
    const redirect = new Response(null, { status: 302 })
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
