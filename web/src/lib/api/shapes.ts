// Field tables that mirror the types in types.ts. `satisfies Record<keyof T,
// Kind>` makes `tsc -b` fail when a field is added to or removed from a type
// without updating its table. contract.test.ts then checks the tables against
// the example payloads in docs/api.md.

import type {
  ActionEntry,
  ActionList,
  ApiErrorBody,
  Container,
  ContainerActionResult,
  BuildCachePruneRequest,
  BuildCachePruneResult,
  ContainerPruneRequest,
  DockerCleanupAccepted,
  DockerCleanupPreview,
  DockerCleanupRequest,
  DockerUsage,
  DockerUsageCategory,
  ContainerPruneResult,
  ContainerRemoveResult,
  ContainerDetail,
  ContainerMount,
  ContainerNetworkDetail,
  ContainerRestartPolicy,
  ContainerStateDetail,
  ContainerLogs,
  ContainerPort,
  ContainerList,
  DnsHost,
  DockerEvent,
  DockerEventsDropped,
  DockerImage,
  TagImageRequest,
  RunImageEnv,
  RunImagePort,
  RunImageRequest,
  RunImageResult,
  RunImageRestartPolicy,
  RunImageVolume,
  ImageLayer,
  ImageDetail,
  ImageRemoveResult,
  PruneImagesRequest,
  ImagePruneResult,
  DockerNetwork,
  DockerVolume,
  EngineCompatibility,
  EngineContainers,
  EngineDaemon,
  EngineDiskUsage,
  EngineInfo,
  KubernetesConfirmRequest,
  KubernetesStatus,
  ProfileContents,
  SshConfig,
  SshConfigEntry,
  ImageList,
  NetworkList,
  VolumeList,
  CreateVolumeRequest,
  VolumeDetail,
  VolumePruneResult,
  PruneVolumesRequest,
  CreateNetworkRequest,
  NetworkSubnet,
  NetworkContainer,
  NetworkDetail,
  NetworkPruneResult,
  PruneNetworksRequest,
  ConfigUpdate,
  CreateProfileRequest,
  ConfigUpdateResult,
  Health,
  Job,
  JobFinishedEvent,
  JobOutputEvent,
  JobOutputLine,
  JobRef,
  DeleteProfileRequest,
  CachePruneAccepted,
  ComposeDependency,
  ComposeJobAccepted,
  ComposeLogLine,
  ComposeLogSkipped,
  ComposeLogs,
  ComposeProject,
  ComposeProjectContainer,
  ComposeProjectService,
  CachePruneRequest,
  PullImageAccepted,
  PullImageRequest,
  MetricEvent,
  Mount,
  MetricPoint,
  Metrics,
  Profile,
  ProfileConfig,
  ProfileCreated,
  ProfileList,
  ProfileWarning,
} from './types'

export type Shape = { readonly [field: string]: Kind }

export type Kind =
  | 'string'
  | 'number'
  | 'boolean'
  | 'string|null'
  | 'number|null'
  | 'boolean|null'
  | 'string[]'
  | 'number[]'
  | 'record'
  | { readonly arrayOf: Shape }
  /** Like arrayOf, but the key may be absent. */
  | { readonly optionalArrayOf: Shape }
  | { readonly shape: Shape }

export const profileWarningShape = {
  code: 'string',
  message: 'string',
} as const satisfies Record<keyof ProfileWarning, Kind>

export const profileShape = {
  name: 'string',
  status: 'string',
  runtime: 'string',
  cpus: 'number',
  memoryBytes: 'number',
  diskBytes: 'number',
  colimaVersion: 'string',
  source: 'string',
  activeJobId: 'string|null',
  warnings: { optionalArrayOf: profileWarningShape },
} as const satisfies Record<keyof Profile, Kind>

export const profileListShape = {
  profiles: { arrayOf: profileShape },
} as const satisfies Record<keyof ProfileList, Kind>

export const jobRefShape = {
  jobId: 'string',
} as const satisfies Record<keyof JobRef, Kind>

export const dnsHostShape = {
  name: 'string',
  address: 'string',
} as const satisfies Record<keyof DnsHost, Kind>

export const mountShape = {
  path: 'string',
  writable: 'boolean',
} as const satisfies Record<keyof Mount, Kind>

export const createProfileRequestShape = {
  name: 'string',
  cpus: 'number',
  memoryGiB: 'number',
  diskGiB: 'number',
  rootDiskGiB: 'number',
  runtime: 'string',
  vmType: 'string',
  arch: 'string',
  mountType: 'string',
  kubernetes: 'boolean',
  kubernetesVersion: 'string',
  hostname: 'string',
  dns: 'string[]',
  dnsHosts: { arrayOf: dnsHostShape },
  sshAgent: 'boolean',
  vzRosetta: 'boolean',
  portForwarder: 'string',
  mountInotify: 'boolean',
  networkAddress: 'boolean',
  networkMode: 'string',
  networkInterface: 'string',
  cpuType: 'string',
  mounts: { arrayOf: mountShape },
  env: 'record',
} as const satisfies Record<keyof CreateProfileRequest, Kind>

export const profileCreatedShape = {
  jobId: 'string',
  profile: 'string',
} as const satisfies Record<keyof ProfileCreated, Kind>

export const jobOutputLineShape = {
  seq: 'number',
  line: 'string',
} as const satisfies Record<keyof JobOutputLine, Kind>

export const jobShape = {
  id: 'string',
  profile: 'string',
  action: 'string',
  state: 'string',
  startedAt: 'string',
  finishedAt: 'string|null',
  exitCode: 'number|null',
  output: { arrayOf: jobOutputLineShape },
  truncated: 'boolean',
  droppedLines: 'number',
} as const satisfies Record<keyof Job, Kind>

export const configShape = {
  name: 'string',
  cpu: 'number',
  memoryGiB: 'number',
  diskGiB: 'number',
} as const satisfies Record<keyof ProfileConfig, Kind>

export const configUpdateShape = {
  cpu: 'number',
  memoryGiB: 'number',
  diskGiB: 'number',
} as const satisfies Record<keyof ConfigUpdate, Kind>

export const configUpdateResultShape = {
  config: { shape: configShape },
  restartRequired: 'string[]',
} as const satisfies Record<keyof ConfigUpdateResult, Kind>

export const metricPointShape = {
  takenAt: 'string',
  cpuPercent: 'number|null',
  memoryBytes: 'number|null',
  diskBytes: 'number|null',
} as const satisfies Record<keyof MetricPoint, Kind>

export const metricsShape = {
  profile: 'string',
  scope: 'string',
  from: 'string',
  to: 'string',
  points: { arrayOf: metricPointShape },
} as const satisfies Record<keyof Metrics, Kind>

export const containerPortShape = {
  containerPort: 'number',
  protocol: 'string',
  hostIp: 'string|null',
  hostPort: 'number|null',
} as const satisfies Record<keyof ContainerPort, Kind>

export const containerShape = {
  id: 'string',
  fullId: 'string',
  name: 'string',
  image: 'string',
  state: 'string',
  cpuPercent: 'number',
  memoryBytes: 'number',
  status: 'string',
  createdAt: 'string',
  ports: { arrayOf: containerPortShape },
  composeProject: 'string',
  composeService: 'string',
  restartCount: 'number|null',
  oomKilled: 'boolean|null',
  exitCode: 'number|null',
} as const satisfies Record<keyof Container, Kind>

export const containerListShape = {
  containers: { arrayOf: containerShape },
} as const satisfies Record<keyof ContainerList, Kind>

export const dockerImageShape = {
  id: 'string',
  tags: 'string[]',
  sizeBytes: 'number',
  createdAt: 'string',
  containers: 'number',
} as const satisfies Record<keyof DockerImage, Kind>

export const deleteProfileRequestShape = {
  confirm: 'string',
  deleteData: 'boolean',
} as const satisfies Record<keyof DeleteProfileRequest, Kind>

export const pullImageRequestShape = {
  reference: 'string',
} as const satisfies Record<keyof PullImageRequest, Kind>

export const pullImageAcceptedShape = {
  jobId: 'string',
  action: 'string',
  profile: 'string',
  state: 'string',
} as const satisfies Record<keyof PullImageAccepted, Kind>

export const cachePruneRequestShape = {
  confirm: 'string',
  includeLima: 'boolean',
} as const satisfies Record<keyof CachePruneRequest, Kind>

export const cachePruneAcceptedShape = {
  jobId: 'string',
  action: 'string',
  profile: 'string',
  state: 'string',
} as const satisfies Record<keyof CachePruneAccepted, Kind>

export const composeJobAcceptedShape = {
  jobId: 'string',
  action: 'string',
  profile: 'string',
  state: 'string',
} as const satisfies Record<keyof ComposeJobAccepted, Kind>

export const composeDependencyShape = {
  service: 'string',
  condition: 'string',
} as const satisfies Record<keyof ComposeDependency, Kind>

export const composeProjectContainerShape = {
  id: 'string',
  fullId: 'string',
  name: 'string',
  state: 'string',
  health: 'string|null',
  restartCount: 'number|null',
} as const satisfies Record<keyof ComposeProjectContainer, Kind>

export const composeProjectServiceShape = {
  name: 'string',
  dependsOn: { arrayOf: composeDependencyShape },
  containers: { arrayOf: composeProjectContainerShape },
  running: 'number',
  total: 'number',
} as const satisfies Record<keyof ComposeProjectService, Kind>

export const composeProjectShape = {
  project: 'string',
  services: { arrayOf: composeProjectServiceShape },
  ungrouped: 'number',
} as const satisfies Record<keyof ComposeProject, Kind>

export const composeLogLineShape = {
  service: 'string',
  container: 'string',
  text: 'string',
} as const satisfies Record<keyof ComposeLogLine, Kind>

export const composeLogSkippedShape = {
  container: 'string',
  reason: 'string',
} as const satisfies Record<keyof ComposeLogSkipped, Kind>

export const composeLogsShape = {
  lines: { arrayOf: composeLogLineShape },
  truncated: 'boolean',
  skipped: { arrayOf: composeLogSkippedShape },
} as const satisfies Record<keyof ComposeLogs, Kind>

export const containerActionResultShape = {
  changed: 'boolean',
} as const satisfies Record<keyof ContainerActionResult, Kind>

export const containerRemoveResultShape = {
  removed: 'boolean',
} as const satisfies Record<keyof ContainerRemoveResult, Kind>

export const containerPruneRequestShape = {
  confirm: 'string',
} as const satisfies Record<keyof ContainerPruneRequest, Kind>

export const containerPruneResultShape = {
  removed: 'string[]',
  removedCount: 'number|null',
  truncated: 'boolean',
  reclaimedBytes: 'number|null',
  resultComplete: 'boolean',
} as const satisfies Record<keyof ContainerPruneResult, Kind>

export const dockerUsageCategoryShape = {
  totalBytes: 'number|null',
  reclaimableBytes: 'number|null',
  count: 'number',
} as const satisfies Record<keyof DockerUsageCategory, Kind>

export const dockerUsageShape = {
  images: { shape: dockerUsageCategoryShape },
  containers: { shape: dockerUsageCategoryShape },
  volumes: { shape: dockerUsageCategoryShape },
  buildCache: { shape: dockerUsageCategoryShape },
} as const satisfies Record<keyof DockerUsage, Kind>

export const dockerCleanupPreviewShape = {
  containers: { shape: { count: 'number', bytes: 'number|null' } },
  networks: { shape: { count: 'number' } },
  images: { shape: { count: 'number', bytes: 'number|null' } },
  buildCache: { shape: { bytes: 'number|null' } },
} as const satisfies Record<keyof DockerCleanupPreview, Kind>

export const dockerCleanupRequestShape = {
  confirm: 'string',
} as const satisfies Record<keyof DockerCleanupRequest, Kind>

export const dockerCleanupAcceptedShape = {
  jobId: 'string',
  action: 'string',
  profile: 'string',
  state: 'string',
} as const satisfies Record<keyof DockerCleanupAccepted, Kind>

export const buildCachePruneRequestShape = {
  confirm: 'string',
} as const satisfies Record<keyof BuildCachePruneRequest, Kind>

export const buildCachePruneResultShape = {
  removedCount: 'number|null',
  reclaimedBytes: 'number|null',
  resultComplete: 'boolean',
} as const satisfies Record<keyof BuildCachePruneResult, Kind>

export const containerStateDetailShape = {
  status: 'string',
  exitCode: 'number',
  restartCount: 'number',
  oomKilled: 'boolean',
  startedAt: 'string|null',
  finishedAt: 'string|null',
  health: 'string|null',
} as const satisfies Record<keyof ContainerStateDetail, Kind>

export const containerRestartPolicyShape = {
  name: 'string',
  maxRetries: 'number',
} as const satisfies Record<keyof ContainerRestartPolicy, Kind>

export const containerMountShape = {
  type: 'string',
  source: 'string',
  destination: 'string',
  readWrite: 'boolean',
} as const satisfies Record<keyof ContainerMount, Kind>

export const containerNetworkDetailShape = {
  name: 'string',
  ipAddress: 'string|null',
} as const satisfies Record<keyof ContainerNetworkDetail, Kind>

export const containerDetailShape = {
  id: 'string',
  fullId: 'string',
  name: 'string',
  image: 'string',
  createdAt: 'string|null',
  platform: 'string',
  state: { shape: containerStateDetailShape },
  restartPolicy: { shape: containerRestartPolicyShape },
  ports: { arrayOf: containerPortShape },
  mounts: { arrayOf: containerMountShape },
  networks: { arrayOf: containerNetworkDetailShape },
  memoryLimitBytes: 'number|null',
  cpuLimit: 'number|null',
} as const satisfies Record<keyof ContainerDetail, Kind>

export const tagImageRequestShape = {
  repository: 'string',
  tag: 'string',
} as const satisfies Record<keyof TagImageRequest, Kind>

export const runImagePortShape = {
  containerPort: 'number',
  hostPort: 'number',
  protocol: 'string',
} as const satisfies Record<keyof RunImagePort, Kind>

export const runImageRestartPolicyShape = {
  name: 'string',
  maxRetries: 'number',
} as const satisfies Record<keyof RunImageRestartPolicy, Kind>

export const runImageEnvShape = {
  name: 'string',
  value: 'string',
} as const satisfies Record<keyof RunImageEnv, Kind>

export const runImageVolumeShape = {
  volume: 'string',
  destination: 'string',
  readOnly: 'boolean',
} as const satisfies Record<keyof RunImageVolume, Kind>

export const runImageRequestShape = {
  name: 'string',
  ports: { arrayOf: runImagePortShape },
  restartPolicy: { shape: runImageRestartPolicyShape },
  env: { arrayOf: runImageEnvShape },
  volumes: { arrayOf: runImageVolumeShape },
  memoryMiB: 'number',
  cpus: 'number',
} as const satisfies Record<keyof RunImageRequest, Kind>

export const runImageResultShape = {
  id: 'string',
  fullId: 'string',
  name: 'string',
  started: 'boolean',
} as const satisfies Record<keyof RunImageResult, Kind>

export const imageLayerShape = {
  createdAt: 'string|null',
  sizeBytes: 'number',
} as const satisfies Record<keyof ImageLayer, Kind>

export const imageDetailShape = {
  id: 'string',
  tags: 'string[]',
  digests: 'string[]',
  sizeBytes: 'number',
  createdAt: 'string|null',
  architecture: 'string',
  os: 'string',
  exposedPorts: 'number[]',
  containers: 'number',
  containerNames: 'string[]',
  layers: { arrayOf: imageLayerShape },
  layerCount: 'number',
} as const satisfies Record<keyof ImageDetail, Kind>

export const imageRemoveResultShape = {
  untagged: 'string[]',
  deleted: 'string[]',
  removedCount: 'number|null',
  truncated: 'boolean',
  resultComplete: 'boolean',
} as const satisfies Record<keyof ImageRemoveResult, Kind>

export const pruneImagesRequestShape = {
  confirm: 'string',
  all: 'boolean',
} as const satisfies Record<keyof PruneImagesRequest, Kind>

export const imagePruneResultShape = {
  untagged: 'string[]',
  deleted: 'string[]',
  removedCount: 'number|null',
  truncated: 'boolean',
  reclaimedBytes: 'number|null',
  all: 'boolean',
  resultComplete: 'boolean',
} as const satisfies Record<keyof ImagePruneResult, Kind>

export const imageListShape = {
  images: { arrayOf: dockerImageShape },
} as const satisfies Record<keyof ImageList, Kind>

export const dockerVolumeShape = {
  name: 'string',
  driver: 'string',
  createdAt: 'string',
  sizeBytes: 'number|null',
  containers: 'number|null',
} as const satisfies Record<keyof DockerVolume, Kind>

export const volumeListShape = {
  volumes: { arrayOf: dockerVolumeShape },
} as const satisfies Record<keyof VolumeList, Kind>

export const createVolumeRequestShape = {
  name: 'string',
  labels: 'record',
} as const satisfies Record<keyof CreateVolumeRequest, Kind>

export const volumeDetailShape = {
  name: 'string',
  driver: 'string',
  createdAt: 'string',
  sizeBytes: 'number|null',
  labels: 'record',
  containers: 'number',
  containerNames: 'string[]',
} as const satisfies Record<keyof VolumeDetail, Kind>

export const pruneVolumesRequestShape = {
  confirm: 'string',
} as const satisfies Record<keyof PruneVolumesRequest, Kind>

export const volumePruneResultShape = {
  removed: 'string[]',
  removedCount: 'number|null',
  truncated: 'boolean',
  reclaimedBytes: 'number|null',
  includesNamedVolumes: 'boolean',
  resultComplete: 'boolean',
} as const satisfies Record<keyof VolumePruneResult, Kind>

export const dockerNetworkShape = {
  id: 'string',
  name: 'string',
  driver: 'string',
  scope: 'string',
  internal: 'boolean',
  containers: 'number',
} as const satisfies Record<keyof DockerNetwork, Kind>

export const createNetworkRequestShape = {
  name: 'string',
  internal: 'boolean',
  subnet: 'string',
} as const satisfies Record<keyof CreateNetworkRequest, Kind>

export const networkSubnetShape = {
  subnet: 'string',
  gateway: 'string',
} as const satisfies Record<keyof NetworkSubnet, Kind>

export const networkContainerShape = {
  name: 'string',
  ipv4Address: 'string',
  ipv6Address: 'string',
} as const satisfies Record<keyof NetworkContainer, Kind>

export const networkDetailShape = {
  id: 'string',
  name: 'string',
  driver: 'string',
  scope: 'string',
  internal: 'boolean',
  subnets: { arrayOf: networkSubnetShape },
  containers: { arrayOf: networkContainerShape },
} as const satisfies Record<keyof NetworkDetail, Kind>

export const pruneNetworksRequestShape = {
  confirm: 'string',
} as const satisfies Record<keyof PruneNetworksRequest, Kind>

export const networkPruneResultShape = {
  removed: 'string[]',
  removedCount: 'number|null',
  truncated: 'boolean',
  resultComplete: 'boolean',
} as const satisfies Record<keyof NetworkPruneResult, Kind>

export const networkListShape = {
  networks: { arrayOf: dockerNetworkShape },
} as const satisfies Record<keyof NetworkList, Kind>

export const engineContainersShape = {
  total: 'number',
  running: 'number',
  paused: 'number',
  stopped: 'number',
} as const satisfies Record<keyof EngineContainers, Kind>

export const engineDiskUsageShape = {
  imagesBytes: 'number',
  containersBytes: 'number',
  volumesBytes: 'number',
  buildCacheBytes: 'number',
  layersBytes: 'number',
} as const satisfies Record<keyof EngineDiskUsage, Kind>

export const engineDaemonShape = {
  storageDriver: 'string',
  loggingDriver: 'string',
  cgroupDriver: 'string',
  cgroupVersion: 'string',
  kernelVersion: 'string',
  operatingSystem: 'string',
  runtimes: 'string[]',
  defaultRuntime: 'string',
  rootless: 'boolean',
  liveRestore: 'boolean',
  minApiVersion: 'string',
} as const satisfies Record<keyof EngineDaemon, Kind>

export const engineCompatibilityShape = {
  status: 'string',
  clientApiVersion: 'string',
} as const satisfies Record<keyof EngineCompatibility, Kind>

export const engineInfoShape = {
  version: 'string',
  apiVersion: 'string',
  os: 'string',
  arch: 'string',
  cpus: 'number',
  memoryBytes: 'number',
  containers: { shape: engineContainersShape },
  images: 'number',
  diskUsage: { shape: engineDiskUsageShape },
  daemon: { shape: engineDaemonShape },
  compatibility: { shape: engineCompatibilityShape },
} as const satisfies Record<keyof EngineInfo, Kind>

export const sshConfigEntryShape = {
  key: 'string',
  value: 'string',
} as const satisfies Record<keyof SshConfigEntry, Kind>

export const sshConfigShape = {
  raw: 'string',
  entries: { arrayOf: sshConfigEntryShape },
} as const satisfies Record<keyof SshConfig, Kind>

export const kubernetesStatusShape = {
  enabled: 'boolean',
} as const satisfies Record<keyof KubernetesStatus, Kind>

export const profileContentsShape = {
  applicable: 'boolean',
  containers: 'number',
  images: 'number',
  volumes: 'number',
} as const satisfies Record<keyof ProfileContents, Kind>

export const kubernetesConfirmRequestShape = {
  confirm: 'string',
} as const satisfies Record<keyof KubernetesConfirmRequest, Kind>

export const containerLogsShape = {
  lines: 'string[]',
  truncated: 'boolean',
} as const satisfies Record<keyof ContainerLogs, Kind>

export const actionEntryShape = {
  startedAt: 'string',
  action: 'string',
  outcome: 'string',
  detail: 'string|null',
} as const satisfies Record<keyof ActionEntry, Kind>

export const actionListShape = {
  entries: { arrayOf: actionEntryShape },
} as const satisfies Record<keyof ActionList, Kind>

export const healthShape = {
  status: 'string',
} as const satisfies Record<keyof Health, Kind>

export const apiErrorShape = {
  error: {
    shape: { code: 'string', message: 'string', details: 'record' },
  },
} as const satisfies Record<keyof ApiErrorBody, Kind>

export const jobOutputEventShape = {
  jobId: 'string',
  profile: 'string',
  seq: 'number',
  line: 'string',
} as const satisfies Record<keyof JobOutputEvent, Kind>

export const jobFinishedEventShape = {
  jobId: 'string',
  profile: 'string',
  state: 'string',
  finishedAt: 'string',
  exitCode: 'number|null',
} as const satisfies Record<keyof JobFinishedEvent, Kind>

export const metricEventShape = {
  profile: 'string',
  scope: 'string',
  takenAt: 'string',
  cpuPercent: 'number',
  memoryBytes: 'number',
  diskBytes: 'number|null',
} as const satisfies Record<keyof MetricEvent, Kind>

/** id, name and exitCode are optional on the wire; contract.test.ts maps this with partial. */
export const dockerEventShape = {
  profile: 'string',
  type: 'string',
  action: 'string',
  id: 'string',
  name: 'string',
  exitCode: 'number',
} as const satisfies Record<keyof DockerEvent, Kind>

export const dockerEventsDroppedShape = {
  profile: 'string',
} as const satisfies Record<keyof DockerEventsDropped, Kind>
