import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { sanitizeUrl } from '@/utils/url'

const TIMEOUT_MS = 6000
const PANEL_HOST = 'www.211api.com'
const EDGE_HOST = 'go.211api.com'

export type ProbeError = 'invalidUrl' | 'privateAddress' | 'mixedContent' | 'timeout' | 'unavailable' | 'redirected'
export type EndpointSpeedState =
  | { kind: 'testing' }
  | { kind: 'response'; ms: number; status: number }
  | { kind: 'error'; reason: ProbeError }

export interface SpeedTestTarget {
  key?: string
  endpoint: string
}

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

function targetKey(target: SpeedTestTarget): string {
  return target.key ?? target.endpoint
}

export function useEndpointSpeedTest(endpoints: () => readonly SpeedTestTarget[]) {
  const results = reactive(new Map<string, EndpointSpeedState>())
  const active = new Map<string, { controller: AbortController; promise: Promise<void> }>()
  const batchRunning = ref(false)
  let batchToken = 0

  function cancelKey(key: string) {
    const probe = active.get(key)
    if (!probe) return
    active.delete(key)
    results.delete(key)
    probe.controller.abort()
  }

  function cancelAll() {
    batchToken += 1
    batchRunning.value = false
    for (const key of [...active.keys()]) {
      cancelKey(key)
    }
  }

  watch(() => endpoints().map(targetKey), (keys) => {
    const keySet = new Set(keys)
    for (const key of [...active.keys()]) {
      if (!keySet.has(key)) cancelKey(key)
    }
    for (const key of [...results.keys()]) {
      if (!keySet.has(key)) results.delete(key)
    }
  }, { flush: 'sync' })
  onBeforeUnmount(cancelAll)

  function test(keyOrEndpoint: string, endpointOverride?: string): Promise<void> {
    const matched = endpoints().find((item) => targetKey(item) === keyOrEndpoint)
    const key = matched ? targetKey(matched) : keyOrEndpoint
    const endpoint = endpointOverride ?? matched?.endpoint ?? keyOrEndpoint

    const existing = active.get(key)
    if (existing) return existing.promise

    const url = probeTarget(endpoint)
    if (typeof url === 'string') {
      results.set(key, { kind: 'error', reason: url })
      return Promise.resolve()
    }

    const controller = new AbortController()
    const probe = { controller, promise: Promise.resolve() }
    const promise = (async () => {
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
        if (active.get(key) !== probe) return
        if (response.type === 'opaqueredirect') {
          results.set(key, { kind: 'error', reason: 'redirected' })
        } else if (response.status > 0) {
          results.set(key, { kind: 'response', ms, status: response.status })
        } else {
          results.set(key, { kind: 'error', reason: 'unavailable' })
        }
      } catch {
        if (active.get(key) !== probe) return
        results.set(key, { kind: 'error', reason: controller.signal.aborted ? 'timeout' : 'unavailable' })
      } finally {
        window.clearTimeout(timer)
        if (active.get(key) === probe) active.delete(key)
      }
    })()

    probe.promise = promise
    active.set(key, probe)
    results.set(key, { kind: 'testing' })
    return promise
  }

  async function testAll() {
    if (isTestingAll.value) return
    const list = endpoints()
    if (!list.length) return
    const token = ++batchToken
    batchRunning.value = true
    try {
      await Promise.all(list.map((item) => test(targetKey(item), item.endpoint)))
    } finally {
      if (batchToken === token) {
        batchRunning.value = false
      }
    }
  }

  const isTestingAny = computed(() =>
    endpoints().some((item) => results.get(targetKey(item))?.kind === 'testing')
  )
  const isTestingAll = computed(() => {
    const list = endpoints()
    if (!list.length) return false
    return batchRunning.value || list.every((item) => results.get(targetKey(item))?.kind === 'testing')
  })

  return { results, test, testAll, isTestingAny, isTestingAll }
}
