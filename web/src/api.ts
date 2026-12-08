import type {
  App,
  AppAccess,
  CreateAppBody,
  DeployKey,
  FwStatus,
  ListeningPort,
  SystemInfo,
  DeployLog,
  DistroInfo,
  PgColumnDef,
  PgCredentials,
  PgDatabase,
  PgResult,
  PgRole,
  PgRows,
  PgStatus,
  PgTable,
  PgTableInfo,
  MetricsResponse,
  ServiceAction,
  SiteConfig,
  SiteInfo,
  CheckResult,
  Tool,
  UpdateAppBody,
  ServiceRow,
  ServiceDetail,
  CaddyScan,
  CaddyBackup,
  DbDiscovery,
  DirListing,
  AppsDir,
  SitesScan,
  WebhookDelivery,
  WebhookBase,
  AdoptItem,
  AdoptResult,
  PartInput,
  Project,
  ProjectScan,
  RepoAccessInput,
} from './types'

const SITE_URL = import.meta.env.VITE_SITE_URL ?? 'http://localhost:3000'

export const LOGIN_URL = `${SITE_URL}/login`

// How this server signs people in; set by App once /api/auth/status answers.
// With the owner password the console shows its own sign-in screen; with
// accounts it hands over to the site's login page.
let authMode: 'none' | 'owner' | 'accounts' = 'accounts'
export function setAuthMode(m: 'none' | 'owner' | 'accounts') {
  authMode = m
}

function goToLogin(): never {
  if (authMode === 'owner') {
    window.dispatchEvent(new Event('dh:unauthorized'))
    throw new ApiError('not signed in', 'unauthorized')
  }
  window.location.assign(LOGIN_URL)
  throw new Error('not signed in')
}

// An error from the agent. code is set when the caller can act on it, for
// example "needs_root" means ask for the sudo password and try again.
export class ApiError extends Error {
  code?: string
  constructor(message: string, code?: string) {
    super(message)
    this.code = code
  }
}

async function request<T>(path: string, opts?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    headers: { 'Content-Type': 'application/json' },
    ...opts,
  })
  // A 401 from the sign-in endpoints themselves is a wrong password, not an expired session.
  if (res.status === 401 && !path.startsWith('/api/auth/')) goToLogin()
  if (!res.ok) {
    const body = await res.json().catch(() => ({ error: res.statusText }))
    throw new ApiError(body.error || `request failed: ${res.status}`, body.code)
  }
  if (res.status === 204) return undefined as T
  return res.json()
}

const post = (body?: object): RequestInit => ({
  method: 'POST',
  body: body === undefined ? undefined : JSON.stringify(body),
})
const tablePath = (db: string, schema: string, table: string) =>
  `/api/pg/databases/${db}/tables/${encodeURIComponent(schema)}/${encodeURIComponent(table)}`

export const fw = {
  ports: () => request<ListeningPort[]>('/api/firewall/ports'),
  status: (sudoPassword?: string) =>
    request<FwStatus>('/api/firewall/status', post({ sudoPassword })),
  allow: (port: string, proto: string, sudoPassword?: string) =>
    request<{ status: string }>('/api/firewall/allow', post({ port, proto, sudoPassword })),
  remove: (port: string, proto: string, sudoPassword?: string) =>
    request<{ status: string }>('/api/firewall/remove', post({ port, proto, sudoPassword })),
  enable: (sudoPassword?: string) =>
    request<{ message: string }>('/api/firewall/enable', post({ sudoPassword })),
  disable: (sudoPassword?: string) =>
    request<{ status: string }>('/api/firewall/disable', post({ sudoPassword })),
}

export const projects = {
  list: () => request<Project[]>('/api/projects'),
  get: (id: string) => request<Project>(`/api/projects/${id}`),
  newKey: () => request<{ keyId: string; publicKey: string; fingerprint: string }>('/api/projects/key', post({})),
  scan: (access: RepoAccessInput) => request<ProjectScan>('/api/projects/scan', post(access)),
  rescan: (id: string) => request<ProjectScan>(`/api/projects/${id}/scan`),
  create: (body: RepoAccessInput & { name: string; workdir?: string; installCmd: string; parts: PartInput[]; sudoPassword?: string }) =>
    request<Project>('/api/projects', post(body)),
  update: (id: string, body: { branch: string; installCmd: string }) =>
    request<Project>(`/api/projects/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  addParts: (id: string, parts: PartInput[], sudoPassword?: string) =>
    request<Project>(`/api/projects/${id}/parts`, post({ parts, sudoPassword })),
  deploy: (id: string) => request<{ status: string; jobId: string }>(`/api/projects/${id}/deploy`, post({})),
  logs: (id: string) => request<DeployLog[]>(`/api/projects/${id}/logs`),
  webhookLog: (id: string) => request<WebhookDelivery[]>(`/api/projects/${id}/webhook-log`),
  remove: (id: string, body: { sudoPassword?: string; database?: string }) =>
    request<{ removedFolder: string; problems: string[] }>(`/api/projects/${id}`, { method: 'DELETE', body: JSON.stringify(body) }),
}

export const pg = {
  status: () => request<PgStatus>('/api/pg/status'),
  connect: (sudoPassword?: string) =>
    request<PgStatus>('/api/pg/connect', post(sudoPassword ? { sudoPassword } : undefined)),
  databases: () => request<PgDatabase[]>('/api/pg/databases'),
  createDatabase: (name: string) => request<{ name: string }>('/api/pg/databases', post({ name })),
  dropDatabase: (name: string) => request<void>(`/api/pg/databases/${name}`, { method: 'DELETE' }),
  roles: () => request<PgRole[]>('/api/pg/roles'),
  createRole: (name: string, password = '') =>
    request<{ name: string; password: string }>('/api/pg/roles', post({ name, password })),
  resetPassword: (name: string) =>
    request<{ name: string; password: string }>(`/api/pg/roles/${name}/password`, post({})),
  dropRole: (name: string) => request<void>(`/api/pg/roles/${name}`, { method: 'DELETE' }),
  provision: (name: string) => request<PgCredentials>('/api/pg/provision', post({ name })),
  tables: (db: string) => request<PgTable[]>(`/api/pg/databases/${db}/tables`),
  tableInfo: (db: string, schema: string, table: string) =>
    request<PgTableInfo>(tablePath(db, schema, table)),
  rows: (
    db: string,
    schema: string,
    table: string,
    o: { limit: number; offset: number; sort?: string; desc?: boolean },
  ) => {
    const q = new URLSearchParams({ limit: String(o.limit), offset: String(o.offset) })
    if (o.sort) q.set('sort', o.sort)
    if (o.desc) q.set('dir', 'desc')
    return request<PgRows>(`${tablePath(db, schema, table)}/rows?${q}`)
  },
  createTable: (db: string, schema: string, name: string, columns: PgColumnDef[]) =>
    request<{ sql: string }>(`/api/pg/databases/${db}/tables`, post({ schema, name, columns })),
  dropTable: (db: string, schema: string, table: string) =>
    request<void>(tablePath(db, schema, table), { method: 'DELETE' }),
  query: (db: string, sql: string) =>
    request<PgResult[]>(`/api/pg/databases/${db}/query`, post({ sql })),
}

export type AuthStatus = {
  mode: 'none' | 'owner' | 'accounts'
  signedIn: boolean
  configured?: boolean
  needsSetupCode?: boolean
}

export const auth = {
  status: async (): Promise<AuthStatus> => {
    const res = await fetch('/api/auth/status')
    if (!res.ok) throw new ApiError('could not reach the agent')
    return res.json()
  },
  login: (password: string) => request<{ status: string }>('/api/auth/login', post({ password })),
  setup: (password: string, code?: string) =>
    request<{ status: string }>('/api/auth/setup', post({ password, code })),
  changePassword: (currentPassword: string, newPassword: string) =>
    request<{ status: string }>('/api/auth/password', post({ currentPassword, newPassword })),
}

export const services = {
  list: () => request<ServiceRow[]>('/api/services'),
  get: (unit: string) => request<ServiceDetail>(`/api/services/${encodeURIComponent(unit)}`),
  action: (unit: string, action: string, sudoPassword?: string) =>
    request<ServiceDetail>(`/api/services/${encodeURIComponent(unit)}/${action}`, post(sudoPassword ? { sudoPassword } : undefined)),
}

type CaddyChange = { applied: { changed: boolean; backup?: string }; scan?: CaddyScan }
export const caddy = {
  scan: (sudoPassword?: string) => request<CaddyScan>('/api/caddy/scan', post(sudoPassword ? { sudoPassword } : undefined)),
  addBlock: (text: string, sudoPassword?: string) =>
    request<CaddyChange>('/api/caddy/blocks/add', post({ text, sudoPassword })),
  editBlock: (original: string, text: string, sudoPassword?: string) =>
    request<CaddyChange>('/api/caddy/blocks/edit', post({ original, text, sudoPassword })),
  deleteBlock: (original: string, sudoPassword?: string) =>
    request<CaddyChange>('/api/caddy/blocks/delete', post({ original, sudoPassword })),
  saveFile: (base: string, text: string, sudoPassword?: string) =>
    request<CaddyChange>('/api/caddy/file', post({ base, text, sudoPassword })),
  validate: (text?: string, sudoPassword?: string) =>
    request<{ valid: boolean; message?: string }>('/api/caddy/validate', post({ text, sudoPassword })),
  reload: (sudoPassword?: string) => request<{ status: string }>('/api/caddy/reload', post(sudoPassword ? { sudoPassword } : undefined)),
  backups: () => request<CaddyBackup[]>('/api/caddy/backups'),
  restore: (name: string, sudoPassword?: string) => request<CaddyChange>('/api/caddy/restore', post({ name, sudoPassword })),
}

export const sites = {
  scan: (sudoPassword?: string) => request<SitesScan>('/api/sites/scan', post(sudoPassword ? { sudoPassword } : undefined)),
}

export const discovery = {
  databases: (paths: string[] = []) => {
    const q = new URLSearchParams()
    paths.forEach((p) => q.append('path', p))
    return request<DbDiscovery>(`/api/databases/discover${q.size ? `?${q}` : ''}`)
  },
}

export const folders = {
  list: (path?: string, hidden = false) => {
    const q = new URLSearchParams()
    if (path) q.set('path', path)
    if (hidden) q.set('hidden', '1')
    return request<DirListing>(`/api/fs/dirs?${q}`)
  },
  mkdir: (parent: string, name: string) => request<{ path: string }>('/api/fs/mkdir', post({ parent, name })),
  getAppsDir: () => request<AppsDir>('/api/system/apps-dir'),
  setAppsDir: (path: string) => request<AppsDir>('/api/system/apps-dir', { method: 'PUT', body: JSON.stringify({ path }) }),
}

export const api = {
  logout: () => request<{ status: string }>('/api/auth/logout', { method: 'POST' }),
  systemStatus: () => request<Tool[]>('/api/system/status'),
  getDistro: () => request<DistroInfo>('/api/system/distro'),
  setDistro: (id: string) =>
    request<{ selected: string }>('/api/system/distro', {
      method: 'PUT',
      body: JSON.stringify({ id }),
    }),
  createCustomTool: (body: { name: string; checkCmd: string; installCmd: string }) =>
    request<{ id: string }>('/api/system/custom-tools', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  deleteCustomTool: (id: string) =>
    request<void>(`/api/system/custom-tools/${id}`, { method: 'DELETE' }),
  installCustomTool: (id: string) =>
    request<{ jobId: string }>(`/api/system/custom-tools/${id}/install`, { method: 'POST' }),
  installTool: (tool: string, sudoPassword?: string) =>
    request<{ jobId: string }>(`/api/system/install/${tool}`, post(sudoPassword ? { sudoPassword } : undefined)),
  getWebhookDomain: () => request<{ domain: string }>('/api/system/webhook-domain'),
  setWebhookDomain: (domain: string, sudoPassword?: string) =>
    request<{ domain: string }>('/api/system/webhook-domain', { method: 'PUT', body: JSON.stringify({ domain, sudoPassword }) }),
  webhookBase: () => request<WebhookBase>('/api/system/webhook-base'),
  webhookLog: (id: string) => request<WebhookDelivery[]>(`/api/apps/${id}/webhook-log`),
  adoptMany: (items: AdoptItem[]) =>
    request<{ results: AdoptResult[] }>('/api/apps/adopt-many', { method: 'POST', body: JSON.stringify({ items }) }),
  getConsoleDomain: () => request<{ domain: string; serverIps: string[] }>('/api/system/console-domain'),
  setConsoleDomain: (domain: string, sudoPassword?: string) =>
    request<{ domain: string }>('/api/system/console-domain', { method: 'PUT', body: JSON.stringify({ domain, sudoPassword }) }),

  listApps: () => request<App[]>('/api/apps'),
  getApp: (id: string) => request<App>(`/api/apps/${id}`),
  systemInfo: () => request<SystemInfo>('/api/system/info'),
  metrics: (history = false) => request<MetricsResponse>(`/api/metrics${history ? '?history=1' : ''}`),
  logSources: () => request<{ id: string; label: string; kind: string }[]>('/api/logs/sources'),
  getAccess: (id: string) => request<AppAccess>(`/api/apps/${id}/access`),
  setAccess: (
    id: string,
    body: { method: string; repoUrl?: string; token?: string; tokenUser?: string },
  ) => request<AppAccess>(`/api/apps/${id}/access`, { method: 'PUT', body: JSON.stringify(body) }),
  regenerateKey: (id: string) =>
    request<DeployKey>(`/api/apps/${id}/access/key`, { method: 'POST' }),
  testAccess: (id: string) =>
    request<{ ok: boolean; message: string }>(`/api/apps/${id}/access/test`, { method: 'POST' }),
  probeAccess: (repoUrl: string, branch: string) =>
    request<{ ok: boolean; message: string; repoUrl: string }>('/api/access/probe', { method: 'POST', body: JSON.stringify({ repoUrl, branch }) }),
  createApp: (body: CreateAppBody) =>
    request<App>('/api/apps', { method: 'POST', body: JSON.stringify(body) }),
  updateApp: (id: string, body: UpdateAppBody, sudoPassword?: string) =>
    request<{ app: App; needsServiceUpdate: boolean }>(`/api/apps/${id}`, {
      method: 'PUT',
      body: JSON.stringify({ ...body, sudoPassword }),
    }),
  deleteApp: (id: string, opts: { sudoPassword?: string; deleteFiles?: boolean } = {}) =>
    request<void>(`/api/apps/${id}`, { method: 'DELETE', body: JSON.stringify(opts) }),
  getSite: (id: string) => request<SiteInfo>(`/api/apps/${id}/site`),
  putSite: (id: string, site: Partial<SiteConfig>, sudoPassword?: string) =>
    request<SiteInfo>(`/api/apps/${id}/site`, { method: 'PUT', body: JSON.stringify({ site, sudoPassword }) }),
  runChecks: (id: string) =>
    request<{ checks: CheckResult[]; showLogs: boolean; serverIps: string[] }>(`/api/apps/${id}/checks`, { method: 'POST' }),
  getEnv: (id: string) => request<{ env: Record<string, string> }>(`/api/apps/${id}/env`),
  putEnv: (id: string, env: Record<string, string>) =>
    request<{ env: Record<string, string> }>(`/api/apps/${id}/env`, { method: 'PUT', body: JSON.stringify({ env }) }),

  deploy: (id: string) =>
    request<{ jobId: string }>(`/api/apps/${id}/deploy`, { method: 'POST' }),
  writeSystemd: (id: string) =>
    request<{ unitFile: string; output: string; warning?: string }>(
      `/api/apps/${id}/systemd`,
      { method: 'POST' },
    ),
  appStatus: (id: string) => request<{ status: string; installed: boolean }>(`/api/apps/${id}/status`),
  serviceAction: (id: string, action: ServiceAction, sudoPassword?: string) =>
    request<{ status: string }>(`/api/apps/${id}/service/${action}`, post(sudoPassword ? { sudoPassword } : undefined)),
  moveFolder: (id: string, workdir: string, sudoPassword?: string) =>
    request<App>(`/api/apps/${id}/folder`, { method: 'POST', body: JSON.stringify({ workdir, sudoPassword }) }),
  deployLogs: (id: string) => request<DeployLog[]>(`/api/apps/${id}/logs`),
  journal: (id: string) => request<{ log: string }>(`/api/apps/${id}/journal`),
}

export function wsUrl(jobId: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${proto}//${window.location.host}/ws?job=${encodeURIComponent(jobId)}`
}

export function termWsUrl(): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${proto}//${window.location.host}/api/terminal`
}

export function logWsUrl(source: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${proto}//${window.location.host}/api/logs/stream?source=${encodeURIComponent(source)}&lines=200`
}
