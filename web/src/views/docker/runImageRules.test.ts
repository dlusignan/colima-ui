import { describe, expect, it } from 'vitest'
import { buildRunRequest, emptyRunForm, validateRunForm, type RunForm } from './runImageRules'

const form = (over: Partial<RunForm> = {}): RunForm => ({ ...emptyRunForm(), ...over })
const port = (key: number, hostPort: string, containerPort = '80', protocol: 'tcp' | 'udp' = 'tcp') => ({
  key,
  hostPort,
  containerPort,
  protocol,
})
const env = (key: number, name: string, value = 'x') => ({ key, name, value })
const vol = (key: number, volume = 'data', destination = '/data') => ({ key, volume, destination, readOnly: false })

describe('run image rules', () => {
  it('accepts an empty form and sends {}', () => {
    expect(validateRunForm(form())).toEqual({})
    expect(buildRunRequest(form())).toEqual({})
  })

  it.each([
    ['ab', true],
    ['a', false],
    ['a'.repeat(128), true],
    ['a'.repeat(129), false],
    ['-ab', false],
    ['a b', false],
    ['web_1.x-2', true],
  ])('name %s valid=%s', (name, ok) => {
    expect('name' in validateRunForm(form({ name }))).toBe(!ok)
  })

  it.each([
    ['1', true],
    ['65535', true],
    ['0', false],
    ['65536', false],
    ['', false],
    ['8o', false],
    ['1.5', false],
  ])('host port %s valid=%s', (p, ok) => {
    expect('ports[0].hostPort' in validateRunForm(form({ ports: [port(1, p)] }))).toBe(!ok)
  })

  it('refuses a repeated host port with the same protocol only', () => {
    expect(validateRunForm(form({ ports: [port(1, '80'), port(2, '80', '81', 'udp')] }))).toEqual({})
    expect(validateRunForm(form({ ports: [port(1, '80'), port(2, '80', '81')] }))).toHaveProperty('ports[1].hostPort')
  })

  it('limits ports to 20, env to 50 and volumes to 10', () => {
    const ports = (n: number) => Array.from({ length: n }, (_, i) => port(i, String(1000 + i)))
    expect(validateRunForm(form({ ports: ports(20) }))).toEqual({})
    expect(validateRunForm(form({ ports: ports(21) }))).toHaveProperty('ports')
    const envs = (n: number) => Array.from({ length: n }, (_, i) => env(i, `V${i}`))
    expect(validateRunForm(form({ env: envs(50) }))).toEqual({})
    expect(validateRunForm(form({ env: envs(51) }))).toHaveProperty('env')
    const vols = (n: number) => Array.from({ length: n }, (_, i) => vol(i, 'data', `/d${i}`))
    expect(validateRunForm(form({ volumes: vols(10) }))).toEqual({})
    expect(validateRunForm(form({ volumes: vols(11) }))).toHaveProperty('volumes')
  })

  it('validates the restart retries only for on-failure, 0 to 10', () => {
    expect(validateRunForm(form({ restart: 'on-failure', maxRetries: '10' }))).toEqual({})
    expect(validateRunForm(form({ restart: 'on-failure', maxRetries: '11' }))).toHaveProperty('restartPolicy.maxRetries')
    expect(validateRunForm(form({ restart: 'always', maxRetries: '99' }))).toEqual({})
    expect(buildRunRequest(form({ restart: 'always', maxRetries: '99' })).restartPolicy).toEqual({ name: 'always', maxRetries: 0 })
    expect(buildRunRequest(form({ restart: 'on-failure', maxRetries: '3' })).restartPolicy).toEqual({ name: 'on-failure', maxRetries: 3 })
    expect(buildRunRequest(form()).restartPolicy).toBeUndefined()
  })

  it.each([
    ['A', true],
    ['_a1', true],
    ['1A', false],
    ['A-B', false],
    ['A'.repeat(128), true],
    ['A'.repeat(129), false],
  ])('env name %s valid=%s', (name, ok) => {
    expect('env[0].name' in validateRunForm(form({ env: [env(1, name)] }))).toBe(!ok)
  })

  it('refuses a repeated env name', () => {
    expect(validateRunForm(form({ env: [env(1, 'A'), env(2, 'A')] }))).toHaveProperty('env[1].name')
  })

  it('limits an env value to 4096 bytes and refuses new lines and NUL', () => {
    const at = (value: string) => validateRunForm(form({ env: [env(1, 'A', value)] }))
    expect(at('a'.repeat(4096))).toEqual({})
    expect(at('a'.repeat(4097))).toHaveProperty('env[0].value')
    expect(at('é'.repeat(2048))).toEqual({})
    expect(at('é'.repeat(2049))).toHaveProperty('env[0].value')
    expect(at('a\nb')).toHaveProperty('env[0].value')
    expect(at('a\rb')).toHaveProperty('env[0].value')
    expect(at('a\u0000b')).toHaveProperty('env[0].value')
    expect(at('\ud800')).toHaveProperty('env[0].value')
  })

  it('never puts an env value in a message', () => {
    const canary = 'canary-secret-\nvalue'
    const errors = validateRunForm(form({ env: [env(1, '1bad', canary)] }))
    expect(JSON.stringify(errors)).not.toContain('canary')
  })

  it.each([
    ['/data', true],
    ['/a/b', true],
    ['/', false],
    ['data', false],
    ['/data/', false],
    ['/a//b', false],
    ['/a/./b', false],
    ['/a/../b', false],
    ['/a:b', false],
    ['/a\tb', false],
    ['/' + 'a'.repeat(254), true],
    ['/' + 'a'.repeat(255), false],
    ['', false],
  ])('destination %j valid=%s', (destination, ok) => {
    expect('volumes[0].destination' in validateRunForm(form({ volumes: [vol(1, 'data', destination)] }))).toBe(!ok)
  })

  it('requires a volume and refuses a repeated destination', () => {
    expect(validateRunForm(form({ volumes: [vol(1, '')] }))).toHaveProperty('volumes[0].volume')
    expect(validateRunForm(form({ volumes: [vol(1), vol(2, 'other')] }))).toHaveProperty('volumes[1].destination')
  })

  it.each([
    ['16', true],
    ['15', false],
    ['262144', true],
    ['262145', false],
    ['0', false],
    ['1.5', false],
    ['', true],
  ])('memory %s valid=%s', (memoryMiB, ok) => {
    expect('memoryMiB' in validateRunForm(form({ memoryMiB }))).toBe(!ok)
  })

  it.each([
    ['0.1', true],
    ['0.09', false],
    ['64', true],
    ['64.1', false],
    ['0', false],
    ['abc', false],
    ['', true],
  ])('cpus %s valid=%s', (cpus, ok) => {
    expect('cpus' in validateRunForm(form({ cpus }))).toBe(!ok)
  })

  it('builds the documented body', () => {
    const body = buildRunRequest(
      form({
        name: 'web',
        ports: [port(1, '8080')],
        restart: 'unless-stopped',
        env: [env(1, 'MODE', 'dev')],
        volumes: [vol(1)],
        memoryMiB: '512',
        cpus: '1.5',
      }),
    )
    expect(body).toEqual({
      name: 'web',
      ports: [{ containerPort: 80, hostPort: 8080, protocol: 'tcp' }],
      restartPolicy: { name: 'unless-stopped', maxRetries: 0 },
      env: [{ name: 'MODE', value: 'dev' }],
      volumes: [{ volume: 'data', destination: '/data', readOnly: false }],
      memoryMiB: 512,
      cpus: 1.5,
    })
  })
})
