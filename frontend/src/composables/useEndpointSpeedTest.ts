import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { sanitizeUrl } from '@/utils/url'

const TIMEOUT_MS = 6000
const PANEL_HOST = 'www.211api.com'
const EDGE_HOST = 'go.211api.com'

export type ProbeType = 'health' | 'models'
export type ProbeError = 'invalidUrl' | 'privateAddress' | 'mixedContent' | 'timeout' | 'unavailable' | 'redirected'
export type EndpointSpeedState =
  | { kind: 'testing'; endpoint: string }
  | { kind: 'response'; endpoint: string; ms: number; status: number; probeType: ProbeType; apiKeyRequired?: true }
  | { kind: 'error'; endpoint: string; reason: ProbeError }

export interface SpeedTestTarget {
  key?: string
  endpoint: string
}

export function buildEndpointRowKeys<T extends { name: string; endpoint: string; isDefault?: boolean }>(
  items: readonly T[]
): Array<T & { key: string }> {
  const seen = new Map<string, number>()
  return items.map((item) => {
    const role = item.isDefault ? 'default' : 'custom'
    const baseKey = JSON.stringify([role, item.name, item.endpoint])
    const occurrence = seen.get(baseKey) ?? 0
    seen.set(baseKey, occurrence + 1)
    return {
      ...item,
      key: JSON.stringify([role, item.name, item.endpoint, occurrence]),
    }
  })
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

function probeTarget(endpoint: string): { url: URL; probeType: ProbeType } | ProbeError {
  const sanitized = sanitizeUrl(endpoint)
  if (!sanitized) return 'invalidUrl'
  const url = new URL(sanitized)
  if (url.username || url.password) return 'invalidUrl'

  const path = url.pathname.replace(/\/+$/, '')
  const isBuiltIn = !url.port && ['211api.com', PANEL_HOST, EDGE_HOST].includes(url.hostname)
  let probeType: ProbeType
  if (isBuiltIn && ['', '/v1', '/v1beta', '/health'].includes(path)) {
    url.protocol = 'https:'
    if (url.hostname === '211api.com') url.hostname = PANEL_HOST
    url.pathname = '/health'
    probeType = 'health'
  } else {
    url.pathname = path.endsWith('/models') ? path : `${path || '/v1'}/models`
    probeType = 'models'
  }

  if (url.origin !== window.location.origin && !isPublicHost(url.hostname)) return 'privateAddress'
  if (window.location.protocol === 'https:' && url.protocol !== 'https:') return 'mixedContent'
  url.search = ''
  url.hash = ''
  return { url, probeType }
}

function targetKey(target: SpeedTestTarget): string {
  return target.key ?? target.endpoint
}

async function hasMissingApiKeyCode(response: Response): Promise<boolean> {
  try {
    const body: unknown = await response.json()
    return body !== null && typeof body === 'object' && 'code' in body && body.code === 'API_KEY_REQUIRED'
  } catch {
    // A 401 still counts as a response when its body is invalid or unreadable.
    return false
  }
}

export function useEndpointSpeedTest(endpoints: () => readonly SpeedTestTarget[]) {
  const results = reactive(new Map<string, EndpointSpeedState>())
  const active = new Map<string, { controller: AbortController; endpoint: string; promise: Promise<void> }>()
  const batchRunning = ref(false)
  let batchToken = 0

  function currentTargetMatches(key: string, endpoint: string): boolean {
    return endpoints().some((item) => targetKey(item) === key && item.endpoint === endpoint)
  }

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

  watch(
    () => endpoints().map((item) => [targetKey(item), item.endpoint] as const),
    (entries) => {
      const currentMap = new Map(entries)
      for (const [key, probe] of [...active.entries()]) {
        if (!currentMap.has(key) || currentMap.get(key) !== probe.endpoint) {
          cancelKey(key)
        }
      }
      for (const [key, state] of [...results.entries()]) {
        if (!currentMap.has(key) || currentMap.get(key) !== state.endpoint) {
          results.delete(key)
        }
      }
    },
    { flush: 'sync' },
  )
  onBeforeUnmount(cancelAll)

  function test(keyOrEndpoint: string, endpointOverride?: string): Promise<void> {
    const matched = endpoints().find((item) => targetKey(item) === keyOrEndpoint)
    const key = matched ? targetKey(matched) : keyOrEndpoint
    const endpoint = endpointOverride ?? matched?.endpoint ?? keyOrEndpoint

    const existing = active.get(key)
    if (existing) {
      if (existing.endpoint === endpoint) return existing.promise
      cancelKey(key)
    }

    const target = probeTarget(endpoint)
    if (typeof target === 'string') {
      if (currentTargetMatches(key, endpoint)) {
        results.set(key, { kind: 'error', endpoint, reason: target })
      }
      return Promise.resolve()
    }

    const controller = new AbortController()
    const probe = { controller, endpoint, promise: Promise.resolve() }
    const promise = (async () => {
      const timer = window.setTimeout(() => controller.abort(), TIMEOUT_MS)
      const start = performance.now()
      try {
        // A redirect can lead to a different origin or a URL with credentials or
        // query parameters. Only measure a response from the selected target.
        const response = await fetch(target.url.href, {
          method: 'GET',
          mode: 'cors',
          credentials: 'omit',
          cache: 'no-store',
          redirect: 'manual',
          referrerPolicy: 'no-referrer',
          signal: controller.signal,
        })
        const ms = Math.max(1, Math.round(performance.now() - start))
        const inspectAuthBody = target.probeType === 'models' && response.status === 401 && !controller.signal.aborted
        // The fetch signal also aborts body consumption at the original deadline.
        const apiKeyRequired = inspectAuthBody && await hasMissingApiKeyCode(response)
        if (!inspectAuthBody) {
          void response.body?.cancel().catch(() => { /* The connection may already be closed. */ })
        }
        if (active.get(key) !== probe || !currentTargetMatches(key, endpoint)) return
        if (response.type === 'opaqueredirect') {
          results.set(key, { kind: 'error', endpoint, reason: 'redirected' })
        } else if (response.status > 0) {
          results.set(key, {
            kind: 'response', endpoint, ms, status: response.status, probeType: target.probeType,
            ...(apiKeyRequired && !controller.signal.aborted ? { apiKeyRequired: true } : {}),
          })
        } else {
          results.set(key, { kind: 'error', endpoint, reason: 'unavailable' })
        }
      } catch {
        if (active.get(key) !== probe || !currentTargetMatches(key, endpoint)) return
        results.set(key, { kind: 'error', endpoint, reason: controller.signal.aborted ? 'timeout' : 'unavailable' })
      } finally {
        window.clearTimeout(timer)
        if (active.get(key) === probe) active.delete(key)
      }
    })()

    probe.promise = promise
    active.set(key, probe)
    results.set(key, { kind: 'testing', endpoint })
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
    endpoints().some((item) => {
      const state = results.get(targetKey(item))
      return state?.kind === 'testing' && state.endpoint === item.endpoint
    })
  )
  const isTestingAll = computed(() => {
    const list = endpoints()
    if (!list.length) return false
    return batchRunning.value || list.every((item) => {
      const state = results.get(targetKey(item))
      return state?.kind === 'testing' && state.endpoint === item.endpoint
    })
  })

  return { results, test, testAll, isTestingAny, isTestingAll }
}
