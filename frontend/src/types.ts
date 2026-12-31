// The shapes that arrive from the Go side.
import type { OS } from './system'

export type Kind = 'service' | 'agent' | 'model' | 'runtime' | 'package' | 'program'

export interface Item {
  id: string
  kind: Kind
  name: string
  blurb?: string
  version?: string
  source: string
  publisher?: string
  path?: string
  size?: number
  when?: number
  tool?: string
  brand?: string
  icon?: boolean
  dep?: boolean
  facts?: [string, string][]
  tags?: string
  web?: string
  can?: string[]
}

export interface Result {
  id: string
  label: string
  items: Item[] | null
  ms: number
  at: number
  err?: string
  old?: boolean
}

export interface Loaded {
  name: string
  size: number
  vram: number
  until?: number
}

export interface State {
  state: 'running' | 'starting' | 'stopping'
  ports?: number[]
  open?: boolean
  url?: string
  pid?: number
  count?: number
  cpu: number
  mem: number
  since?: number
  mine?: boolean
  held?: boolean
  loaded?: Loaded[]
}

export interface Other extends State {
  id: string
  name: string
  tool?: string
  brand?: string
  path?: string
}

export interface Live {
  items: Record<string, State>
  others: Other[] | null
}

export interface Fix {
  label: string
  method: string
  args: Record<string, unknown>
}

export interface Task {
  id: string
  kind: 'install' | 'update' | 'uninstall' | 'pull' | 'delete' | 'backup'
  title: string
  item?: string
  items?: string[] // when it is about several
  tool?: string
  state: 'queued' | 'running' | 'done' | 'failed' | 'cancelled'
  step?: string
  progress: number
  err?: string
  note?: string
  fix?: Fix
  added: number
  started?: number
  ended?: number
}

export interface Update {
  latest: string
  winget?: string
}

export interface Updates {
  at: number
  busy: boolean
  items: Record<string, Update> | null
}

export interface Drive {
  root: string
  label: string
  fs: string
  fixed: boolean
  total: number
  free: number
}

export interface Drives {
  busy: boolean
  files: number
  ms: number
  at: number
  table: boolean
  list: Drive[] | null
}

export interface Settings {
  holdGpu: boolean
  theme: 'system' | 'light' | 'dark'
  updates: boolean
  drives: boolean
  showDeps: boolean
  folder: string
  skipUpdates: Record<string, string> | null
}

export interface Method {
  via: 'winget' | 'npm' | 'uv' | 'docker' | 'cask' | 'github' | 'node' | 'python' | 'vscode' | 'system' | 'brew' | 'clt' | 'script'
  pkg: string
  node?: string
  python?: string
  scripts?: string[]
  disk?: number
}

export interface Tool {
  id: string
  name: string
  kind: Kind
  group: string
  brand: string
  blurb: string
  home: string
  words?: string
  install?: Method[]
  note?: string
  cmd?: string
  config?: string[]
}

export interface ModelSize {
  tag: string
  gb: number
  ctx: number
}

export interface Model {
  name: string
  title: string
  brand: string
  by: string
  blurb: string
  use: 'chat' | 'code' | 'small' | 'vision' | 'embed'
  can?: string[]
  sizes: ModelSize[]
}

export interface Gpu {
  name: string
  vram: number
  shared?: boolean // it uses the memory of the computer
}

export interface Boot {
  version: string
  sources: Result[]
  live: Live
  settings: Settings
  tasks: Task[] | null
  updates: Updates
  drives: Drives
  gpus: Gpu[] | null
  ram: number
  tools: Tool[]
  groups: [string, string][]
  models: Model[]
  home: string
  os: OS
  distro: string
  winget: boolean
  shops: Via[]
  names: Record<string, string>
  copies: string[][] | null
}

export interface Plan {
  steps: string[]
  ask: boolean
  stop?: string
}

export type Via = 'winget' | 'npm' | 'uv' | 'ollama' | 'brew' | 'flatpak' | 'system'

/** What else goes when a system package is removed, or why it cannot be. */
export interface Goes {
  also: string[]
  stop?: string
}

export interface Hit {
  via: Via
  name: string
  title: string
  version?: string
  blurb?: string
  by?: string
  web?: string
  count?: number
}

export interface Quant {
  tag: string
  size: number
}

export interface Workflow {
  id: string
  name: string
  active: boolean
  updated: number
}

export interface Notice {
  kind: 'ok' | 'error' | 'info'
  title: string
  text?: string
  item?: string
  task?: string
}

export interface Patch {
  id: string
  size?: number
  version?: string
}
