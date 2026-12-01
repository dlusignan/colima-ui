import { describe, expect, it } from 'vitest'
import { containerHealth, formatPorts, groupPorts, portUrl } from './containerStatus'

describe('containerHealth', () => {
  it.each([
    ['Exited (0) 3 days ago', 'exited'],
    ['Exited (137) 2 hours ago', 'crashed'],
    ['Up 5 minutes', 'running'],
    ['Created', 'other'],
    ['Paused', 'other'],
    ['Restarting (1) 4 seconds ago', 'other'],
    ['', 'other'],
  ])('%j is %s', (status, want) => {
    expect(containerHealth(status)).toBe(want)
  })

  it.each([
    ['Up 5 minutes (Paused)', 'paused', 'paused'],
    ['Up 5 minutes', 'paused', 'paused'],
    ['Up 5 minutes', 'running', 'running'],
    ['Exited (137) 2 hours ago', 'exited', 'crashed'],
  ])('%j with state %s is %s', (status, state, want) => {
    expect(containerHealth(status, state)).toBe(want)
  })
})

describe('formatPorts', () => {
  it('formats published, exposed-only and deduplicated ports', () => {
    expect(
      formatPorts([
        { containerPort: 80, protocol: 'tcp', hostIp: '0.0.0.0', hostPort: 8080 },
        { containerPort: 80, protocol: 'tcp', hostIp: '::', hostPort: 8080 },
        { containerPort: 5432, protocol: 'tcp', hostIp: null, hostPort: null },
      ]),
    ).toEqual(['8080:80/tcp', '5432/tcp'])
  })
  it('is empty without ports', () => {
    expect(formatPorts([])).toEqual([])
  })
})

const ex = (containerPort: number, protocol = 'tcp') => ({ containerPort, protocol, hostIp: null, hostPort: null })
const pub = (hostPort: number, containerPort: number, protocol = 'tcp') => ({ containerPort, protocol, hostIp: '0.0.0.0', hostPort })
const seq = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => ex(from + i))

describe('groupPorts', () => {
  it('collapses 4510 to 4559 into one range and a gap splits it', () => {
    expect(groupPorts(seq(4510, 4559))).toEqual(['4510-4559/tcp'])
    expect(groupPorts([...seq(4510, 4512), ...seq(4514, 4516)])).toEqual(['4510-4512/tcp', '4514-4516/tcp'])
  })
  it('keeps two consecutive ports as two labels and never merges protocols', () => {
    expect(groupPorts([ex(80), ex(81)])).toEqual(['80/tcp', '81/tcp'])
    expect(groupPorts([ex(80), ex(81), ex(82, 'udp')])).toEqual(['80/tcp', '81/tcp', '82/udp'])
    expect(groupPorts([ex(80), ex(81, 'udp'), ex(82)])).toEqual(['80/tcp', '81/udp', '82/tcp'])
  })
  it('merges published ports only when host and container ports are both consecutive', () => {
    expect(groupPorts([pub(8000, 9000), pub(8001, 9001), pub(8002, 9002), pub(8003, 9003)])).toEqual(['8000-8003:9000-9003/tcp'])
    expect(groupPorts([pub(8000, 9000), pub(8001, 9001), pub(8005, 9002)])).toEqual(['8000:9000/tcp', '8001:9001/tcp', '8005:9002/tcp'])
    expect(groupPorts([pub(8000, 9000), pub(8001, 9001), ex(9002)])).toEqual(['8000:9000/tcp', '8001:9001/tcp', '9002/tcp'])
  })
  it('deduplicates the IPv4 and IPv6 rows and is empty without ports', () => {
    expect(groupPorts([pub(8080, 80), { ...pub(8080, 80), hostIp: '::' }])).toEqual(['8080:80/tcp'])
    expect(groupPorts([])).toEqual([])
  })
  it('gives no link for a range label', () => {
    const ports = seq(4510, 4512)
    expect(portUrl('4510-4512/tcp', ports)).toBeNull()
    const published = [pub(8000, 9000), pub(8001, 9001), pub(8002, 9002)]
    expect(portUrl('8000-8002:9000-9002/tcp', published)).toBeNull()
    expect(portUrl('8000:9000/tcp', published)).toBe('http://localhost:8000')
  })
})
