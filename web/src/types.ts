export type Tool = {
  id?: string
  name: string
  installed: boolean
  version?: string
  custom: boolean
  checkable: boolean
}

export type Distro = {
  id: string
  name: string
  pkgManager: string
  firewall: string
}

export type DistroInfo = {
  selected: string
  detected: string
  options: Distro[]
  root: boolean
}

export type SiteMode = '' | 'proxy' | 'static' | 'combined'

export type SiteConfig = {
  mode: SiteMode
  domains: string[]
  www: boolean
  staticDir: string
  spa: boolean
  apiPrefix: string
  apiApp: string
  apiPort: number
}

export type SiteInfo = {
  site: SiteConfig
  domains: string[]
  preview: string
  caddyInstalled: boolean
  caddyfile: string
  serverIps: string[]
  applied?: { changed: boolean; backup?: string }
}

export type CheckResult = {
  id: string
  label: string
  status: 'ok' | 'warn' | 'fail' | 'skip'
  message: string
  durationMs: number
}

export type App = {
  id: string
  name: string
  repoUrl: string
  branch: string
  runtime: string
  workdir: string
  installCmd: string
  buildCmd: string
  startCmd: string
  port: number
  domain: string
  env: Record<string, string>
  webhookSecret?: string
  createdAt: string
  accessMethod: AccessMethod
  accessUser: string
  hasToken: boolean
  site: SiteConfig
  // Set for a site that was already on the server and is now deployed from here.
  adoption?: { buildDir: string; keepRemote: boolean; ownerUid: number; ownerGid: number; serviceUnit?: string }
  // Set for a part of a project (a monorepo folder).
  projectId?: string
  subdir?: string
  kind?: PartKind
}

export type PartKind = 'frontend' | 'backend' | 'build'

export type EnvVar = { key: string; value: string }

export type ScanFolder = {
  path: string
  name: string
  kind: PartKind | 'skip'
  why: string
  framework: string
  buildCmd: string
  startCmd: string
  outputDir: string
  env: EnvVar[]
  hasPrisma: boolean
  packageJson: boolean
}

export type ProjectScan = {
  repoUrl: string
  branch: string
  scan: { workspaces: boolean; packageManager: string; installCmd: string; folders: ScanFolder[] }
}

export type ProjectPart = App & { status: string; installed: boolean }

export type Project = {
  id: string
  name: string
  repoUrl: string
  branch: string
  workdir: string
  installCmd: string
  accessMethod: AccessMethod
  accessUser: string
  hasToken: boolean
  webhookSecret?: string
  ownsFolder: boolean
  createdAt: string
  parts: ProjectPart[]
  lastDeploy: DeployLog | null
  deploying: string
}

export type PartInput = {
  path: string
  kind: PartKind | 'skip'
  name?: string
  buildCmd: string
  startCmd: string
  outputDir: string
  port?: number
  domain: string
  www: boolean
  env: Record<string, string>
}

export type RepoAccessInput = {
  repoUrl: string
  branch: string
  accessMethod: AccessMethod
  accessToken?: string
  accessUser?: string
  keyId?: string
}

export type AccessMethod = 'none' | 'ssh' | 'token' | 'system'

export type DeployKey = { publicKey: string; fingerprint: string }

export type AppAccess = {
  method: AccessMethod
  repoUrl: string
  accessUser: string
  hasToken: boolean
  key: DeployKey | null
}

export type CreateAppBody = Partial<Omit<App, 'id' | 'createdAt' | 'hasToken' | 'adoption'>> & {
  accessToken?: string
  adopt?: boolean
  buildDir?: string
}

export type UpdateAppBody = {
  branch: string
  runtime: string
  installCmd: string
  buildCmd: string
  startCmd: string
  port: number
}

export type ServiceAction = 'start' | 'stop' | 'restart'

export type SystemInfo = { appsDir: string; dataDir: string; root: boolean; auth: boolean; authMode: 'none' | 'owner' | 'accounts'; version: string }

export type DeployLog = {
  id: string
  appId: string
  jobId: string
  trigger: string
  status: string
  startedAt: string
  finishedAt: string | null
  logPath: string
}

export type WsLine = {
  jobId: string
  stream: 'stdout' | 'stderr' | 'system'
  text: string
  done?: boolean
  code?: number
}

export type PgStatus = {
  connected: boolean
  installed: boolean
  root: boolean
  canBootstrap: boolean
  needsPassword: boolean
  source?: string
  version?: string
  host?: string
  port?: string
  error?: string
}

export type PgDatabase = { name: string; owner: string; sizeBytes: number; protected: boolean }

export type PgRole = {
  name: string
  canLogin: boolean
  superuser: boolean
  databases: number
  protected: boolean
}

export type PgCredentials = {
  database: string
  user: string
  password: string
  host: string
  port: string
  url: string
}

export type PgTable = {
  schema: string
  name: string
  kind: string
  estimatedRows: number
  sizeBytes: number
}

export type PgColumn = {
  name: string
  type: string
  nullable: boolean
  default: string
  primaryKey: boolean
}

export type PgTableInfo = {
  columns: PgColumn[]
  indexes: { name: string; definition: string }[]
}

export type PgResult = {
  columns: string[]
  rows: (string | null)[][]
  rowCount: number
  truncated: boolean
  command: string
  error?: string
  durationMs: number
}

export type PgRows = PgResult & { total: number }

export type PgColumnDef = {
  name: string
  type: string
  notNull: boolean
  primaryKey: boolean
  default: string
}

export type MetricSample = {
  t: number
  cpu: number
  memUsed: number
  memTotal: number
  swapUsed: number
  swapTotal: number
  load1: number
  load5: number
  load15: number
  netRx: number
  netTx: number
  diskUsed: number
  diskTotal: number
  uptime: number
}

export type AppMetric = {
  id: string
  name: string
  port: number
  domain: string
  state: string
  subState: string
  memBytes: number
  cpu: number
  restarts: number
  since: string
}

export type MetricsResponse = {
  current: MetricSample
  cpus: number
  hostname: string
  interval: number
  apps: AppMetric[]
  history?: MetricSample[]
}

export type ListeningPort = {
  port: number
  proto: string
  addresses: string[]
  exposure: 'public' | 'local'
  process: string
  pid: number
  app?: string
  protected: boolean
}

export type FwRule = {
  port: string
  proto: string
  service: string
  action: string
  from: string
  protected: boolean
  managed: boolean
}

export type FwStatus = {
  installed: boolean
  backend?: string
  active?: boolean
  rules?: FwRule[]
  protected?: string[]
}

// ---- discovery and management of what already runs on the server ----

export type ServiceRow = {
  unit: string
  name: string
  description: string
  load: string
  active: string
  sub: string
  enabled: string
  path: string
  origin: 'custom' | 'package' | 'runtime'
  protected: boolean
  why?: string
  app?: string
  appId?: string
  self?: boolean
}

export type ServiceDetail = ServiceRow & {
  execStart: string
  workingDirectory: string
  user: string
  mainPid: number
  memoryBytes: number
  activeSince: string
  restarts: number
  unitFile: string
}

export type CaddySite = {
  kind: 'global' | 'snippet' | 'site'
  head: string
  addresses: string[] | null
  body: string
  raw: string
  managed: boolean
  braceless: boolean
  upstreams: string[] | null
  roots: string[] | null
  redirects: string[] | null
  features: string[] | null
  app?: string
  appId?: string
  index: number
}

export type CaddyScan = {
  installed: boolean
  running: boolean
  path: string
  exists: boolean
  content: string
  sites: CaddySite[]
  hasManagedSection: boolean
  valid?: boolean
  problem?: string
}

export type CaddyBackup = { name: string; time: string; size: number }

export type DbEngine = {
  id: string
  name: string
  installed: boolean
  running: boolean
  version: string
  binary: string
  port: number
  exposure: '' | 'public' | 'local'
  units: string[]
  process: string
  managed: boolean
}

export type SqliteFile = { path: string; size: number; modified: string; root: string; app?: string; appId?: string }

export type DbDiscovery = { engines: DbEngine[]; sqlite: SqliteFile[]; scanned: string[] }

export type DirListing = {
  path: string
  parent: string
  dirs: { name: string; path: string }[]
  writable: boolean
  hidden: boolean
}

export type AppsDir = { path: string; default: string; custom: boolean }

// ---- sites found in the Caddyfile ----

export type SiteProject = {
  buildDir: string
  buildExists: boolean
  hasIndex: boolean
  builtAt: string
  projectDir: string
  outputDir: string
  framework: string
  buildCmd: string
  installCmd: string
  nodeSetup: string
  prisma: boolean
  packageName: string
  isGit: boolean
  repoUrl: string
  repoWebUrl: string
  branch: string
  commit: string
  updatedAt: string
  updatedBy: string
  notes: string[]
}

export type SiteUpstream = {
  target: string
  port: number
  local: boolean
  found: boolean
  process: string
  unit: string
  userUnit: string
  docker: boolean
  public: boolean
  service?: { unit: string; description: string; workingDirectory: string; execStart: string; user: string; active: string }
  project?: SiteProject
  app?: string
  appId?: string
}

export type DiscoveredSite = {
  addresses: string[]
  kind: 'frontend' | 'backend' | 'frontend+backend' | 'redirect' | 'other'
  managed: boolean
  app?: string
  appId?: string
  features: string[]
  projects: SiteProject[]
  upstreams: SiteUpstream[]
  redirects: string[]
}

export type SitesScan = {
  installed: boolean
  running: boolean
  path: string
  exists: boolean
  problem?: string
  sites: DiscoveredSite[]
}


export type WebhookDelivery = {
  id: number
  appId: string
  at: string
  event: string
  result: 'deployed' | 'queued' | 'ignored' | 'rejected'
  detail: string
  delivery: string
  remote: string
}

export type WebhookBase = { url: string; source: '' | 'webhook-domain' | 'console-domain'; webhookDomain: string; consoleDomain: string }

export type AdoptItem = {
  name: string
  repoUrl: string
  branch: string
  runtime: string
  workdir: string
  installCmd: string
  buildCmd: string
  startCmd?: string
  port?: number
  accessMethod: AccessMethod
  buildDir?: string
  serviceUnit?: string
}

export type AdoptResult = { name: string; ok: boolean; error?: string; app?: App }
