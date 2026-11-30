// @vitest-environment-options {"url": "https://www.211api.com"}
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ConsoleEndpointBar from '../ConsoleEndpointBar.vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: { status: number }) => params ? `${key} ${params.status}` : key,
  }),
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: vi.fn() }),
}))

const probeButton = 'button[data-test="endpoint-speed-test"]'
const probeResult = '[data-test="endpoint-speed-result"]'

describe('ConsoleEndpointBar speed test', () => {
  let wrapper: VueWrapper | undefined
  const fetchProbe = vi.fn<typeof fetch>()

  function render(...endpoints: string[]) {
    const [apiBaseUrl, ...custom] = endpoints
    wrapper = mount(ConsoleEndpointBar, {
      props: {
        apiBaseUrl,
        customEndpoints: custom.map((endpoint) => ({ endpoint, name: 'Custom', description: '' })),
      },
    })
    return wrapper
  }

  beforeEach(() => {
    fetchProbe.mockReset()
    vi.stubGlobal('fetch', fetchProbe)
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    vi.unstubAllGlobals()
    vi.useRealTimers()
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
  ])('reports unusable target %s before making a request', async (endpoint, reason) => {
    const page = render(endpoint)
    await page.get(probeButton).trigger('click')

    expect(fetchProbe).not.toHaveBeenCalled()
    expect(page.get(probeResult).text()).toBe(`keys.endpoints.probe.${reason}`)
  })

  it('offers a retry after a browser error without assuming the service is offline', async () => {
    fetchProbe.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(new Response(null, { status: 404 }))
    const page = render('https://api.example.com/v1')
    await page.get(probeButton).trigger('click')
    await flushPromises()
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.unavailable')
    await page.get(probeButton).trigger('click')
    await flushPromises()
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.notFound 404')
  })

  it('reports a redirect or an unreadable response without treating either as HTTP 200', async () => {
    const redirect = new Response(null, { status: 307 })
    Object.defineProperty(redirect, 'type', { value: 'opaqueredirect' })
    fetchProbe.mockResolvedValueOnce(redirect).mockResolvedValueOnce(Response.error())
    const page = render('https://api.example.com/v1')
    await page.get(probeButton).trigger('click')
    await flushPromises()
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.redirected')
    await page.get(probeButton).trigger('click')
    await flushPromises()
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.unavailable')
  })

  it('aborts after six seconds and ignores a duplicate click while testing', async () => {
    vi.useFakeTimers()
    fetchProbe.mockImplementation((_url, init) => new Promise((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(init.signal?.reason))
    }))
    const page = render('https://api.example.com/v1')
    const button = page.get(probeButton)
    await button.trigger('click')
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.testing')
    expect(button.attributes('disabled')).toBeDefined()
    await button.trigger('click')
    expect(fetchProbe).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(6000)

    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)
    expect(page.get(probeResult).text()).toBe('keys.endpoints.probe.timeout')
    expect(button.attributes('disabled')).toBeUndefined()
  })

  it('cancels the previous request on target switch and drops stale results even after removal and re-add', async () => {
    const base = 'https://api.example.com/v1'
    const custom = { endpoint: 'https://other.example.com/v1', name: 'Other', description: '' }
    let resolveOld!: (response: Response) => void
    let resolveNew!: (response: Response) => void
    fetchProbe
      .mockImplementationOnce(() => new Promise((resolve) => { resolveOld = resolve }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveNew = resolve }))
    const page = render(base, custom.endpoint)
    await page.findAll(probeButton)[0].trigger('click')
    await page.findAll(probeButton)[1].trigger('click')
    expect(fetchProbe.mock.calls[0][1]?.signal?.aborted).toBe(true)
    resolveOld(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeResult).map((node) => node.text())).toEqual(['', 'keys.endpoints.probe.testing'])

    await page.setProps({ customEndpoints: [] })
    expect(fetchProbe.mock.calls[1][1]?.signal?.aborted).toBe(true)
    await page.setProps({ customEndpoints: [custom] })
    resolveNew(new Response(null, { status: 200 }))
    await flushPromises()
    expect(page.findAll(probeResult).map((node) => node.text())).toEqual(['', ''])
  })
})
