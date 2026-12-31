// Everything the window knows. The Go side sends whole pieces (one scan
// source, all running programs, one task); the rest is worked out from them.
import { batch, computed, effect, signal } from '@preact/signals'
import { call, listen } from './api'
import { collate, compareVersions, plural, size } from './format'
import { apart, driveOf } from './paths'
import { type Entry, entry, inName, score, scoreModel, scoreTool, split } from './search'
import { here, onWindows, pc } from './system'
import type {
  Boot, Drives, Gpu, Hit, Item, Kind, Live, Model, Notice, Other, Patch, Result, Settings, State, Task, Tool, Update, Updates, Via,
} from './types'

export type View = 'all' | 'running' | Kind | 'install' | 'updates' | 'activity'

export const sections: { id: View; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'running', label: 'Running' },
  { id: 'service', label: 'Services' },
  { id: 'agent', label: 'Agents' },
  { id: 'model', label: 'Models' },
  { id: 'package', label: 'Packages' },
  { id: 'runtime', label: 'Runtimes' },
  { id: 'program', label: 'Programs' },
  { id: 'install', label: 'Install' },
  { id: 'updates', label: 'Updates' },
  { id: 'activity', label: 'Activity' },
]

// ---------------------------------------------------------------- from Go

export const ready = signal(false)
export const broken = signal('')
export const facts = {
  version: '', tools: [] as Tool[], groups: [] as [string, string][], models: [] as Model[], gpus: [] as Gpu[],
  ram: 0, winget: true, home: '', names: {} as Record<string, string>, shops: [] as Via[],
}
export const sources = signal<Record<string, Result>>({})
export const live = signal<Live>({ items: {}, others: [] })
export const tasks = signal<Task[]>([])
export const updates = signal<Updates>({ at: 0, busy: false, items: {} })
export const drives = signal<Drives>({ busy: false, files: 0, ms: 0, at: 0, table: false, list: [] })
export const settings = signal<Settings>({ holdGpu: true, theme: 'system', updates: true, drives: true, showDeps: false, folder: '', skipUpdates: {} })
export const copies = signal<string[][]>([]) // sets of items that hold the same model
export const rescanning = signal(false)

// ---------------------------------------------------------------- the window

export const view = signal<View>('all')
export const query = signal('')
export const from = signal('') // only this source, 'copies' for models stored twice, '' for all
export const shelf = signal<'tools' | 'models'>('tools') // Install, while not searching
export const found = signal<'' | 'tools' | 'models' | Via>('') // Install, while searching
const picks = signal<Partial<Record<View, string>>>({})
export const sorts = signal<Record<string, { key: string; down: boolean }>>(readSorts())
const ranked = signal(true) // while searching, best match first until a column is clicked

export interface Toast extends Notice {
  n: number
}
export const toasts = signal<Toast[]>([])

export interface Question {
  title: string
  text?: string
  list?: string[]
  ok: string
  danger?: boolean
  answer: (yes: boolean) => void
}
export const question = signal<Question | null>(null)
export const settingsOpen = signal(false)

export interface MenuItem {
  label: string
  run?: () => void
  danger?: boolean
  off?: boolean
  on?: boolean
  gap?: boolean // a line above it
  count?: number | string
}
export const menu = signal<{ x: number; y: number; items: MenuItem[]; right?: boolean } | null>(null)

function readSorts() {
  try {
    return JSON.parse(localStorage.getItem('ximium.sorts') ?? localStorage.getItem('yapp.sorts') /* its first name */ ?? '{}')
  } catch {
    return {}
  }
}

// ---------------------------------------------------------------- items

export const items = computed<Item[]>(() => Object.values(sources.value).flatMap((s) => s.items ?? []))
export const byId = computed(() => new Map(items.value.map((i) => [i.id, i])))
const entries = computed<Entry[]>(() => items.value.map((i) => entry(i, sourceName(i.source))))
const entryById = computed(() => new Map(entries.value.map((e) => [e.item.id, e])))

/** Installed tools by catalogue ID. An editor extension is not the tool itself. */
export const installed = computed(() => {
  const m = new Map<string, Item>()
  for (const i of items.value) {
    if (!i.tool || i.dep || i.source === 'extension' || i.source === 'image') continue
    const had = m.get(i.tool)
    if (!had || compareVersions(i.version, had.version) > 0) m.set(i.tool, i)
  }
  return m
})

/** The other items with the same model, by item. */
const twins = computed(() => {
  const m = new Map<string, Item[]>()
  for (const set of copies.value) {
    const list = set.map((id) => byId.value.get(id)).filter((i): i is Item => !!i)
    if (list.length > 1) for (const i of list) m.set(i.id, list.filter((o) => o !== i))
  }
  return m
})
export const copiesOf = (id: string): Item[] => twins.value.get(id) ?? []

/** Where each copy lies, as far as the folders of the others are different. */
const spots = computed(() => {
  const m = new Map<string, string>()
  for (const [id, others] of twins.value) m.set(id, apart([byId.value.get(id)!, ...others].map((i) => i.path ?? ''))[0])
  return m
})
export const spotOf = (id: string) => spots.value.get(id) ?? ''

/** What the models that are stored more than once take beyond one of each. */
const spare = computed(() => {
  let n = 0
  for (const set of copies.value) {
    const sizes = set.map((id) => byId.value.get(id)?.size ?? 0)
    n += sizes.reduce((a, b) => a + b, 0) - Math.max(0, ...sizes)
  }
  return n
})

export const stateOf = (id: string): State | undefined => live.value.items[id]

export const updateOf = (id: string): Update | undefined => {
  const u = updates.value.items?.[id]
  return u && settings.value.skipUpdates?.[id] !== u.latest ? u : undefined
}

/** The version that is new, or nothing when only its build is: "8.3.6-0ubuntu0.24.04.7" after 8.3.6. */
export const newName = (i: Item | undefined, u: Update) => (/^\d/.test(u.latest) && !(i?.version && u.latest.startsWith(i.version + '-')) ? u.latest : '')

export const active = (t: Task) => t.state === 'queued' || t.state === 'running'
export const busyTasks = computed(() => tasks.value.filter(active))
export const taskFor = (id: string) => busyTasks.value.find((t) => t.item === id || t.items?.includes(id))
export const taskForTool = (id: string) => busyTasks.value.find((t) => t.tool === id && t.kind === 'install')

const names: Record<string, string> = {
  windows: 'Windows', store: 'Store', npm: 'npm', pnpm: 'pnpm', bun: 'Bun', yarn: 'Yarn', volta: 'Volta', uv: 'uv', pipx: 'pipx', pip: 'pip',
  conda: 'conda', ollama: 'Ollama', lmstudio: 'LM Studio', huggingface: 'Hugging Face', file: 'File', venv: 'Environment', folder: 'Folder',
  extension: 'Extension', mcp: 'MCP server', standalone: 'Standalone', cargo: 'Cargo', go: 'Go', scoop: 'Scoop', choco: 'Chocolatey',
  dotnet: '.NET tool', wsl: 'WSL', 'python.org': 'python.org', 'uv-python': 'uv', pyenv: 'pyenv', nvm: 'nvm', fnm: 'fnm', rustup: 'rustup',
  container: 'Container', image: 'Docker image', copies: 'Copies',
  apt: 'apt', rpm: 'RPM', pacman: 'pacman', flatpak: 'Flatpak', snap: 'Snap', appimage: 'AppImage', app: 'App', appstore: 'App Store', cask: 'Homebrew app', brew: 'Homebrew',
  ximium: 'Ximium', clt: 'Apple', system: 'System', mise: 'mise', asdf: 'asdf',
}
export const sourceName = (s: string) => names[s] ?? s

/** The program a model belongs to, or its drive when it is only a file. */
export const placeOf = (i: Item) => (i.source === 'file' ? driveOf(i.path) : '') || sourceName(i.source)

export const factOf = (i: Item, k: string) => i.facts?.find((f) => f[0] === k)?.[1] ?? ''

/** "7.9B" as a number, to sort by. */
export function params(i: Item): number {
  const m = /([\d.]+)\s*([KMBT])/i.exec(factOf(i, 'Parameters'))
  return m ? Number(m[1]) * { K: 1e3, M: 1e6, B: 1e9, T: 1e12 }[m[2].toUpperCase() as 'K']! : 0
}
export const context = (i: Item) => Number.parseInt(factOf(i, 'Context').replace(/\D/g, ''), 10) || 0

// ---------------------------------------------------------------- rows

export type Row =
  | { t: 'item'; id: string; item: Item }
  | { t: 'other'; id: string; other: Other }
  | { t: 'tool'; id: string; tool: Tool }
  | { t: 'llm'; id: string; model: Model }
  | { t: 'hit'; id: string; hit: Hit }
  | { t: 'task'; id: string; task: Task }
  | { t: 'more'; id: string; label: string; go: () => void }
  | { t: 'head'; id: string; label: string; note?: string }
  | { t: 'text'; id: string; label: string; busy?: boolean }

export const choosable = (r: Row) => r.t !== 'head' && r.t !== 'text'

export const words = computed(() => split(query.value))

interface Match {
  item: Item
  s: number
}

/** Everything that fits the search, in every section. */
const matches = computed<Match[]>(() => {
  const w = words.value
  const deps = settings.value.showDeps
  const out: Match[] = []
  for (const e of entries.value) {
    if (!w.length) {
      if (deps || !e.item.dep) out.push({ item: e.item, s: 0 })
      continue
    }
    const s = score(e, w)
    if (s < 0) continue
    if (e.item.dep) {
      if (deps || inName(e, w)) out.push({ item: e.item, s: s + 10 })
    } else out.push({ item: e.item, s })
  }
  return out
})

export const hiddenDeps = computed(() => {
  if (settings.value.showDeps || words.value.length) return 0
  const v = view.value
  let n = 0
  for (const i of items.value) if (i.dep && (v === 'all' || v === i.kind) && (!from.value || i.source === from.value)) n++
  return n
})

export const running = computed<Row[]>(() => {
  const w = words.value
  const out: Row[] = []
  for (const id in live.value.items) {
    const e = entryById.value.get(id)
    if (e && (!w.length || score(e, w) >= 0)) out.push({ t: 'item', id, item: e.item })
  }
  for (const o of live.value.others ?? []) {
    if (!w.length || w.every((x) => (o.name + ' ' + (o.path ?? '') + ' ' + (o.ports ?? []).join(' ')).toLowerCase().includes(x))) out.push({ t: 'other', id: o.id, other: o })
  }
  return out
})

const updatable = computed(() => {
  const all = updates.value.items ?? {}
  const w = words.value
  const now: Item[] = []
  const skipped: Item[] = []
  for (const id in all) {
    const e = entryById.value.get(id)
    if (!e || (w.length && score(e, w) < 0)) continue
    ;(updateOf(id) ? now : skipped).push(e.item)
  }
  return { now, skipped }
})
export const updateItems = computed(() => updatable.value.now.filter((i) => !from.value || i.source === from.value))
/** All there is to update, whatever is being searched for. */
export const updateCount = computed(() => Object.keys(updates.value.items ?? {}).filter((id) => entryById.value.has(id) && updateOf(id)).length)

export const counts = computed(() => {
  const c: Record<string, number> = { all: 0, service: 0, agent: 0, model: 0, package: 0, runtime: 0, program: 0 }
  for (const m of matches.value) {
    c.all++
    c[m.item.kind]++
  }
  c.running = running.value.length
  c.updates = updatable.value.now.length
  c.activity = busyTasks.value.length
  return c
})

/** How many come from each source, for the line of filters. */
export const origins = computed(() => {
  const v = view.value
  const n = new Map<string, number>()
  const add = (s: string) => n.set(s, (n.get(s) ?? 0) + 1)
  if (v === 'updates') for (const i of updatable.value.now) add(i.source)
  else if (v !== 'running' && v !== 'install' && v !== 'activity') for (const m of matches.value) if (v === 'all' || m.item.kind === v) add(m.item.source)
  const list = [...n].sort((a, b) => b[1] - a[1] || collate(sourceName(a[0]), sourceName(b[0])))
  const twice = v === 'model' ? matches.value.filter((m) => twins.value.has(m.item.id)).length : 0
  if (twice) list.push(['copies', twice])
  return list
})
// A filter that has nothing left to show lets go.
effect(() => {
  if (ready.value && from.value && !words.value.length && !origins.value.some(([s]) => s === from.value)) from.value = ''
})

// ---------------------------------------------------------------- sorting

const usual: Partial<Record<View, { key: string; down: boolean }>> = { model: { key: 'size', down: true } }
export const sort = computed(() => sorts.value[view.value] ?? usual[view.value] ?? { key: 'name', down: false })
/** False while results are in order of how well they match. */
export const sorted = computed(() => !(words.value.length && ranked.value))

export function sortBy(key: string, down: boolean) {
  const s = sort.value
  const next = { key, down: sorted.value && s.key === key ? !s.down : down }
  batch(() => {
    ranked.value = false
    sorts.value = { ...sorts.value, [view.value]: next }
  })
  localStorage.setItem('ximium.sorts', JSON.stringify(sorts.value))
}

const order = { running: 0, starting: 0, stopping: 1 }
const rowState = (r: Row) => (r.t === 'other' ? r.other : r.t === 'item' ? stateOf(r.id) : undefined)
const rowName = (r: Row) => (r.t === 'item' ? r.item.name : r.t === 'other' ? r.other.name : '')

/** What a column sorts by. Empty values go last whichever way it is sorted. */
const keys: Record<string, (r: Row) => string | number> = {
  version: (r) => (r.t === 'item' ? (r.item.version ?? '') : ''),
  source: (r) => (r.t === 'item' ? sourceName(r.item.source) : ''),
  place: (r) => (r.t === 'item' ? placeOf(r.item) : ''),
  size: (r) => (r.t === 'item' ? r.item.size || '' : ''),
  when: (r) => (r.t === 'item' ? r.item.when || '' : ''),
  params: (r) => (r.t === 'item' ? params(r.item) || '' : ''),
  quant: (r) => (r.t === 'item' ? factOf(r.item, 'Quantisation') : ''),
  context: (r) => (r.t === 'item' ? context(r.item) || '' : ''),
  state: (r) => {
    const st = rowState(r)
    return st ? order[st.state] : 2
  },
  port: (r) => rowState(r)?.ports?.[0] || '',
  cpu: (r) => rowState(r)?.cpu ?? '',
  mem: (r) => rowState(r)?.mem || '',
  since: (r) => rowState(r)?.since || '',
  latest: (r) => updates.value.items?.[r.id]?.latest ?? '',
}

function arrange(rows: Row[], s: { key: string; down: boolean }): Row[] {
  const get = s.key in keys ? keys[s.key] : undefined // the name needs no key
  const by = s.key === 'version' || s.key === 'latest' ? compareVersions : collate
  return rows
    .map((r) => ({ r, k: get ? get(r) : '', n: rowName(r) }))
    .sort((a, b) => {
      if (get) {
        if (a.k === '' || b.k === '') {
          if (a.k !== b.k) return a.k === '' ? 1 : -1
        } else {
          const d = typeof a.k === 'number' && typeof b.k === 'number' ? a.k - b.k : by(String(a.k), String(b.k))
          if (d) return s.down ? -d : d
        }
        return collate(a.n, b.n)
      }
      return s.down ? collate(b.n, a.n) : collate(a.n, b.n)
    })
    .map((x) => x.r)
}

// ---------------------------------------------------------------- the lists

const listRows = computed<Row[]>(() => {
  const v = view.value
  if (v === 'running') return arrange(running.value, sort.value)
  const only = from.value
  const list = matches.value.filter((m) => (v === 'all' || m.item.kind === v) && (!only || (only === 'copies' ? twins.value.has(m.item.id) : m.item.source === only)))
  let rows: Row[]
  if (!sorted.value) {
    list.sort((a, b) => a.s - b.s || collate(a.item.name, b.item.name))
    rows = list.map((m) => ({ t: 'item', id: m.item.id, item: m.item }))
  } else rows = arrange(list.map((m) => ({ t: 'item', id: m.item.id, item: m.item })), sort.value)
  if (only === 'copies' && rows.length) rows.unshift({ t: 'text', id: 'text:copies', label: `Extra copies take ${size(spare.value)}. Delete only those no program needs.` })
  if (!words.value.length || only) return rows
  if (!rows.length && v !== 'all' && matches.value.length)
    rows.push({ t: 'more', id: 'more:all', label: `${plural(matches.value.length, 'match', 'matches')} elsewhere on this ${pc()}`, go: () => go('all') })
  return [...rows, ...offers.value]
})

const byScore = <T>(list: T[], how: (x: T) => number) =>
  list.map((x, i) => ({ x, i, s: how(x) })).filter((m) => m.s >= 0).sort((a, b) => a.s - b.s || a.i - b.i).map((m) => m.x)

/** What could be installed instead, below the search results. */
const offers = computed<Row[]>(() => {
  const v = view.value
  const w = words.value
  const rows: Row[] = []
  for (const t of byScore(facts.tools, (t) => ((v === 'all' || t.kind === v) && !installed.value.has(t.id) ? scoreTool(t, w) : -1)).slice(0, 6))
    rows.push({ t: 'tool', id: 'tool:' + t.id, tool: t })
  if (v === 'all' || v === 'model')
    for (const m of byScore(facts.models, (m) => scoreModel(m, w)).slice(0, v === 'model' ? 8 : 3)) rows.push({ t: 'llm', id: 'llm:' + m.name, model: m })
  if (rows.length) rows.unshift({ t: 'head', id: 'head:offers', label: `Not on this ${pc()} yet` })
  rows.push({ t: 'more', id: 'more:online', label: `Look for “${query.value.trim()}” on ${shopList()}`, go: () => go('install') })
  return rows
})

const updateRows = computed<Row[]>(() => {
  const row = (item: Item): Row => ({ t: 'item', id: item.id, item })
  const now = updateItems.value
  const shared = now.filter((i) => i.source === 'pip')
  const rows = arrange(now.filter((i) => i.source !== 'pip').map(row), sort.value)
  if (shared.length)
    rows.push({ t: 'head', id: 'head:pip', label: 'Python packages', note: 'A project may rely on the version it has, so “Update all” leaves these alone.' }, ...arrange(shared.map(row), sort.value))
  if (updatable.value.skipped.length && !from.value) rows.push({ t: 'head', id: 'head:skipped', label: 'Skipped' }, ...arrange(updatable.value.skipped.map(row), sort.value))
  return rows
})

const taskRows = computed<Row[]>(() => {
  const w = words.value
  const list = tasks.value.filter((t) => w.every((x) => (t.title + ' ' + t.kind).toLowerCase().includes(x)))
  list.sort((a, b) => Number(active(b)) - Number(active(a)) || (active(a) ? a.added - b.added : (b.ended ?? 0) - (a.ended ?? 0)))
  return list.map((t) => ({ t: 'task', id: 'task:' + t.id, task: t }))
})

// ---------------------------------------------------------------- Install

export const uses: [Model['use'], string][] = [
  ['chat', 'Chat and agents'], ['code', 'Coding'], ['small', 'Small and quick'], ['vision', 'Reading images and documents'], ['embed', 'Searching your own files'],
]
const shopNames: Record<Via, string> = { winget: 'winget', brew: 'Homebrew', flatpak: 'Flathub', system: 'System packages', npm: 'npm', uv: 'PyPI', ollama: 'Hugging Face' }
export const shopName = (via: Via) => (via === 'system' && here.distro) || shopNames[via]
/** Where to search online, as far as this computer can install from there. */
export const shops = (): Via[] => [...(onWindows() ? (['winget'] as const) : facts.shops), 'npm', 'uv', 'ollama']
export const shopList = () => shops().map(shopName).join(', ').replace(/, ([^,]*)$/, ' and $1')

interface Finding {
  busy: boolean
  hits: Hit[]
  err?: string
}
export const findings = signal<Partial<Record<Via, Finding>>>({})
const known = new Map<string, Hit[]>()

export const shopTools = computed(() => (ready.value && words.value.length ? byScore(facts.tools, (t) => scoreTool(t, words.value)) : facts.tools))
export const shopModels = computed(() => (ready.value && words.value.length ? byScore(facts.models, (m) => scoreModel(m, words.value)) : facts.models))

const shopRows = computed<Row[]>(() => {
  void ready.value
  const rows: Row[] = []
  const toolRow = (t: Tool): Row => ({ t: 'tool', id: 'tool:' + t.id, tool: t })
  const llmRow = (m: Model): Row => ({ t: 'llm', id: 'llm:' + m.name, model: m })
  if (!words.value.length) {
    if (shelf.value === 'tools')
      for (const [id, name] of facts.groups) rows.push({ t: 'head', id: 'head:' + id, label: name }, ...facts.tools.filter((t) => t.group === id && (t.install || installed.value.has(t.id))).map(toolRow))
    else for (const [use, name] of uses) rows.push({ t: 'head', id: 'head:' + use, label: name }, ...facts.models.filter((m) => m.use === use).map(llmRow))
    return rows
  }
  const only = found.value
  const part = (id: typeof only, label: string, list: Row[], few: number) => {
    if (!list.length || (only && only !== id)) return
    rows.push({ t: 'head', id: 'head:' + id, label })
    rows.push(...(only ? list : list.slice(0, few)))
    if (!only && list.length > few) rows.push({ t: 'more', id: 'more:' + id, label: `All ${list.length} from ${label}`, go: () => (found.value = id) })
  }
  part('tools', 'Tools', shopTools.value.map(toolRow), 8)
  part('models', 'Models', shopModels.value.map(llmRow), 5)
  for (const via of shops()) {
    const label = shopName(via)
    const f = findings.value[via]
    if (only && only !== via) continue
    if (!f) continue
    if (f.busy || f.err || !f.hits.length) {
      if (f.busy || f.err || only) {
        rows.push({ t: 'head', id: 'head:' + via, label })
        rows.push({ t: 'text', id: 'text:' + via, label: f.busy ? 'Looking…' : f.err || (via === 'uv' ? 'PyPI can only look up a package by its exact name.' : 'Nothing found.'), busy: f.busy })
      }
      continue
    }
    part(via, label, f.hits.map((h) => ({ t: 'hit', id: `hit:${h.via}:${h.name}`, hit: h })), 5)
  }
  return rows
})

let wait: ReturnType<typeof setTimeout> | undefined
effect(() => {
  const q = query.value.trim().toLowerCase()
  const on = view.value === 'install' && ready.value && q.length > 1
  clearTimeout(wait)
  if (!on) {
    findings.value = {}
    return
  }
  const ask = (via: Via) => {
    const id = via + ' ' + q
    const had = known.get(id)
    return had ? { busy: false, hits: had } : { busy: true, hits: [] }
  }
  const now = Object.fromEntries(shops().map((via) => [via, ask(via)])) as Record<Via, Finding>
  findings.value = now
  wait = setTimeout(() => {
    for (const via of shops()) {
      if (!now[via].busy) continue
      const still = () => view.peek() === 'install' && query.peek().trim().toLowerCase() === q
      const put = (f: Finding) => still() && (findings.value = { ...findings.peek(), [via]: f })
      call<Hit[] | null>('search', { via, q }).then(
        (hits) => {
          known.set(via + ' ' + q, hits ?? [])
          put({ busy: false, hits: hits ?? [] })
        },
        (e: Error) => put({ busy: false, hits: [], err: sentence(e.message) }),
      )
    }
  }, 450)
})

export const rows = computed<Row[]>(() => {
  switch (view.value) {
    case 'install': return shopRows.value
    case 'updates': return updateRows.value
    case 'activity': return taskRows.value
    default: return listRows.value
  }
})
const rowById = computed(() => new Map(rows.value.map((r) => [r.id, r])))

// ---------------------------------------------------------------- selection

export const picked = computed(() => picks.value[view.value] ?? '')
/** The chosen row, as it is now. */
export const chosen = computed<Row | undefined>(() => rowById.value.get(picked.value))

export function pick(id: string) {
  if (picks.value[view.value] !== id) picks.value = { ...picks.value, [view.value]: id }
}

/** Chooses an item here, or in the full list when it is not in this one. */
export const show = (id: string) => (rowById.value.has(id) ? pick(id) : reveal(id))

export function step(by: number) {
  const list = rows.value
  const at = list.findIndex((r) => r.id === picked.value)
  const way = by < 0 ? -1 : 1
  let i = at < 0 ? (way > 0 ? 0 : list.length - 1) : Math.min(list.length - 1, Math.max(0, at + by))
  while (list[i] && !choosable(list[i])) i += way
  if (!list[i]) { // past a heading at the end: take the nearest one back
    i -= way
    while (list[i] && !choosable(list[i])) i -= way
  }
  if (list[i]) pick(list[i].id)
}

export function edge(last: boolean) {
  const list = last ? [...rows.value].reverse() : rows.value
  const r = list.find(choosable)
  if (r) pick(r.id)
}

export function setQuery(q: string) {
  if (q === query.value) return
  batch(() => {
    if (!q.trim() || !query.value.trim()) {
      ranked.value = true
      found.value = ''
      from.value = ''
    }
    query.value = q
  })
  // The best match shows its details straight away; an empty search shows the PC.
  pick(q.trim() ? (rows.value.find(choosable)?.id ?? '') : '')
}

export function go(v: View) {
  batch(() => {
    if (view.value !== v) {
      from.value = ''
      found.value = ''
      ranked.value = true
    }
    view.value = v
  })
  if (query.value.trim() && !chosen.value) pick(rows.value.find(choosable)?.id ?? '')
}

/** Shows an item in the full list, wherever the window is now. */
export function reveal(id: string) {
  batch(() => {
    view.value = 'all'
    from.value = ''
    query.value = ''
    picks.value = { ...picks.value, all: id }
  })
}

// ---------------------------------------------------------------- messages

/** Shows a task with everything it printed. */
export function showTask(id: string) {
  batch(() => {
    view.value = 'activity'
    query.value = ''
    picks.value = { ...picks.value, activity: 'task:' + id }
  })
}

export const sentence = (s: string) => {
  const t = s.trim()
  if (!t) return t
  const first = /^[a-z][a-z]+ /.test(t) && !/^(npm|winget|uv|pip|pipx|n8n|goose|pnpm|conda|apt|dnf|rpm|pacman|snap|pkexec|macOS|llama\.cpp) /.test(t) ? t[0].toUpperCase() + t.slice(1) : t
  return /[.!?…)]$/.test(first) ? first : first + '.'
}

let toastN = 0
export function tell(n: Notice) {
  const t: Toast = { ...n, text: n.text ? sentence(n.text) : undefined, n: ++toastN }
  toasts.value = [...toasts.value.filter((x) => x.title !== t.title || x.text !== t.text), t].slice(-4)
  if (n.kind !== 'error') setTimeout(() => drop(t.n), 6000)
}
export const drop = (n: number) => (toasts.value = toasts.value.filter((t) => t.n !== n))

export const ask = (q: Omit<Question, 'answer'>) =>
  new Promise<boolean>((done) => {
    question.value?.answer(false)
    question.value = { ...q, answer: (yes) => { question.value = null; done(yes) } }
  })

export async function save(set: Partial<Settings>) {
  const before = settings.value
  settings.value = { ...before, ...set }
  try {
    settings.value = await call<Settings>('settings', { set })
  } catch (e) {
    settings.value = before
    tell({ kind: 'error', title: 'The setting was not saved', text: (e as Error).message })
  }
}

export function putTask(t: Task) {
  const i = tasks.value.findIndex((x) => x.id === t.id)
  const before = tasks.value[i]
  if (before?.ended && !t.ended) return // the answer to a click can come after the news that it is done
  tasks.value = i < 0 ? [...tasks.value, t] : tasks.value.with(i, t)
  if (t.ended && !before?.ended && view.value !== 'activity') finished(t)
}

function finished(t: Task) {
  const done: Record<Task['kind'], string> = { install: 'is installed', update: t.items ? 'are up to date' : 'is up to date', uninstall: 'is gone', pull: 'is downloaded', delete: 'is deleted', backup: 'are saved' }
  if (t.state === 'done') tell({ kind: t.note ? 'info' : 'ok', title: `${t.title} ${done[t.kind]}`, text: t.note, item: t.item, task: t.id })
  if (t.state === 'failed') tell({ kind: 'error', title: `${t.title} ${t.items ? 'were' : 'was'} not ${{ install: 'installed', update: 'updated', uninstall: 'removed', pull: 'downloaded', delete: 'deleted', backup: 'saved' }[t.kind]}`, text: t.err, task: t.id })
}

export async function rescan() {
  if (rescanning.value) return
  rescanning.value = true
  try {
    await call('rescan')
  } catch (e) {
    tell({ kind: 'error', title: 'The scan stopped', text: (e as Error).message })
  }
  rescanning.value = false
}

// Sizes trickle in one by one on the first run; apply them together.
const patches = new Map<string, Patch>()
let patching: ReturnType<typeof setTimeout> | undefined
function patch(p: Patch) {
  patches.set(p.id, p)
  patching ??= setTimeout(() => {
    patching = undefined
    const next = { ...sources.value }
    for (const id in next) {
      if (!next[id].items?.some((i) => patches.has(i.id))) continue
      next[id] = { ...next[id], items: next[id].items!.map((i) => {
        const p = patches.get(i.id)
        return p ? { ...i, size: p.size || i.size, version: p.version || i.version } : i
      }) }
    }
    patches.clear()
    sources.value = next
  }, 200)
}

function apply(name: string, data: any) {
  switch (name) {
    case 'scan': sources.value = { ...sources.value, [data.id]: data }; break
    case 'live': live.value = data; break
    case 'task': putTask(data); break
    case 'updates': updates.value = data; break
    case 'drives': drives.value = { ...drives.value, ...data }; break
    case 'settings': settings.value = data; break
    case 'copies': copies.value = data; break
    case 'notice': tell(data); break
    case 'patch': patch(data); break
  }
}

export async function start() {
  const early: [string, any][] = []
  listen((name, data) => (ready.value ? apply(name, data) : early.push([name, data])))
  try {
    const b = await call<Boot>('boot')
    Object.assign(here, { os: b.os, distro: b.distro })
    document.documentElement.dataset.os = b.os
    batch(() => {
      Object.assign(facts, { version: b.version, tools: b.tools, groups: b.groups, models: b.models, gpus: b.gpus ?? [], ram: b.ram, winget: b.winget, home: b.home, names: b.names, shops: b.shops })
      sources.value = Object.fromEntries(b.sources.map((s) => [s.id, s]))
      live.value = b.live
      tasks.value = b.tasks ?? []
      updates.value = b.updates
      drives.value = b.drives
      settings.value = b.settings
      copies.value = b.copies ?? []
      ready.value = true
      for (const [n, d] of early) apply(n, d)
    })
  } catch (e) {
    broken.value = (e as Error).message
  }
}
