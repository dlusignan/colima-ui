import { useId, useRef, useState, type FormEvent, type ReactNode, type RefObject } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { ApiError } from '@/lib/api/client'
import { api } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/keys'
import { useVolumes } from '@/lib/api/useVolumes'
import type { DockerImage, RunImageRequest } from '@/lib/api/types'
import { imageLabel, shortImageId } from './imageRules'
import {
  MAX_RUN_ENV,
  MAX_RUN_PORTS,
  MAX_RUN_VOLUMES,
  RESTART_NAMES,
  buildRunRequest,
  emptyRunForm,
  validateRunForm,
  type EnvRow,
  type PortRow,
  type RestartName,
  type RunErrors,
  type RunForm,
  type VolumeRow,
} from './runImageRules'
import { runSummary } from './runImageText'
import { useDockerMutation } from './useDockerMutation'

const errorText = 'text-xs text-destructive'
const selectClass =
  'h-8 w-full min-w-0 rounded-lg border border-input bg-transparent px-2 py-1 text-sm outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 dark:bg-input/30'

/** Fixed texts for the answers of the run route. Nothing the server or Docker says is shown, and no request value either. */
const FORM_TEXT = {
  notFound: 'This image no longer exists. Close this dialog and check the list.',
  conflict: 'The container name or a host port is already in use. Change the name or the host port and try again.',
  invalidState: 'The profile is not running, or it does not use the Docker runtime.',
  busy: 'A start, stop or restart is running on this profile. Try again when it has finished.',
  invalid: 'The server did not accept the settings. Check the fields marked below.',
  field: 'The server did not accept this value.',
  volumes: 'A chosen volume is unknown or is not a plain local volume. Choose another one.',
}

interface ServerState {
  form?: string
  fields: RunErrors
}

/** Maps the 404, 409 and 422 answers to dialog text. Other errors become a toast. */
function serverErrorsFrom(error: unknown): ServerState | null {
  if (!(error instanceof ApiError)) return null
  if (error.status === 404 && error.code === 'not_found') return { form: FORM_TEXT.notFound, fields: {} }
  if (error.status === 409 && error.code === 'conflict') return { form: FORM_TEXT.conflict, fields: {} }
  if (error.status === 409 && error.code === 'invalid_state') return { form: FORM_TEXT.invalidState, fields: {} }
  if (error.code === 'profile_busy') return { form: FORM_TEXT.busy, fields: {} }
  if (error.status === 422) {
    const out: ServerState = { form: FORM_TEXT.invalid, fields: {} }
    const fields = error.details.fields
    if (typeof fields === 'object' && fields !== null) {
      for (const key of Object.keys(fields)) {
        if (key === 'volumes') out.form = FORM_TEXT.volumes
        else out.fields[key] = FORM_TEXT.field
      }
    }
    return out
  }
  return null
}

function describeRunError(error: unknown, fallback: string): string {
  if (!(error instanceof ApiError)) return fallback
  if (error.status === 0) return 'Could not reach the server.'
  if (error.status === 401) return ''
  if (error.code === 'shutting_down') return 'The server is shutting down.'
  if (error.status === 502 || error.code === 'docker_unavailable') {
    return 'Docker did not answer. A container may have been created: check the Containers list.'
  }
  return fallback
}

/**
 * Dialog to create and start a container from one image. Nothing is sent until the
 * form validates with the backend's own limits. Environment values live only in the
 * form state: they are masked, left out of the summary and never put in a toast.
 */
export function RunImageDialog({
  profile,
  image,
  onClose,
  returnFocus,
}: {
  profile: string
  /** The image to run; null keeps the dialog closed. */
  image: DockerImage | null
  onClose: () => void
  /** Element that gets focus back on close (the Run button). */
  returnFocus: RefObject<HTMLElement | null>
}) {
  const [server, setServer] = useState<ServerState>({ fields: {} })
  const inflight = useRef(false)
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const close = () => {
    setServer({ fields: {} })
    onClose()
  }
  const mutation = useDockerMutation({
    profile,
    section: 'images',
    action: 'image-run',
    mutationFn: (v: { id: string; label: string; body: RunImageRequest }) => api.runImage(profile, v.id, v.body),
    successTitle: (d) => `Container ${d.name} started`,
    showSuccess: (d, _v, toast) => {
      const action = {
        label: 'View containers',
        href: `/profiles/${encodeURIComponent(profile)}`,
        onClick: () => navigate(`/profiles/${encodeURIComponent(profile)}`),
      }
      if (d.started) toast.success({ title: `Container ${d.name} started`, action })
      else {
        toast.info({
          title: `Container ${d.name} was created but did not start`,
          description: 'It is left in place. Start it or remove it from the Containers list.',
          action,
          durationMs: 0,
        })
      }
    },
    errorTitle: (v) => `Could not run ${v.label}`,
    describeError: describeRunError,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.containers(profile) })
      close()
    },
    onSettled: () => {
      inflight.current = false
    },
    handleError: (error) => {
      const mapped = serverErrorsFrom(error)
      if (!mapped) return false
      setServer(mapped)
      return true
    },
  })
  return (
    <Dialog open={image !== null} onOpenChange={(next) => !next && close()}>
      <DialogContent
        className="top-[4%] max-h-[92vh] max-w-2xl overflow-y-auto"
        finalFocus={returnFocus as RefObject<HTMLElement>}
      >
        {image && (
          <>
            <DialogTitle>Run {imageLabel(image)}</DialogTitle>
            <DialogDescription>
              Creates a container from image {shortImageId(image.id)} and starts it. Only the settings below can be set.
            </DialogDescription>
            <RunImageForm
              key={image.id}
              profile={profile}
              image={image}
              server={server}
              clearServer={(key) =>
                setServer((s) => {
                  if (!s.form && !(key in s.fields)) return s
                  const fields = { ...s.fields }
                  delete fields[key]
                  return { form: undefined, fields }
                })
              }
              pending={mutation.isPending}
              onCancel={close}
              onSubmit={(body) => {
                if (inflight.current) return
                inflight.current = true
                setServer({ fields: {} })
                mutation.run({ id: shortImageId(image.id), label: imageLabel(image), body })
              }}
            />
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

let rowKey = 0
const nextKey = () => ++rowKey

function Field({
  label,
  id,
  error,
  errorId,
  hint,
  children,
}: {
  label: string
  id: string
  error?: string
  errorId: string
  hint?: string
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-1.5 text-sm">
      <label htmlFor={id}>{label}</label>
      {children}
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
      {error && (
        <p id={errorId} className={errorText}>
          {error}
        </p>
      )}
    </div>
  )
}

function RunImageForm({
  profile,
  image,
  server,
  clearServer,
  pending,
  onCancel,
  onSubmit,
}: {
  profile: string
  image: DockerImage
  server: ServerState
  clearServer: (key: string) => void
  pending: boolean
  onCancel: () => void
  onSubmit: (body: RunImageRequest) => void
}) {
  const [form, setForm] = useState<RunForm>(emptyRunForm)
  const [shown, setShown] = useState<Set<number>>(() => new Set())
  const id = useId()
  const detail = useQuery({
    queryKey: queryKeys.image(profile, shortImageId(image.id)),
    queryFn: ({ signal }) => api.getImage(profile, shortImageId(image.id), signal),
    retry: false,
    staleTime: 0,
    refetchInterval: false,
    refetchOnWindowFocus: false,
  })
  const volumesQuery = useVolumes(profile, true)
  const localVolumes = (volumesQuery.data?.volumes ?? []).filter((v) => v.driver === 'local')
  const errors = validateRunForm(form)
  const invalid = Object.keys(errors).length > 0
  const err = (key: string) => errors[key] ?? server.fields[key]
  const patch = (next: Partial<RunForm>, ...keys: string[]) => {
    keys.forEach(clearServer)
    clearServer('')
    setForm((f) => ({ ...f, ...next }))
  }
  const setPort = (key: number, next: Partial<PortRow>) => {
    clearServer('ports')
    setForm((f) => ({ ...f, ports: f.ports.map((p) => (p.key === key ? { ...p, ...next } : p)) }))
  }
  const setEnv = (key: number, next: Partial<EnvRow>) =>
    setForm((f) => ({ ...f, env: f.env.map((p) => (p.key === key ? { ...p, ...next } : p)) }))
  const setVolume = (key: number, next: Partial<VolumeRow>) => {
    clearServer('volumes')
    setForm((f) => ({ ...f, volumes: f.volumes.map((p) => (p.key === key ? { ...p, ...next } : p)) }))
  }
  const exposed = detail.data?.exposedPorts ?? []
  const addExposed = () =>
    setForm((f) => {
      const have = new Set(f.ports.map((p) => p.containerPort))
      const rows = exposed
        .filter((p) => !have.has(String(p)))
        .slice(0, Math.max(0, MAX_RUN_PORTS - f.ports.length))
        .map((p): PortRow => ({ key: nextKey(), hostPort: String(p), containerPort: String(p), protocol: 'tcp' }))
      return { ...f, ports: [...f.ports, ...rows] }
    })

  function submit(e: FormEvent) {
    e.preventDefault()
    if (pending || invalid) return
    onSubmit(buildRunRequest(form))
  }

  const rowBox = 'flex flex-col gap-2 rounded-lg border border-border p-2'
  const hostNote = 'The host side is always 127.0.0.1: a published port is never open to other machines.'

  return (
    <form onSubmit={submit} noValidate className="flex flex-col gap-4">
      <Field label="Container name (optional)" id={`${id}-name`} errorId={`${id}-name-e`} error={err('name')}>
        <Input
          id={`${id}-name`}
          value={form.name}
          onChange={(e) => patch({ name: e.target.value }, 'name')}
          autoComplete="off"
          spellCheck={false}
          autoFocus
          placeholder="Docker picks a name when empty"
          aria-invalid={err('name') ? true : undefined}
          aria-describedby={err('name') ? `${id}-name-e` : undefined}
        />
      </Field>

      <fieldset className="flex flex-col gap-2">
        <legend className="text-sm font-medium">Ports</legend>
        <p className="text-xs text-muted-foreground">{hostNote}</p>
        {form.ports.map((p, i) => (
          <div key={p.key} className={rowBox}>
            <div className="grid grid-cols-[1fr_1fr_6rem_auto] items-end gap-2">
              <Field label={`Host port ${i + 1}`} id={`${id}-p${p.key}h`} errorId={`${id}-p${p.key}he`} error={err(`ports[${i}].hostPort`)}>
                <Input
                  id={`${id}-p${p.key}h`}
                  value={p.hostPort}
                  inputMode="numeric"
                  autoComplete="off"
                  onChange={(e) => {
                    clearServer(`ports[${i}].hostPort`)
                    setPort(p.key, { hostPort: e.target.value })
                  }}
                  aria-invalid={err(`ports[${i}].hostPort`) ? true : undefined}
                  aria-describedby={err(`ports[${i}].hostPort`) ? `${id}-p${p.key}he` : undefined}
                />
              </Field>
              <Field label={`Container port ${i + 1}`} id={`${id}-p${p.key}c`} errorId={`${id}-p${p.key}ce`} error={err(`ports[${i}].containerPort`)}>
                <Input
                  id={`${id}-p${p.key}c`}
                  value={p.containerPort}
                  inputMode="numeric"
                  autoComplete="off"
                  onChange={(e) => {
                    clearServer(`ports[${i}].containerPort`)
                    setPort(p.key, { containerPort: e.target.value })
                  }}
                  aria-invalid={err(`ports[${i}].containerPort`) ? true : undefined}
                  aria-describedby={err(`ports[${i}].containerPort`) ? `${id}-p${p.key}ce` : undefined}
                />
              </Field>
              <Field label={`Protocol ${i + 1}`} id={`${id}-p${p.key}t`} errorId={`${id}-p${p.key}te`}>
                <select
                  id={`${id}-p${p.key}t`}
                  className={selectClass}
                  value={p.protocol}
                  onChange={(e) => setPort(p.key, { protocol: e.target.value === 'udp' ? 'udp' : 'tcp' })}
                >
                  <option value="tcp">tcp</option>
                  <option value="udp">udp</option>
                </select>
              </Field>
              <Button
                type="button"
                variant="outline"
                size="xs"
                aria-label={`Remove port ${i + 1}`}
                onClick={() => setForm((f) => ({ ...f, ports: f.ports.filter((x) => x.key !== p.key) }))}
              >
                Remove
              </Button>
            </div>
          </div>
        ))}
        {errors.ports && <p className={errorText}>{errors.ports}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={form.ports.length >= MAX_RUN_PORTS}
            onClick={() =>
              setForm((f) => ({
                ...f,
                ports: [...f.ports, { key: nextKey(), hostPort: '', containerPort: '', protocol: 'tcp' }],
              }))
            }
          >
            Add port
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={exposed.length === 0}
            onClick={addExposed}
            aria-describedby={`${id}-exposed`}
          >
            Add exposed ports
          </Button>
          <span id={`${id}-exposed`} className="text-xs text-muted-foreground">
            {detail.isPending
              ? 'Loading the image ports…'
              : exposed.length === 0
                ? 'This image declares no exposed ports.'
                : `Exposed by the image: ${exposed.join(', ')} (added as tcp, host port set to the same number).`}
          </span>
        </div>
      </fieldset>

      <fieldset className="flex flex-col gap-2">
        <legend className="text-sm font-medium">Restart policy</legend>
        <div className="grid grid-cols-2 gap-2">
          <Field label="Policy" id={`${id}-rp`} errorId={`${id}-rpe`}>
            <select
              id={`${id}-rp`}
              className={selectClass}
              value={form.restart}
              onChange={(e) => patch({ restart: e.target.value as RestartName })}
            >
              {RESTART_NAMES.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </Field>
          {form.restart === 'on-failure' && (
            <Field
              label="Max retries (0 to 10)"
              id={`${id}-mr`}
              errorId={`${id}-mre`}
              error={err('restartPolicy.maxRetries')}
            >
              <Input
                id={`${id}-mr`}
                value={form.maxRetries}
                inputMode="numeric"
                autoComplete="off"
                placeholder="0"
                onChange={(e) => patch({ maxRetries: e.target.value }, 'restartPolicy.maxRetries')}
                aria-invalid={err('restartPolicy.maxRetries') ? true : undefined}
                aria-describedby={err('restartPolicy.maxRetries') ? `${id}-mre` : undefined}
              />
            </Field>
          )}
        </div>
      </fieldset>

      <fieldset className="flex flex-col gap-2">
        <legend className="text-sm font-medium">Environment variables</legend>
        <p className="text-xs text-muted-foreground">Values are masked here and never shown in the summary, a message or a log.</p>
        {form.env.map((v, i) => (
          <div key={v.key} className={rowBox}>
            <div className="grid grid-cols-[1fr_1fr_auto_auto] items-end gap-2">
              <Field label={`Variable name ${i + 1}`} id={`${id}-e${v.key}n`} errorId={`${id}-e${v.key}ne`} error={err(`env[${i}].name`)}>
                <Input
                  id={`${id}-e${v.key}n`}
                  value={v.name}
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(e) => {
                    clearServer(`env[${i}].name`)
                    setEnv(v.key, { name: e.target.value })
                  }}
                  aria-invalid={err(`env[${i}].name`) ? true : undefined}
                  aria-describedby={err(`env[${i}].name`) ? `${id}-e${v.key}ne` : undefined}
                />
              </Field>
              <Field label={`Variable value ${i + 1}`} id={`${id}-e${v.key}v`} errorId={`${id}-e${v.key}ve`} error={err(`env[${i}].value`)}>
                <Input
                  id={`${id}-e${v.key}v`}
                  type={shown.has(v.key) ? 'text' : 'password'}
                  value={v.value}
                  autoComplete="off"
                  spellCheck={false}
                  data-1p-ignore
                  onChange={(e) => {
                    clearServer(`env[${i}].value`)
                    setEnv(v.key, { value: e.target.value })
                  }}
                  aria-invalid={err(`env[${i}].value`) ? true : undefined}
                  aria-describedby={err(`env[${i}].value`) ? `${id}-e${v.key}ve` : undefined}
                />
              </Field>
              <Button
                type="button"
                variant="outline"
                size="xs"
                aria-pressed={shown.has(v.key)}
                aria-label={`Show value ${i + 1}`}
                onClick={() =>
                  setShown((s) => {
                    const n = new Set(s)
                    if (n.has(v.key)) n.delete(v.key)
                    else n.add(v.key)
                    return n
                  })
                }
              >
                {shown.has(v.key) ? 'Hide' : 'Show'}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="xs"
                aria-label={`Remove variable ${i + 1}`}
                onClick={() => setForm((f) => ({ ...f, env: f.env.filter((x) => x.key !== v.key) }))}
              >
                Remove
              </Button>
            </div>
          </div>
        ))}
        {errors.env && <p className={errorText}>{errors.env}</p>}
        <div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={form.env.length >= MAX_RUN_ENV}
            onClick={() => setForm((f) => ({ ...f, env: [...f.env, { key: nextKey(), name: '', value: '' }] }))}
          >
            Add variable
          </Button>
        </div>
      </fieldset>

      <fieldset className="flex flex-col gap-2">
        <legend className="text-sm font-medium">Volumes</legend>
        <p className="text-xs text-muted-foreground">Existing local volumes only. Host folders cannot be mounted.</p>
        {form.volumes.map((v, i) => (
          <div key={v.key} className={rowBox}>
            <div className="grid grid-cols-[1fr_1fr_auto_auto] items-end gap-2">
              <Field label={`Volume ${i + 1}`} id={`${id}-v${v.key}n`} errorId={`${id}-v${v.key}ne`} error={err(`volumes[${i}].volume`)}>
                <select
                  id={`${id}-v${v.key}n`}
                  className={selectClass}
                  value={v.volume}
                  onChange={(e) => setVolume(v.key, { volume: e.target.value })}
                  aria-invalid={err(`volumes[${i}].volume`) ? true : undefined}
                  aria-describedby={err(`volumes[${i}].volume`) ? `${id}-v${v.key}ne` : undefined}
                >
                  <option value="">Choose a volume</option>
                  {localVolumes.map((x) => (
                    <option key={x.name} value={x.name}>
                      {x.name}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label={`Path in container ${i + 1}`} id={`${id}-v${v.key}d`} errorId={`${id}-v${v.key}de`} error={err(`volumes[${i}].destination`)}>
                <Input
                  id={`${id}-v${v.key}d`}
                  value={v.destination}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="/var/lib/data"
                  onChange={(e) => {
                    clearServer(`volumes[${i}].destination`)
                    setVolume(v.key, { destination: e.target.value })
                  }}
                  aria-invalid={err(`volumes[${i}].destination`) ? true : undefined}
                  aria-describedby={err(`volumes[${i}].destination`) ? `${id}-v${v.key}de` : undefined}
                />
              </Field>
              <label className="flex items-center gap-1.5 pb-1.5 text-sm">
                <input
                  type="checkbox"
                  checked={v.readOnly}
                  onChange={(e) => setVolume(v.key, { readOnly: e.target.checked })}
                />
                Read-only<span className="sr-only"> volume {i + 1}</span>
              </label>
              <Button
                type="button"
                variant="outline"
                size="xs"
                aria-label={`Remove volume ${i + 1}`}
                onClick={() => setForm((f) => ({ ...f, volumes: f.volumes.filter((x) => x.key !== v.key) }))}
              >
                Remove
              </Button>
            </div>
          </div>
        ))}
        {errors.volumes && <p className={errorText}>{errors.volumes}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={form.volumes.length >= MAX_RUN_VOLUMES || localVolumes.length === 0}
            onClick={() =>
              setForm((f) => ({
                ...f,
                volumes: [...f.volumes, { key: nextKey(), volume: '', destination: '', readOnly: false }],
              }))
            }
          >
            Add volume
          </Button>
          {!volumesQuery.isPending && localVolumes.length === 0 && (
            <span className="text-xs text-muted-foreground">There is no local volume to mount.</span>
          )}
        </div>
      </fieldset>

      <div className="grid grid-cols-2 gap-2">
        <Field label="Memory limit (MiB)" id={`${id}-mem`} errorId={`${id}-meme`} error={err('memoryMiB')} hint="16 to 262144. Empty for no limit.">
          <Input
            id={`${id}-mem`}
            value={form.memoryMiB}
            inputMode="numeric"
            autoComplete="off"
            onChange={(e) => patch({ memoryMiB: e.target.value }, 'memoryMiB')}
            aria-invalid={err('memoryMiB') ? true : undefined}
            aria-describedby={err('memoryMiB') ? `${id}-meme` : undefined}
          />
        </Field>
        <Field label="CPUs" id={`${id}-cpu`} errorId={`${id}-cpue`} error={err('cpus')} hint="0.1 to 64. Empty for no limit.">
          <Input
            id={`${id}-cpu`}
            value={form.cpus}
            inputMode="decimal"
            autoComplete="off"
            onChange={(e) => patch({ cpus: e.target.value }, 'cpus')}
            aria-invalid={err('cpus') ? true : undefined}
            aria-describedby={err('cpus') ? `${id}-cpue` : undefined}
          />
        </Field>
      </div>

      {server.form && (
        <p role="alert" className={errorText}>
          {server.form}
        </p>
      )}
      <p id={`${id}-summary`} className="text-sm" aria-live="polite">
        {runSummary(imageLabel(image), form.ports.length, form.env.length, form.volumes.length)}
      </p>
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" disabled={pending || invalid} aria-describedby={`${id}-summary`}>
          {pending ? 'Running…' : 'Run container'}
        </Button>
      </div>
    </form>
  )
}
