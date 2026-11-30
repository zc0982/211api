import { computed, onBeforeUnmount, reactive, watch } from 'vue'
import { sanitizeUrl } from '@/utils/url'

const TIMEOUT_MS = 6000
const PANEL_HOST = 'www.211api.com'
const EDGE_HOST = 'go.211api.com'

type ProbeError = 'invalidUrl' | 'privateAddress' | 'mixedContent' | 'timeout' | 'unavailable' | 'redirected'
export type EndpointSpeedState =
  | { kind: 'testing' }
  | { kind: 'response'; ms: number; status: number }
  | { kind: 'error'; reason: ProbeError }

function isPublicHost(hostname: string): boolean {
  const host = hostname.replace(/\.$/, '')
  // URL has already expanded shortened, decimal and hexadecimal IPv4 forms.
  if (/^\d+\.\d+\.\d+\.\d+$/.test(host)) {
    const [first, second] = host.split('.').map(Number)
    return first > 0 && first < 224 && first !== 10 && first !== 127 &&
      !(first === 100 && second >= 64 && second <= 127) &&
      !(first === 169 && second === 254) && !(first === 172 && second >= 16 && second <= 31) &&
      !(first === 192 && second === 168) && !(first === 198 && (second === 18 || second === 19))
  }
  if (host.startsWith('[')) return /^\[[23][0-9a-f]{3}:/.test(host)
  return host.includes('.') && host !== 'home.arpa' && !/\.(localhost|local|internal|lan|home\.arpa)$/.test(host)
}

function probeTarget(endpoint: string): URL | ProbeError {
  const sanitized = sanitizeUrl(endpoint)
  if (!sanitized) return 'invalidUrl'
  const url = new URL(sanitized)
  if (url.username || url.password) return 'invalidUrl'

  const path = url.pathname.replace(/\/+$/, '')
  const isBuiltIn = !url.port && ['211api.com', PANEL_HOST, EDGE_HOST].includes(url.hostname)
  if (isBuiltIn && ['', '/v1', '/v1beta', '/health'].includes(path)) {
    url.protocol = 'https:'
    if (url.hostname === '211api.com') url.hostname = PANEL_HOST
    url.pathname = '/health'
  } else {
    url.pathname = path.endsWith('/models') ? path : `${path || '/v1'}/models`
  }

  if (url.origin !== window.location.origin && !isPublicHost(url.hostname)) return 'privateAddress'
  if (window.location.protocol === 'https:' && url.protocol !== 'https:') return 'mixedContent'
  url.search = ''
  url.hash = ''
  return url
}

export function useEndpointSpeedTest(endpoints: () => readonly { endpoint: string }[]) {
  const results = reactive(new Map<string, EndpointSpeedState>())
  const active = new Map<string, { controller: AbortController }>()

  function cancelEndpoint(endpoint: string) {
    const probe = active.get(endpoint)
    if (!probe) return
    active.delete(endpoint)
    results.delete(endpoint)
    probe.controller.abort()
  }

  function cancelAll() {
    for (const endpoint of [...active.keys()]) {
      cancelEndpoint(endpoint)
    }
  }

  watch(() => endpoints().map(({ endpoint }) => endpoint), (urls) => {
    const urlSet = new Set(urls)
    for (const endpoint of [...active.keys()]) {
      if (!urlSet.has(endpoint)) cancelEndpoint(endpoint)
    }
    for (const endpoint of [...results.keys()]) {
      if (!urlSet.has(endpoint)) results.delete(endpoint)
    }
  }, { flush: 'sync' })
  onBeforeUnmount(cancelAll)

  async function test(endpoint: string) {
    if (active.has(endpoint)) return
    const url = probeTarget(endpoint)
    if (typeof url === 'string') {
      results.set(endpoint, { kind: 'error', reason: url })
      return
    }

    const controller = new AbortController()
    const probe = { controller }
    active.set(endpoint, probe)
    results.set(endpoint, { kind: 'testing' })
    const timer = window.setTimeout(() => controller.abort(), TIMEOUT_MS)
    const start = performance.now()
    try {
      // A redirect can lead to a different origin or a URL with credentials or
      // query parameters. Only measure a response from the selected target.
      const response = await fetch(url.href, {
        method: 'GET',
        mode: 'cors',
        credentials: 'omit',
        cache: 'no-store',
        redirect: 'manual',
        referrerPolicy: 'no-referrer',
        signal: controller.signal,
      })
      const ms = Math.max(1, Math.round(performance.now() - start))
      void response.body?.cancel().catch(() => { /* The connection may already be closed. */ })
      if (active.get(endpoint) !== probe) return
      if (response.type === 'opaqueredirect') {
        results.set(endpoint, { kind: 'error', reason: 'redirected' })
      } else if (response.status > 0) {
        results.set(endpoint, { kind: 'response', ms, status: response.status })
      } else {
        results.set(endpoint, { kind: 'error', reason: 'unavailable' })
      }
    } catch {
      if (active.get(endpoint) !== probe) return
      results.set(endpoint, { kind: 'error', reason: controller.signal.aborted ? 'timeout' : 'unavailable' })
    } finally {
      window.clearTimeout(timer)
      if (active.get(endpoint) === probe) active.delete(endpoint)
    }
  }

  async function testAll() {
    const unique = [...new Set(endpoints().map(({ endpoint }) => endpoint))]
    await Promise.all(unique.map((endpoint) => test(endpoint)))
  }

  const isTestingAny = computed(() =>
    endpoints().some(({ endpoint }) => results.get(endpoint)?.kind === 'testing')
  )
  const isTestingAll = computed(() => {
    const list = endpoints()
    return list.length > 0 && list.every(({ endpoint }) => results.get(endpoint)?.kind === 'testing')
  })

  return { results, test, testAll, isTestingAny, isTestingAll }
}
