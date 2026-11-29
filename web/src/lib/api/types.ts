// Response and event types for the REST and SSE contract in docs/api.md.
// This is the only file that declares them. shapes.ts checks them against the
// contract's example payloads.

export type ProfileStatus = 'running' | 'stopped' | 'unknown'
export type ProfileSource = 'both' | 'cli_only' | 'file_only'

export interface ProfileWarning {
  /** colima_unavailable, config_unreadable, config_invalid, colima_version_unsupported; clients must tolerate new codes. */
  code: string
  message: string
}

export interface Profile {
  name: string
  status: ProfileStatus
  runtime: string
  cpus: number
  memoryBytes: number
  diskBytes: number
  colimaVersion: string
  source: ProfileSource
  activeJobId: string | null
  /** Omitted by the server when there are none. */
  warnings?: ProfileWarning[]
}

export interface ProfileList {
  profiles: Profile[]
}

export interface JobRef {
  jobId: string
}

/** Body of POST /api/profiles. Only name is required; a missing setting keeps Colima's default. */
export interface CreateProfileRequest {
  name: string
  cpus?: number
  memoryGiB?: number
  diskGiB?: number
  rootDiskGiB?: number
  runtime?: string
  vmType?: string
  arch?: string
  mountType?: string
  kubernetes?: boolean
  kubernetesVersion?: string
  // Advanced settings, all optional.
  hostname?: string
  dns?: string[]
  dnsHosts?: DnsHost[]
  sshAgent?: boolean
  vzRosetta?: boolean
  portForwarder?: 'ssh' | 'grpc' | 'none'
  mountInotify?: boolean
  networkAddress?: boolean
  networkMode?: 'shared' | 'bridged'
  networkInterface?: string
  cpuType?: string
  /** Host folders shared into the VM. At most 16; every folder is visible to every container. */
  mounts?: Mount[]
  /** Environment variables for the VM. At most 32; values are never echoed back by the server. */
  env?: Record<string, string>
}

/** One host folder to mount (`mounts` in POST /api/profiles). Read-only unless `writable` is true. */
export interface Mount {
  path: string
  writable?: boolean
}

/** One custom DNS name for the VM's resolver (`dnsHosts` in POST /api/profiles). */
export interface DnsHost {
  name: string
  address: string
}

export interface ProfileCreated {
  jobId: string
  profile: string
}

/** What a profile's buttons can start. */
export type ProfileAction = 'start' | 'stop' | 'restart' | 'update'
/** The four Kubernetes cluster actions (docs/api.md 3.34); each is a job on the profile. */
export type KubernetesAction =
  | 'kubernetes-start'
  | 'kubernetes-stop'
  | 'kubernetes-reset'
  | 'kubernetes-delete'

/** Answer of `GET /api/profiles/{name}/kubernetes` (docs/api.md 3.33): enabled in the profile's configuration. */
export interface KubernetesStatus {
  enabled: boolean
}

/**
 * Answer of `GET /api/profiles/{name}/contents` (docs/api.md 3.37): counts of
 * Docker objects in a running profile. When `applicable` is false the profile
 * does not use Docker and the counts are absent.
 */
export interface ProfileContents {
  applicable: boolean
  containers?: number
  images?: number
  volumes?: number
}

/** Body of the reset and delete routes (docs/api.md 3.34). */
export interface KubernetesConfirmRequest {
  confirm: string
}

/**
 * What a job can be doing: a profile action, creating the profile (POST
 * /api/profiles, 3.17), or pulling an image (3.30; it never holds the profile's
 * start/stop slot, and its output is progress text rather than process output),
 * clearing Colima's download cache (3.35; a global job with an empty profile),
 * or cleaning up Docker (3.45; a task job that never holds the profile slot).
 */
export type JobAction =
  | ProfileAction
  | KubernetesAction
  | 'delete'
  | 'create'
  | 'image-pull'
  | 'cache-prune'
  | 'docker-cleanup'
  | ComposeJobAccepted['action']
export type JobState = 'running' | 'succeeded' | 'failed' | 'cancelled'

export interface JobOutputLine {
  seq: number
  line: string
}

export interface Job {
  id: string
  profile: string
  action: JobAction
  state: JobState
  startedAt: string
  finishedAt: string | null
  exitCode: number | null
  output: JobOutputLine[]
  truncated: boolean
  droppedLines: number
}

export interface ProfileConfig {
  name: string
  cpu: number
  memoryGiB: number
  diskGiB: number
}

/** PUT body: the fields to change; absent fields are left alone. */
export interface ConfigUpdate {
  cpu?: number
  memoryGiB?: number
  diskGiB?: number
}

export interface ConfigUpdateResult {
  config: ProfileConfig
  restartRequired: string[]
}

export interface MetricPoint {
  takenAt: string
  /** null when the sampler could not read the value; never treat it as 0. */
  cpuPercent: number | null
  memoryBytes: number | null
  diskBytes: number | null
}

export interface Metrics {
  profile: string
  scope: string
  from: string
  to: string
  points: MetricPoint[]
}

export interface MetricsParams {
  scope?: string
  from?: string
  to?: string
  maxPoints?: number
}

export interface ContainerPort {
  containerPort: number
  protocol: string
  hostIp: string | null
  hostPort: number | null
}

export interface Container {
  id: string
  /** The full 64 character id the container action routes need (3.36); empty when unknown. */
  fullId: string
  name: string
  image: string
  state: string
  cpuPercent: number
  memoryBytes: number
  status: string
  createdAt: string
  ports: ContainerPort[]
  /** Compose project label, validated; empty when the container is not part of one. */
  composeProject: string
  /** Compose service label, validated; empty when unknown. */
  composeService: string
  /** Automatic restarts so far; null when unknown (created, over the cap, or the read failed). */
  restartCount: number | null
  /** The last run was killed for running out of memory; null when unknown. */
  oomKilled: boolean | null
  /** Exit code of the last run; null when unknown. */
  exitCode: number | null
}

export interface ContainerList {
  containers: Container[]
}

export interface DockerImage {
  id: string
  tags: string[]
  sizeBytes: number
  createdAt: string
  containers: number
}

export interface ImageList {
  images: DockerImage[]
}

/** Body of `POST /api/profiles/{name}/images/pull` (docs/api.md 3.30). */
export interface PullImageRequest {
  /** A reference with a tag or a digest, such as `postgres:18-alpine`; public registries only. */
  reference: string
}

/**
 * Body of `POST /api/profiles/{name}/delete` (docs/api.md 3.32). `confirm` must
 * equal the profile name exactly; `deleteData` also removes the container
 * runtime data and defaults to false.
 */
export interface DeleteProfileRequest {
  confirm: string
  deleteData?: boolean
}

/** The 202 answer of an image pull: a job to follow like start and stop. */
export interface PullImageAccepted extends JobRef {
  action: 'image-pull'
  profile: string
  state: 'running'
}

/**
 * Body of `POST /api/colima/cache/prune` (docs/api.md 3.35). `confirm` must be
 * the exact text `delete-cached-assets`; `includeLima` adds `--all`.
 */
export interface CachePruneRequest {
  confirm: string
  includeLima?: boolean
}

/** The 202 answer of a cache prune: a global job (its profile is the empty string). */
export interface CachePruneAccepted extends JobRef {
  action: 'cache-prune'
  profile: string
  state: 'running'
}

/** The four project verbs of docs/api.md 3.43. */
export type ComposeVerb = 'start' | 'stop' | 'restart' | 'remove'

/** One dependency edge of a Compose service (docs/api.md 3.47). */
export interface ComposeDependency {
  service: string
  condition: 'service_started' | 'service_healthy' | 'service_completed_successfully'
}

/** One container of a Compose service (docs/api.md 3.47). */
export interface ComposeProjectContainer {
  id: string
  fullId: string
  name: string
  state: string
  /** `null` for no health check or unknown. */
  health: string | null
  /** `null` when unknown, never 0 by default. */
  restartCount: number | null
}

/** One service of a Compose project; `containers` is empty for a service only named in a `depends_on`. */
export interface ComposeProjectService {
  name: string
  dependsOn: ComposeDependency[]
  containers: ComposeProjectContainer[]
  running: number
  total: number
}

/** `GET /api/profiles/{name}/compose/{project}` (docs/api.md 3.47). */
export interface ComposeProject {
  project: string
  services: ComposeProjectService[]
  /** Members without a valid service label. */
  ungrouped: number
}

/** One line of a Compose project log snapshot (docs/api.md 3.48). `text` is raw output: render it as plain text only. */
export interface ComposeLogLine {
  /** `""` for a container without a valid service label. */
  service: string
  container: string
  /** Starts with Docker's timestamp. */
  text: string
}

/** A container left out of a project log snapshot, with a fixed reason. */
export interface ComposeLogSkipped {
  container: string
  reason: 'logs_unavailable' | 'unavailable'
}

/** `GET /api/profiles/{name}/compose/{project}/logs` (docs/api.md 3.48). Oldest line first. */
export interface ComposeLogs {
  lines: ComposeLogLine[]
  truncated: boolean
  skipped: ComposeLogSkipped[]
}

/**
 * The 202 answer of a Compose project job (docs/api.md 3.43): a task job to
 * follow like an image pull.
 */
export interface ComposeJobAccepted extends JobRef {
  action: 'compose-start' | 'compose-stop' | 'compose-restart' | 'compose-remove'
  profile: string
  state: 'running'
}

/**
 * The 200 answer of `POST /api/profiles/{name}/containers/{id}/{start|stop|restart}`
 * (docs/api.md 3.36). `changed` is false when Docker said the container was
 * already in that state.
 */
export interface ContainerActionResult {
  changed: boolean
}

/** Answer of `POST /api/profiles/{name}/containers/{id}/remove`. */
export interface ContainerRemoveResult {
  removed: boolean
}

/** Body of `POST /api/profiles/{name}/containers/prune`. */
export interface ContainerPruneRequest {
  confirm: string
}

/**
 * Answer of the container prune. `removed` holds short container ids; the
 * count and bytes are null when Docker ran the prune but its answer could not
 * be read (`resultComplete` false).
 */
export interface ContainerPruneResult {
  removed: string[]
  removedCount: number | null
  truncated: boolean
  reclaimedBytes: number | null
  resultComplete: boolean
}

/**
 * One category of `GET /api/profiles/{name}/docker/usage`. A byte figure is
 * null when Docker reports it as unknown or negative, or it cannot be summed
 * without overflow; `count` is always a number.
 */
export interface DockerUsageCategory {
  totalBytes: number | null
  reclaimableBytes: number | null
  count: number
}

/** Answer of `GET /api/profiles/{name}/docker/usage` (docs/api.md 3.41). */
export interface DockerUsage {
  images: DockerUsageCategory
  containers: DockerUsageCategory
  volumes: DockerUsageCategory
  buildCache: DockerUsageCategory
}

/** Answer of `GET /api/profiles/{name}/docker/cleanup` (docs/api.md 3.44). Counts only; bytes are null when unknown. */
export interface DockerCleanupPreview {
  containers: { count: number; bytes: number | null }
  networks: { count: number }
  images: { count: number; bytes: number | null }
  buildCache: { bytes: number | null }
}

/** Body of `POST /api/profiles/{name}/docker/cleanup` (3.45). `confirm` must be `clean-up-docker`. */
export interface DockerCleanupRequest {
  confirm: string
}

/** The 202 answer of the Docker clean-up: a job to follow like start and stop. */
export interface DockerCleanupAccepted extends JobRef {
  action: 'docker-cleanup'
  profile: string
  state: 'running'
}

/** Body of `POST /api/profiles/{name}/docker/build-cache/prune`. */
export interface BuildCachePruneRequest {
  confirm: string
}

/**
 * Answer of the build cache prune. The count and bytes are null when Docker
 * ran the prune but its answer could not be read (`resultComplete` false).
 */
export interface BuildCachePruneResult {
  removedCount: number | null
  reclaimedBytes: number | null
  resultComplete: boolean
}

export interface ContainerStateDetail {
  status: string
  exitCode: number
  restartCount: number
  oomKilled: boolean
  startedAt: string | null
  finishedAt: string | null
  health: string | null
}

export interface ContainerRestartPolicy {
  name: string
  maxRetries: number
}

export interface ContainerMount {
  type: string
  source: string
  destination: string
  readWrite: boolean
}

export interface ContainerNetworkDetail {
  name: string
  ipAddress: string | null
}

/**
 * The 200 answer of `GET /api/profiles/{name}/containers/{id}` (docs/api.md
 * 3.38): an allowlist with no environment, command, entrypoint or labels.
 */
export interface ContainerDetail {
  id: string
  fullId: string
  name: string
  image: string
  createdAt: string | null
  platform: string
  state: ContainerStateDetail
  restartPolicy: ContainerRestartPolicy
  ports: ContainerPort[]
  mounts: ContainerMount[]
  networks: ContainerNetworkDetail[]
  memoryLimitBytes: number | null
  cpuLimit: number | null
}

/** Body of `POST /api/profiles/{name}/images/{image}/tag`. Both fields are required. */
export interface TagImageRequest {
  /** No tag, no digest; a registry host and path are allowed (docs/api.md 3.26). */
  repository: string
  tag: string
}

/** One published port of a run request. The host side is always 127.0.0.1. */
export interface RunImagePort {
  containerPort: number
  /** Required, 1 to 65535: there are no random host ports. */
  hostPort: number
  protocol: 'tcp' | 'udp'
}

export interface RunImageRestartPolicy {
  name: 'no' | 'unless-stopped' | 'on-failure' | 'always'
  /** 0 to 10, only for `on-failure`. */
  maxRetries: number
}

/** Names and values are sent to Docker and never logged or returned. */
export interface RunImageEnv {
  name: string
  value: string
}

/** An existing named volume; bind mounts are not accepted. */
export interface RunImageVolume {
  volume: string
  destination: string
  readOnly: boolean
}

/**
 * Body of `POST /api/profiles/{name}/images/{image}/run` (docs/api.md 3.46).
 * Every key is optional; `{}` is valid. There is no field for anything else.
 */
export interface RunImageRequest {
  name?: string
  ports?: RunImagePort[]
  restartPolicy?: RunImageRestartPolicy
  env?: RunImageEnv[]
  volumes?: RunImageVolume[]
  memoryMiB?: number
  cpus?: number
}

/** Answer of a run. `started` is false when the container was created but Docker could not start it. */
export interface RunImageResult {
  id: string
  fullId: string
  name: string
  started: boolean
}

/** One layer of an image: time and size only, never the build command. */
export interface ImageLayer {
  createdAt: string | null
  sizeBytes: number
}

/** Answer of `GET /api/profiles/{name}/images/{image}`. No environment, labels or commands. */
export interface ImageDetail {
  id: string
  tags: string[]
  digests: string[]
  sizeBytes: number
  createdAt: string | null
  architecture: string
  os: string
  /** Port numbers only, sorted. */
  exposedPorts: number[]
  containers: number
  containerNames: string[]
  /** At most 200 layers, newest first. */
  layers: ImageLayer[]
  layerCount: number
}

/**
 * Answer of `DELETE /api/profiles/{name}/images/{image}`. When Docker acted but
 * its answer was unreadable, `resultComplete` is false and `removedCount` is
 * null. `truncated` is true when the lists hold fewer entries than
 * `removedCount`.
 */
export interface ImageRemoveResult {
  untagged: string[]
  /** 12-character image ids. */
  deleted: string[]
  removedCount: number | null
  truncated: boolean
  resultComplete: boolean
}

/** Body of `POST /api/profiles/{name}/images/prune`. */
export interface PruneImagesRequest {
  confirm: string
  /** false (the default): dangling images only. true: every unused image, tagged ones included. */
  all?: boolean
}

/**
 * Answer of `POST /api/profiles/{name}/images/prune`. Irreversible. When Docker
 * ran the prune but its answer was unreadable, `resultComplete` is false and
 * `removedCount` and `reclaimedBytes` may be null: the images are gone, only
 * the figures are unknown.
 */
export interface ImagePruneResult {
  untagged: string[]
  deleted: string[]
  removedCount: number | null
  truncated: boolean
  reclaimedBytes: number | null
  all: boolean
  resultComplete: boolean
}

export interface ContainerLogs {
  /** Oldest first, each line starts with Docker's timestamp. Plain text only. */
  lines: string[]
  truncated: boolean
}

export interface DockerVolume {
  name: string
  driver: string
  createdAt: string
  sizeBytes: number | null
  containers: number | null
}

export interface VolumeList {
  volumes: DockerVolume[]
}

export interface DockerNetwork {
  id: string
  name: string
  driver: string
  scope: string
  internal: boolean
  containers: number
}

/** Body of `POST /api/profiles/{name}/volumes`. */
export interface CreateVolumeRequest {
  name: string
  /** At most 16 pairs; sent only when not empty. */
  labels?: Record<string, string>
}

/** Answer of `GET /api/profiles/{name}/volumes/{volume}`. No host path. */
export interface VolumeDetail {
  name: string
  driver: string
  createdAt: string
  sizeBytes: number | null
  labels: Record<string, string>
  containers: number
  containerNames: string[]
}

/**
 * Answer of `POST /api/profiles/{name}/volumes/prune`. On the pinned Docker API
 * v1.41 every unused volume is removed, named ones included, and
 * `includesNamedVolumes` says so. Irreversible. When Docker ran the prune but
 * its answer was unreadable, `resultComplete` is false and `removedCount` and
 * `reclaimedBytes` are null: the volumes are gone, only the figures are unknown.
 * `truncated` is true when `removed` lists fewer names than `removedCount`.
 */
export interface VolumePruneResult {
  removed: string[]
  removedCount: number | null
  truncated: boolean
  reclaimedBytes: number | null
  includesNamedVolumes: boolean
  resultComplete: boolean
}

/** Body of `POST /api/profiles/{name}/volumes/prune`. */
export interface PruneVolumesRequest {
  confirm: string
}

/** Body of `POST /api/profiles/{name}/networks`. Bridge networks only. */
export interface CreateNetworkRequest {
  name: string
  internal?: boolean
  /** One CIDR (IPv4 /8 to /28, IPv6 /48 to /120); host bits are ignored. */
  subnet?: string
}

export interface NetworkSubnet {
  subnet: string
  /** Empty when the network has no gateway. */
  gateway: string
}

/** A container attached to a network; addresses are empty when unknown. */
export interface NetworkContainer {
  name: string
  ipv4Address: string
  ipv6Address: string
}

/** Answer of `GET /api/profiles/{name}/networks/{network}`. */
export interface NetworkDetail {
  id: string
  name: string
  driver: string
  scope: string
  internal: boolean
  subnets: NetworkSubnet[]
  containers: NetworkContainer[]
}

/**
 * Answer of `POST /api/profiles/{name}/networks/prune`. Irreversible. When
 * Docker ran the prune but its answer was unreadable, `resultComplete` is
 * false and `removedCount` is null: the networks are gone, only the list is
 * unknown. `truncated` is true when `removed` lists fewer names than
 * `removedCount`.
 */
export interface NetworkPruneResult {
  removed: string[]
  removedCount: number | null
  truncated: boolean
  resultComplete: boolean
}

/** Body of `POST /api/profiles/{name}/networks/prune`. */
export interface PruneNetworksRequest {
  confirm: string
}

export interface NetworkList {
  networks: DockerNetwork[]
}

export interface EngineContainers {
  total: number
  running: number
  paused: number
  stopped: number
}

export interface EngineDiskUsage {
  imagesBytes: number
  containersBytes: number
  volumesBytes: number
  buildCacheBytes: number
  layersBytes: number
}

export interface EngineDaemon {
  storageDriver: string
  loggingDriver: string
  cgroupDriver: string
  cgroupVersion: string
  kernelVersion: string
  operatingSystem: string
  runtimes: string[]
  defaultRuntime: string
  rootless: boolean
  liveRestore: boolean
  minApiVersion: string
}

export type EngineCompatibilityStatus = 'ok' | 'engine_old' | 'client_old' | 'unknown'

export interface EngineCompatibility {
  status: EngineCompatibilityStatus
  clientApiVersion: string
}

export interface EngineInfo {
  version: string
  apiVersion: string
  os: string
  arch: string
  cpus: number
  memoryBytes: number
  containers: EngineContainers
  images: number
  diskUsage: EngineDiskUsage
  daemon: EngineDaemon
  compatibility: EngineCompatibility
}

export interface SshConfigEntry {
  key: string
  value: string
}

/** Body of `GET /api/profiles/{name}/ssh-config`. */
export interface SshConfig {
  raw: string
  entries: SshConfigEntry[]
}

export type ActionOutcome = 'success' | 'failed' | 'cancelled'

export interface ActionEntry {
  startedAt: string
  /** start, stop, restart, config_change; clients must tolerate new values. */
  action: string
  outcome: ActionOutcome
  detail: string | null
}

export interface ActionList {
  entries: ActionEntry[]
}

export interface Health {
  status: string
}

export interface ApiErrorBody {
  error: {
    code: string
    message: string
    details: Record<string, unknown>
  }
}

// Server Sent Events payloads (docs/api.md section 5.3).

export interface JobOutputEvent {
  jobId: string
  profile: string
  seq: number
  line: string
}

export interface JobFinishedEvent {
  jobId: string
  profile: string
  state: 'succeeded' | 'failed' | 'cancelled'
  finishedAt: string
  exitCode: number | null
}

export interface MetricEvent {
  profile: string
  scope: string
  takenAt: string
  cpuPercent: number
  memoryBytes: number
  diskBytes: number | null
}

export type DockerEventType = 'container' | 'image' | 'volume' | 'network'

export type DockerEventAction =
  | 'create'
  | 'start'
  | 'die'
  | 'stop'
  | 'kill'
  | 'oom'
  | 'pause'
  | 'unpause'
  | 'destroy'
  | 'health_status'
  | 'pull'
  | 'delete'
  | 'tag'
  | 'untag'
  | 'connect'
  | 'disconnect'

/** SSE event "docker.event": a hint to refetch a Docker list, not state. */
export interface DockerEvent {
  profile: string
  type: DockerEventType
  action: DockerEventAction
  /** Full 64 hex container id; container events only. */
  id?: string
  /** Plain text container name; container events only, absent when unknown. */
  name?: string
  /** Container die only, 0 to 255, absent when Docker gave none. */
  exitCode?: number
}

/** SSE event "docker.events_dropped": refresh every Docker list of the profile. */
export interface DockerEventsDropped {
  profile: string
}
