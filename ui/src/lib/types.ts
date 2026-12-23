/* The JSON of the local API. */

export interface ApiError {
  code: string;
  args?: Record<string, string>;
}

export type Lang = 'en' | 'vi';
export type Theme = 'system' | 'light' | 'dark';
export type AwakeMode = 'off' | 'jobs' | 'always';
export type JobState = 'running' | 'done' | 'failed' | 'stopped' | 'lost';

/** A machine may hold both, one or neither. */
export interface Roles {
  is_host: boolean;
  is_client: boolean;
}

export interface AppState extends Roles {
  lang: Lang | '';
  system_lang: Lang;
  theme: Theme;
  has_token: boolean;
  hostname: string;
  user: string;
  platform: string;
  version: string;
  alias: string;
  host_addr: string;
  /** What this host calls itself to machines looking for one; only on a host. */
  name?: string;
  /** How Claude Desktop connects to this machine; only on a host. */
  mcp?: { config: string; file: string };
  command?: CommandState;
}

/** The boxherd command on PATH. */
export interface CommandState {
  state: 'none' | 'installed' | 'self' | 'link' | 'file' | 'unavailable';
  path: string;
  target?: string;
  shadow?: string;
}

export interface Metrics {
  cpu_percent: number;
  cpus: number;
  load1: number;
  mem_total_bytes: number;
  mem_used_bytes: number;
  disk_total_bytes: number;
  disk_free_bytes: number;
  uptime_seconds: number;
}

export interface Report {
  memory_gb: number;
  claude_path: string;
  claude_version: string;
  logged_in: boolean;
  /** How Claude Code is signed in; releases before logout do not say. */
  login?: 'token' | 'own' | '';
  problem?: string;
  awake: AwakeMode;
  awake_error?: string;
  service: boolean;
  running: { name: string; started: string }[] | null;
  metrics?: Metrics;
}

export interface Project {
  name: string;
  path: string;
  allow: string[] | null;
}

export interface Sample {
  cpu_percent: number;
}

export interface Machine {
  id: string;
  alias: string;
  os: string;
  arch: string;
  description: string;
  tags: string[];
  projects: Project[];
  last_seen?: string;
  latency_ms?: number;
  report?: Report;
  pending_removal: boolean;
  status: '' | 'ready' | 'working' | 'attention' | 'offline';
  problem?: string;
  history: Sample[];
}

export interface Machines {
  machines: Machine[];
  checked: boolean;
  refreshing: boolean;
  error?: ApiError;
}

export interface Operation {
  id: string;
  machine: string;
  state: 'running' | 'done' | 'error';
  result?: { version: string };
  error?: ApiError;
  started: string;
}

export interface Invite {
  active: boolean;
  invite?: string;
  expires?: string;
  alias?: string;
  error?: ApiError;
}

export interface JobRef {
  name: string;
  machine: string;
  project?: string;
  prompt: string;
  state: JobState;
  updated: string;
}

export interface Turn {
  n: number;
  state: JobState;
  prompt: string;
  model?: string;
  result?: string;
  error?: string;
  /** The turn failed for want of a login. */
  signed_out?: boolean;
  denials?: string[];
  started: string;
}

export interface Job {
  ref: JobRef;
  job?: { state: JobState; dir: string; turns?: Turn[] };
  error?: ApiError;
}

export interface Events {
  lines: unknown[];
  offset: number;
}

export interface Started {
  started: string[];
  failed: { machine: string; error: ApiError }[];
}

export interface ClientView {
  paired: boolean;
  alias: string;
  host_addr: string;
  ssh_on: boolean;
  awake: AwakeMode;
  report?: Report;
}

export interface JoinPlan {
  alias: string;
  host_addrs: string[];
  expires?: string;
  ssh_command: string;
  /** The host's key is also accepted from this network's subnet. */
  lan: boolean;
}

/** What a person compares before joining a host found on the network. */
export interface Compare {
  code: string;
  host: string;
  addr: string;
}

export interface JoinView {
  state: 'idle' | 'running' | 'done' | 'error';
  stage?: string;
  command?: string;
  compare?: Compare;
  result?: { alias: string; warning?: ApiError };
  error?: ApiError;
}

/** A host that answered a search. */
export interface FoundHost {
  name: string;
  host_id: string;
  addr: string;
  port: number;
  tailscale: boolean;
}

/** A machine asking to join this host. */
export interface JoinRequest {
  id: string;
  name: string;
  addr: string;
  code: string;
  state: 'waiting' | 'approved' | 'paired' | 'failed' | 'rejected' | 'expired' | 'cancelled';
  alias?: string;
  error?: ApiError;
}

/** Whether this host can be found, and who asked to join. */
export interface Discovery {
  on: boolean;
  expires?: string;
  addresses: string[];
  requests: JoinRequest[];
  /** A join was refused for the number of attempts since it was switched on. */
  too_many?: boolean;
}

/** What is known about newer releases, and about an update under way. */
export interface UpdateState {
  current: string;
  /** Why current cannot be compared with releases. */
  build?: 'development' | 'unknown';
  /** Whether the daily check is on. */
  auto: boolean;
  checked: boolean;
  /** A newer version that is not installed yet. */
  available?: string;
  check_error?: ApiError;
  /** Why this program cannot replace itself. */
  blocked?: ApiError;
  /** How an install failed. */
  error?: ApiError;
  stage?: 'downloading' | 'verifying' | 'installing';
  installed?: string;
  restart: 'relaunch' | 'app' | 'ui';
}
