import { plural } from './volumeText'

/** What will happen, in counts only: environment names and values are never part of it. */
export function runSummary(image: string, ports: number, env: number, volumes: number): string {
  return `Will create and start a container from ${image} with ${plural(ports, 'published port', 'published ports')}, ${plural(env, 'environment variable', 'environment variables')} and ${plural(volumes, 'volume', 'volumes')}.`
}
