/**
 * The clean-up job of each profile this browser started, so a reload can keep
 * following it. The backend has no job list; a clean-up started elsewhere is
 * found again only through the 409 answer of a new request (`details.jobId`).
 */
const KEY = 'colima-ui:docker-cleanups'

function readAll(): Record<string, string> {
  try {
    const parsed: unknown = JSON.parse(window.localStorage.getItem(KEY) ?? '{}')
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return {}
    return Object.fromEntries(Object.entries(parsed).filter(([, v]) => typeof v === 'string')) as Record<string, string>
  } catch {
    return {}
  }
}

function writeAll(all: Record<string, string>): void {
  try {
    window.localStorage.setItem(KEY, JSON.stringify(all))
  } catch {
    // Storage can be blocked: the job still runs, only a reload forgets it.
  }
}

export const loadCleanup = (profile: string): string | null => readAll()[profile] ?? null

export function rememberCleanup(profile: string, jobId: string): void {
  writeAll({ ...readAll(), [profile]: jobId })
}

export function forgetCleanup(profile: string): void {
  const { [profile]: _gone, ...rest } = readAll()
  void _gone
  writeAll(rest)
}
