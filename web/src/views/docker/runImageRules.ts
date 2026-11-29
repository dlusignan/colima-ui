import type { RunImageRequest } from '@/lib/api/types'

/** Limits of docs/api.md 3.46, mirrored from the backend validation. */
export const MAX_RUN_PORTS = 20
export const MAX_RUN_ENV = 50
export const MAX_RUN_VOLUMES = 10
export const MAX_ENV_VALUE_BYTES = 4096
export const MAX_DESTINATION_BYTES = 255
export const MIN_MEMORY_MIB = 16
export const MAX_MEMORY_MIB = 262144
export const MIN_CPUS = 0.1
export const MAX_CPUS = 64
export const MAX_RETRIES = 10

export type RestartName = 'no' | 'unless-stopped' | 'on-failure' | 'always'
export const RESTART_NAMES: RestartName[] = ['no', 'unless-stopped', 'on-failure', 'always']

/** Every row carries a stable `key` so React keeps the right input when a row above it is removed. */
export interface PortRow {
  key: number
  hostPort: string
  containerPort: string
  protocol: 'tcp' | 'udp'
}
export interface EnvRow {
  key: number
  name: string
  value: string
}
export interface VolumeRow {
  key: number
  volume: string
  destination: string
  readOnly: boolean
}
export interface RunForm {
  name: string
  ports: PortRow[]
  restart: RestartName
  maxRetries: string
  env: EnvRow[]
  volumes: VolumeRow[]
  memoryMiB: string
  cpus: string
}

export const emptyRunForm = (): RunForm => ({
  name: '',
  ports: [],
  restart: 'no',
  maxRetries: '',
  env: [],
  volumes: [],
  memoryMiB: '',
  cpus: '',
})

/** Errors keyed like the backend `details.fields` (`ports[0].hostPort`, `env[1].name`, ...). */
export type RunErrors = Record<string, string>

const NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,127}$/
const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/
const LONE_SURROGATE = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/
const encoder = new TextEncoder()
const bytes = (s: string) => encoder.encode(s).length
const INT = /^[0-9]+$/
const DECIMAL = /^[0-9]+(?:\.[0-9]+)?$/

function validPort(text: string): string | undefined {
  if (text.trim() === '') return 'Enter a port from 1 to 65535.'
  if (!INT.test(text.trim())) return 'Use whole numbers only, from 1 to 65535.'
  const n = Number(text)
  if (n < 1 || n > 65535) return 'Use a port from 1 to 65535.'
  return undefined
}

/** Fixed messages only: a message never repeats what was typed (environment values above all). */
export function validateDestination(path: string): string | undefined {
  if (path === '') return 'Enter the path inside the container.'
  if (!path.startsWith('/')) return 'Use an absolute path that starts with /.'
  if (path === '/') return 'Mounting at / is not allowed.'
  if (bytes(path) > MAX_DESTINATION_BYTES) return `Use at most ${MAX_DESTINATION_BYTES} bytes.`
  if (CONTROL.test(path)) return 'Remove control characters.'
  if (path.includes(':')) return 'A colon is not allowed in the path.'
  if (path.endsWith('/')) return 'Remove the trailing slash.'
  if (path.slice(1).split('/').some((s) => s === '' || s === '.' || s === '..')) {
    return 'Remove empty, . and .. parts from the path.'
  }
  return undefined
}

export function validateEnvValue(value: string): string | undefined {
  if (bytes(value) > MAX_ENV_VALUE_BYTES || LONE_SURROGATE.test(value)) {
    return LONE_SURROGATE.test(value) ? 'The value is not valid text.' : `Use at most ${MAX_ENV_VALUE_BYTES} bytes.`
  }
  if (value.includes('\u0000') || value.includes('\n') || value.includes('\r')) return 'A value cannot contain a new line or a null character.'
  return undefined
}

export function validateRunForm(f: RunForm): RunErrors {
  const e: RunErrors = {}
  if (f.name !== '' && !NAME.test(f.name)) {
    e.name = 'Use 2 to 128 letters, digits, _ . or -, starting with a letter or digit.'
  }

  if (f.ports.length > MAX_RUN_PORTS) e.ports = `Use at most ${MAX_RUN_PORTS} ports.`
  const seenHost = new Map<string, number>()
  f.ports.forEach((p, i) => {
    const host = validPort(p.hostPort)
    const container = validPort(p.containerPort)
    if (host) e[`ports[${i}].hostPort`] = host
    if (container) e[`ports[${i}].containerPort`] = container
    if (!host) {
      const k = `${Number(p.hostPort)}/${p.protocol}`
      if (seenHost.has(k)) e[`ports[${i}].hostPort`] = 'This host port is already used above with the same protocol.'
      else seenHost.set(k, i)
    }
  })

  if (f.restart === 'on-failure' && f.maxRetries.trim() !== '') {
    const t = f.maxRetries.trim()
    if (!INT.test(t) || Number(t) > MAX_RETRIES) e['restartPolicy.maxRetries'] = `Use a whole number from 0 to ${MAX_RETRIES}.`
  }

  if (f.env.length > MAX_RUN_ENV) e.env = `Use at most ${MAX_RUN_ENV} variables.`
  const seenEnv = new Set<string>()
  f.env.forEach((v, i) => {
    if (v.name === '') e[`env[${i}].name`] = 'Enter a name.'
    else if (!ENV_NAME.test(v.name)) {
      e[`env[${i}].name`] = 'Use letters, digits and _, not starting with a digit, up to 128 characters.'
    } else if (seenEnv.has(v.name)) e[`env[${i}].name`] = 'This name is already used above.'
    else seenEnv.add(v.name)
    const bad = validateEnvValue(v.value)
    if (bad) e[`env[${i}].value`] = bad
  })

  if (f.volumes.length > MAX_RUN_VOLUMES) e.volumes = `Use at most ${MAX_RUN_VOLUMES} volumes.`
  const seenDest = new Set<string>()
  f.volumes.forEach((v, i) => {
    if (v.volume === '') e[`volumes[${i}].volume`] = 'Choose a volume.'
    const dest = validateDestination(v.destination)
    if (dest) e[`volumes[${i}].destination`] = dest
    else if (seenDest.has(v.destination)) e[`volumes[${i}].destination`] = 'This path is already used above.'
    else seenDest.add(v.destination)
  })

  const mem = f.memoryMiB.trim()
  if (mem !== '' && (!INT.test(mem) || Number(mem) < MIN_MEMORY_MIB || Number(mem) > MAX_MEMORY_MIB)) {
    e.memoryMiB = `Use a whole number from ${MIN_MEMORY_MIB} to ${MAX_MEMORY_MIB}, or leave it empty for no limit.`
  }
  const cpus = f.cpus.trim()
  if (cpus !== '' && (!DECIMAL.test(cpus) || Number(cpus) < MIN_CPUS || Number(cpus) > MAX_CPUS)) {
    e.cpus = `Use a number from ${MIN_CPUS} to ${MAX_CPUS}, or leave it empty for no limit.`
  }
  return e
}

/** The request body. Only meaningful for a form that validates; empty parts are left out. */
export function buildRunRequest(f: RunForm): RunImageRequest {
  const body: RunImageRequest = {}
  if (f.name !== '') body.name = f.name
  if (f.ports.length > 0) {
    body.ports = f.ports.map((p) => ({
      containerPort: Number(p.containerPort),
      hostPort: Number(p.hostPort),
      protocol: p.protocol,
    }))
  }
  if (f.restart !== 'no') {
    const retries = f.restart === 'on-failure' && f.maxRetries.trim() !== '' ? Number(f.maxRetries) : 0
    body.restartPolicy = { name: f.restart, maxRetries: retries }
  }
  if (f.env.length > 0) body.env = f.env.map((v) => ({ name: v.name, value: v.value }))
  if (f.volumes.length > 0) {
    body.volumes = f.volumes.map((v) => ({ volume: v.volume, destination: v.destination, readOnly: v.readOnly }))
  }
  if (f.memoryMiB.trim() !== '') body.memoryMiB = Number(f.memoryMiB)
  if (f.cpus.trim() !== '') body.cpus = Number(f.cpus)
  return body
}
