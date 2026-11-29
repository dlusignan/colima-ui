import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { ApiError } from '@/lib/api/client'
import { useComposeProject } from '@/lib/api/useComposeProject'
import { useProfiles } from '@/lib/api/useProfiles'
import { ComposeBanner } from '@/views/profile/ComposeBanner'
import { ComposeProjectButtons } from '@/views/profile/ComposeProjectButtons'
import { ContainerInspectDialog } from '@/views/profile/ContainerInspectDialog'
import { useComposeJobs } from '@/views/profile/useComposeJobs'
import { DependencyGraph } from './DependencyGraph'
import { ProjectLogs } from './ProjectLogs'
import { ServicesTable } from './ServicesTable'

const note = 'rounded-lg border border-border px-3 py-3 text-sm text-muted-foreground'

function NotFound({ what, profile }: { what: string; profile?: string }) {
  return (
    <div className="flex flex-col gap-2 rounded-lg border border-border px-3 py-4 text-sm">
      <h3 className="text-base font-semibold">404</h3>
      <p>{what}</p>
      {profile !== undefined ? (
        <Link className="underline underline-offset-4" to={`/profiles/${encodeURIComponent(profile)}`}>
          Back to {profile}
        </Link>
      ) : (
        <Link className="underline underline-offset-4" to="/">
          Back to the dashboard
        </Link>
      )}
    </div>
  )
}

function errorText(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.status === 0) return 'Could not reach the server.'
    if (error.code === 'docker_unavailable') return 'Docker is not reachable in this VM yet.'
    if (error.code === 'invalid_state') {
      return error.details.reason === 'project_too_large'
        ? 'This project has too many containers to show.'
        : 'The VM is not running or does not use Docker.'
    }
  }
  return 'The project could not be loaded.'
}

/** One Compose project as a whole: services, dependencies, project actions and the merged log. */
export function ComposeProjectView() {
  const { name = '', project = '' } = useParams()
  const profiles = useProfiles()
  const list = profiles.data?.profiles
  const profile = list?.find((p) => p.name === name)
  const running = profile?.status === 'running'
  const query = useComposeProject(name, project, running)
  const compose = useComposeJobs(name)
  const [inspecting, setInspecting] = useState<string | null>(null)
  const back = `/profiles/${encodeURIComponent(name)}`

  const header = (
    <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <h3 className="font-mono text-lg font-semibold break-all">{project}</h3>
      <Link className="text-sm underline underline-offset-4" to={back}>
        Back to {name}
      </Link>
    </div>
  )

  if (profiles.isPending) {
    return (
      <p aria-busy="true" className="text-sm text-muted-foreground">
        Loading profile…
      </p>
    )
  }
  if (!list) {
    return (
      <div role="alert" className="flex items-center gap-3 rounded-lg border border-destructive px-3 py-2 text-sm">
        <span>{profiles.error instanceof ApiError && profiles.error.status === 0 ? 'Could not reach the server.' : 'Could not load the profile.'}</span>
        <Button size="xs" variant="outline" onClick={() => void profiles.refetch()}>
          Retry
        </Button>
      </div>
    )
  }
  if (!profile) return <NotFound what={`No profile named ${name}.`} />

  let body
  if (!running) {
    body = <p className={note}>Start the profile to see this project.</p>
  } else if (query.isPending) {
    body = <p className={note}>Loading project…</p>
  } else if (query.isError && !query.data) {
    const missing = query.error instanceof ApiError && query.error.status === 404
    body = missing ? (
      <NotFound what={`No Compose project named ${project} in ${name}.`} profile={name} />
    ) : (
      <p role="alert" className="rounded-lg border border-destructive px-3 py-2 text-sm">
        {errorText(query.error)}
      </p>
    )
  } else if (query.data) {
    const data = query.data
    const all = data.services.flatMap((s) => s.containers)
    const live = all.filter((c) => c.state === 'running' || c.state === 'paused')
    const stopped = all.filter((c) => c.state !== 'running' && c.state !== 'paused')
    const unavailable = (profile.warnings ?? []).some((w) => w.code === 'colima_unavailable')
    const reason = compose.busyProjects.has(project)
      ? 'A job is running on this project.'
      : unavailable
        ? 'Colima is unavailable.'
        : profile.activeJobId != null
          ? 'A profile job is running.'
          : undefined
    body =
      data.services.length === 0 ? (
        <p className={note}>This project has no services.</p>
      ) : (
        <>
          <div className="flex flex-col gap-2">
            <ComposeBanner profile={name} jobs={compose.running} onCancel={compose.cancel} />
            <div className="flex flex-wrap items-start gap-3">
              {live.length > 0 && (
                <ComposeProjectButtons project={project} mode="running" here={live} all={all} run={compose.run} disabledReason={reason} />
              )}
              {stopped.length > 0 && (
                <ComposeProjectButtons project={project} mode="stopped" here={stopped} all={all} run={compose.run} disabledReason={reason} />
              )}
            </div>
          </div>
          <section aria-labelledby="compose-services-heading" className="flex flex-col gap-2">
            <h3 id="compose-services-heading" className="text-base font-semibold">
              Services
            </h3>
            <ServicesTable services={data.services} onInspect={setInspecting} />
            {data.ungrouped > 0 && (
              <p className="text-sm text-muted-foreground">
                {data.ungrouped} {data.ungrouped === 1 ? 'container has' : 'containers have'} no service label.
              </p>
            )}
          </section>
          <DependencyGraph services={data.services} />
          <ProjectLogs profile={name} project={project} services={data.services.map((s) => s.name).sort()} />
        </>
      )
  }

  return (
    <div className="flex flex-col gap-4">
      {header}
      {body}
      <ContainerInspectDialog profile={name} container={inspecting} onClose={() => setInspecting(null)} />
    </div>
  )
}
