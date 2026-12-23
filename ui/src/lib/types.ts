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
  result?: string;
  error?: string;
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
  expires: string;
  ssh_command: string;
}

export interface JoinView {
  state: 'idle' | 'running' | 'done' | 'error';
  stage?: string;
  command?: string;
  result?: { alias: string; warning?: ApiError };
  error?: ApiError;
}
