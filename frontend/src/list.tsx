// The list in the middle: one table for every section, drawn only where it is
// visible so that thousands of rows scroll like a dozen.
import type { ComponentChildren } from 'preact'
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks'
import { type Action, actionsFor, actionsForOther, again, bestSize, cancel, install, installHit, primary, pull, skip, update } from './actions'
import { Bar, Button, Dot, Marked, percent, Title } from './bits'
import { ago, cpu, day, exactly, short, size, span } from './format'
import { BrandIcon, Glyph, ItemIcon, SourceIcon } from './icons'
import {
  active, byId, choosable, context, copiesOf, factOf, facts, from, installed, menu, newName, pick, picked, placeOf, rows as allRows, type Row, sort, sortBy, sorted, sourceName, spotOf, stateOf,
  taskFor, taskForTool, tasks, updateOf, updates, type View, view, words,
} from './store'
import { homeOf, tilde } from './paths'
import { here, pc } from './system'
import type { Item, Method, State, Task } from './types'

type Thing = Extract<Row, { t: 'item' | 'other' }>

interface Col {
  key: string
  label: string
  title?: string // the label in full
  w: number
  right?: boolean
  down?: boolean // the first click sorts from high to low
  min?: number // hidden when the list is narrower than this
  plain?: boolean // cannot be sorted by
  cell: (r: Thing, st: State | undefined) => ComponentChildren
}

const item = (r: Thing): Item | undefined => (r.t === 'item' ? r.item : undefined)

function Version({ i }: { i?: Item }) {
  if (!i) return null
  const u = updateOf(i.id)
  return (
    <>
      {i.version}
      {u && view.value !== 'updates' && <span class="newer" title={newName(i, u) ? u.latest + ' is available' : 'A newer build is available'}>↑</span>}
    </>
  )
}

const C = {
  version: { key: 'version', label: 'Version', w: 118, cell: (r) => <Version i={item(r)} /> },
  source: { key: 'source', label: 'From', w: 104, min: 560, cell: (r) => r.t === 'item' && sourceName(r.item.source) },
  place: { key: 'place', label: 'Where', w: 92, cell: (r) => r.t === 'item' && placeOf(r.item) },
  size: { key: 'size', label: 'Size', w: 68, right: true, down: true, cell: (r) => size(item(r)?.size) },
  when: { key: 'when', label: 'Installed', w: 92, right: true, down: true, min: 640, cell: (r) => <span title={exactly(item(r)?.when)}>{day(item(r)?.when)}</span> },
  state: { key: 'state', label: 'State', w: 132, cell: (_, st) => <StateText st={st} port /> },
  port: { key: 'port', label: 'Port', w: 96, cell: (_, st) => st?.ports?.length ? <span title={st.ports.join(', ')}>{st.ports[0]}{st.ports.length > 1 && <span class="dim"> +{st.ports.length - 1}</span>}</span> : null },
  cpu: { key: 'cpu', label: 'CPU', w: 52, right: true, down: true, cell: (_, st) => st && cpu(st.cpu) },
  mem: { key: 'mem', label: 'Memory', w: 72, right: true, down: true, cell: (_, st) => st && size(st.mem) },
  since: { key: 'since', label: 'Running for', w: 96, right: true, min: 620, cell: (_, st) => st?.since && span(Date.now() - st.since) },
  params: { key: 'params', label: 'Params', title: 'Parameters', w: 56, right: true, down: true, min: 700, cell: (r) => item(r) && factOf(item(r)!, 'Parameters') },
  quant: { key: 'quant', label: 'Quant', title: 'Quantisation', w: 68, min: 560, cell: (r) => item(r) && factOf(item(r)!, 'Quantisation') },
  context: { key: 'context', label: 'Context', w: 58, right: true, down: true, min: 840, cell: (r) => { const n = item(r) ? context(item(r)!) : 0; return n ? Math.round(n / 1024) + 'K' : '' } },
  latest: { key: 'latest', label: 'New version', w: 132, cell: (r) => <Latest r={r} /> },
  quick: { key: 'quick', label: '', w: 128, plain: true, cell: (r, st) => <Quick r={r} st={st} /> },
  change: { key: 'change', label: '', w: 104, plain: true, cell: (r) => r.t === 'item' && <Change i={r.item} /> },
} satisfies Record<string, Col>

const usual: Col[] = [C.version, C.source, C.size, C.when]
const columns: Partial<Record<View, Col[]>> = {
  running: [C.port, C.cpu, C.mem, C.since, C.quick],
  service: [C.state, { ...C.version, min: 800 }, { ...C.cpu, min: 560 }, C.mem, C.quick],
  model: [C.params, C.quant, C.context, C.size, C.place],
  updates: [{ ...C.version, label: 'Installed' }, C.latest, C.source, C.change],
}
const twice: Col[] = [C.size, C.place] // leaves room for the folders
const tabular = (v: View) => v !== 'install' && v !== 'activity'

export function StateText({ st, port }: { st?: State; port?: boolean }) {
  if (!st) return <span class="faint">Stopped</span>
  if (st.state !== 'running') return <span class="hot">{st.state === 'starting' ? 'Starting…' : 'Stopping…'}</span>
  return <span>Running{port && st.ports?.[0] ? <span class="dim"> on {st.ports[0]}</span> : null}</span>
}

function Latest({ r }: { r: Thing }) {
  const u = updates.value.items?.[r.id]
  if (!u) return null
  return <span class={updateOf(r.id) ? 'hot' : 'dim'} title={u.latest}>{newName(item(r), u) || 'Newer build'}</span>
}

const quick = new Set(['open', 'launch', 'start', 'stop'])
function Quick({ r, st }: { r: Thing; st?: State }) {
  const t = taskFor(r.id)
  if (t) return <Working t={t} />
  const list: Action[] = (r.t === 'item' ? actionsFor(r.item) : actionsForOther(r.other)).filter((a) => quick.has(a.id)).slice(0, 2)
  if (st && st.state !== 'running') return null
  return <>{list.map((a) => <Button key={a.id} small onClick={a.run}>{a.label}</Button>)}</>
}

function Working({ t }: { t: Task }) {
  const p = percent(t)
  return <span class="hot">{p || { install: 'Installing', update: 'Updating', uninstall: 'Removing', pull: 'Downloading', delete: 'Deleting', backup: 'Saving' }[t.kind] + '…'}</span>
}

function Change({ i }: { i: Item }) {
  const t = taskFor(i.id)
  if (t) return <Working t={t} />
  if (!updateOf(i.id)) return <Button small kind="plain" onClick={() => skip(i.id, '')}>Don’t skip</Button>
  return <Button small onClick={() => update(i)}>Update</Button>
}

// ---------------------------------------------------------------- rows

function heightOf(r: Row): number {
  switch (r.t) {
    case 'item': case 'other': return 30
    case 'head': return 38
    case 'more': case 'text': return 34
    default: return 48
  }
}

/** A folder, cut in the middle when there is too little room: its end tells more than its start. */
function Within({ dir }: { dir: string }) {
  const [, start, end] = /^(.*?)((?:[\\/][^\\/]+){1,2})$/.exec(dir) ?? ['', '', dir]
  return <span class="in"><i>in</i><span class="dir"><span class="start">{start}</span><span class="end"><bdi dir="ltr">{end}</bdi></span></span></span>
}

/** The quiet words after a name. */
function about(i: Item): string {
  if (i.blurb) return i.blurb
  if (i.kind !== 'model') return ''
  return [i.publisher, view.value !== 'model' && factOf(i, 'Parameters'), view.value !== 'model' && factOf(i, 'Quantisation')].filter(Boolean).join(', ')
}

function Name({ r, st }: { r: Thing; st?: State }) {
  const o = r.t === 'other' ? r.other : undefined
  const i = item(r)
  const copies = i ? copiesOf(i.id).length : 0
  const only = from.value === 'copies' // every row is a copy here, so only where they lie matters
  return (
    <span class="name">
      <Dot st={st} />
      {i ? <ItemIcon item={i} /> : o!.tool || o!.brand ? <BrandIcon brand={o!.brand} name={o!.name} /> : <SourceIcon source="windows" />}
      <Title text={(i ?? o!).name} />
      {copies > 0 && !only && <span class="twice" title={`This model is on the ${pc()} ${copies + 1} times`} aria-label={copies + 1 + ' copies'}>×{copies + 1}</span>}
      <span class="b">
        {i?.path && (only || i.source === 'file' || i.source === 'venv') ? <Within dir={tilde(copies ? spotOf(i.id) : homeOf(i.path, i.name), facts.home)} />
          : <span>{i ? about(i) : o!.path}</span>}
      </span>
    </span>
  )
}

function ThingRow({ r, cols }: { r: Thing; cols: Col[] }) {
  const st = r.t === 'item' ? stateOf(r.id) : r.other
  const t = taskFor(r.id)
  return (
    <>
      <Name r={r} st={st} />
      {cols.map((c) => <span key={c.key} class={'cell' + (c.right ? ' right' : '') + (c.plain ? ' acts' : '')} role="gridcell">{c.cell(r, st)}</span>)}
      {t && <Bar t={t} />}
    </>
  )
}

function Offer({ icon, name, by, blurb, side, children, t }: { icon: ComponentChildren; name: string; by?: ComponentChildren; blurb?: string; side?: ComponentChildren; children?: ComponentChildren; t?: Task }) {
  return (
    <>
      <span class="offer">
        {icon}
        <span class="two">
          <span class="n"><Marked text={name} />{by && <span class="by">{by}</span>}</span>
          <span class="b">{blurb}</span>
        </span>
      </span>
      {side && <span class="side">{side}</span>}
      <span class="acts">{children}</span>
      {t && <Bar t={t} />}
    </>
  )
}

const methods: Record<Method['via'], string> = {
  winget: 'winget', npm: 'npm', uv: 'uv', docker: 'Docker', cask: 'Download', github: 'GitHub', node: 'nodejs.org', python: 'uv', vscode: 'Microsoft', system: 'System package',
  brew: 'Homebrew', clt: 'Apple', script: 'Its installer',
}
/** A word for how something is installed. */
export const methodName = (via: Method['via']) => (via === 'system' && here.distro) || methods[via]

function ToolRow({ r }: { r: Extract<Row, { t: 'tool' }> }) {
  const { tool } = r
  const m = tool.install?.[0]
  const it = installed.value.get(tool.id)
  const t = taskForTool(tool.id) ?? (it && taskFor(it.id))
  const u = it && updateOf(it.id)
  return (
    <Offer icon={it ? <ItemIcon item={{ ...it, brand: tool.brand, name: tool.name }} size={24} /> : <BrandIcon brand={tool.brand} name={tool.name} size={24} />} name={tool.name} blurb={tool.blurb} t={t}
      side={it ? it.version : m && <>{methodName(m.via)}{m.disk ? ' · ' + size(m.disk * 1024 * 1024) : ''}</>}>
      {t ? <Button small kind="plain" title="Cancel" onClick={() => cancel(t)}><span class="hot">{percent(t) || 'Installing…'}</span></Button>
        : u ? <Button small onClick={() => update(it!)}>Update</Button>
        : it ? <span class="have"><Glyph name="check" size={14} />Installed</span>
        : <Button small onClick={() => install(tool)}>{m ? 'Install' : 'Website'}</Button>}
    </Offer>
  )
}

/** The installed copy of a model from the catalogue, if any. */
export const haveModel = (name: string, tag: string) => byId.value.get(`ollama:${name}:${tag}`)
export const pulling = (full: string) => tasks.value.find((t) => active(t) && t.kind === 'pull' && t.title === full)

function ModelRow({ r }: { r: Extract<Row, { t: 'llm' }> }) {
  const m = r.model
  const best = bestSize(m)
  const have = m.sizes.filter((s) => haveModel(m.name, s.tag))
  const t = tasks.value.find((t) => active(t) && t.kind === 'pull' && t.title.startsWith(m.name + ':'))
  return (
    <Offer icon={<BrandIcon brand={m.brand} name={m.title} size={24} />} name={m.title} by={m.by} blurb={m.blurb} t={t}
      side={have.length ? <span class="have"><Glyph name="check" size={14} />{have.map((s) => s.tag).join(', ')}</span> : <>{best.tag === 'latest' ? '' : best.tag + ' · '}{size(best.gb * 1e9)}</>}>
      {t ? <Button small kind="plain" title="Cancel" onClick={() => cancel(t)}><span class="hot">{percent(t) || 'Starting…'}</span></Button>
        : have.length ? <Button small kind="plain" onClick={() => pick(r.id)}>Sizes</Button>
        : <Button small onClick={() => pull(`${m.name}:${best.tag}`, best.gb * 1e9)}>Download</Button>}
    </Offer>
  )
}

function HitRow({ r }: { r: Extract<Row, { t: 'hit' }> }) {
  const h = r.hit
  const t = tasks.value.find((t) => active(t) && (h.via === 'ollama' ? t.title.startsWith(h.name + ':') : t.kind === 'install' && t.title === h.name))
  const by = [h.by, h.version].filter(Boolean).join(' · ')
  return (
    <Offer icon={<SourceIcon source={h.via === 'ollama' ? 'huggingface' : h.via === 'winget' ? 'windows' : h.via} size={22} />} name={h.title} by={by} blurb={h.blurb || h.name} t={t}
      side={h.count ? short(h.count) + (h.via === 'npm' ? ' a week' : ' downloads') : undefined}>
      {t ? <Button small kind="plain" title="Cancel" onClick={() => cancel(t)}><span class="hot">{percent(t) || 'Working…'}</span></Button>
        : h.via === 'ollama' ? <Button small onClick={() => pick(r.id)}>Sizes</Button>
        : <Button small onClick={() => installHit(h)}>Install</Button>}
    </Offer>
  )
}

const verbs: Record<Task['kind'], [string, string, string]> = {
  install: ['Installing', 'Installed', 'Install'], update: ['Updating', 'Updated', 'Update'], uninstall: ['Uninstalling', 'Uninstalled', 'Uninstall'],
  pull: ['Downloading', 'Downloaded', 'Download'], delete: ['Deleting', 'Deleted', 'Delete'], backup: ['Backing up', 'Backed up', 'Back up'],
}
export function taskTitle(t: Task) {
  const [now, done, what] = verbs[t.kind]
  return (t.state === 'running' ? now : t.state === 'done' ? done : what) + ' ' + t.title
}

export function taskLine(t: Task): string {
  switch (t.state) {
    case 'queued': return 'Waiting for its turn'
    case 'running': return t.step ?? ''
    case 'done': return (t.note ? 'Done, with a remark · ' : '') + ago((t.ended ?? 0) / 1000) + ' · took ' + span((t.ended ?? 0) - (t.started ?? 0))
    case 'failed': return t.err ?? 'It did not work'
    case 'cancelled': return 'Cancelled ' + ago((t.ended ?? 0) / 1000)
  }
}

export function TaskIcon({ t, size: px = 24 }: { t: Task; size?: number }) {
  const i = t.item ? byId.value.get(t.item) : t.tool ? installed.value.get(t.tool) : undefined
  if (t.kind === 'pull') return <BrandIcon brand={(byId.value.get('ollama:' + t.title) ?? i)?.brand ?? 'ollama'} name={t.title} size={px} />
  if (i) return <ItemIcon item={i} size={px} />
  if (t.items) return <SourceIcon source={t.items[0].split(':')[0]} size={px} />
  return <ToolIcon id={t.tool} name={t.title} size={px} />
}

function ToolIcon({ id, name, size: px }: { id?: string; name: string; size: number }) {
  const tool = facts.tools.find((x) => x.id === id)
  return tool ? <BrandIcon brand={tool.brand} name={tool.name} size={px} /> : <BrandIcon name={name} size={px} />
}

function TaskRow({ r }: { r: Extract<Row, { t: 'task' }> }) {
  const t = r.task
  const redo = t.state === 'failed' || t.state === 'cancelled' ? again(t) : undefined
  return (
    <Offer icon={<TaskIcon t={t} />} name={taskTitle(t)} blurb={taskLine(t)} t={active(t) ? t : undefined} side={active(t) ? <span class="hot">{percent(t)}</span> : undefined}>
      {active(t) ? <Button small onClick={() => cancel(t)}>Cancel</Button> : redo ? <Button small onClick={redo}>Try again</Button> : t.state === 'done' ? <span class="have"><Glyph name="check" size={14} /></span> : null}
    </Offer>
  )
}

function Content({ r, cols }: { r: Row; cols: Col[] }) {
  switch (r.t) {
    case 'item': case 'other': return <ThingRow r={r} cols={cols} />
    case 'tool': return <ToolRow r={r} />
    case 'llm': return <ModelRow r={r} />
    case 'hit': return <HitRow r={r} />
    case 'task': return <TaskRow r={r} />
    case 'head': return <><span class="label">{r.label}</span>{r.note && <span class="note">{r.note}</span>}</>
    case 'more': return <><Glyph name="search" size={14} /><span>{r.label}</span></>
    case 'text': return <span class={r.busy ? 'busy' : ''}>{r.label}</span>
  }
}

export function rowMenu(r: Row, x: number, y: number) {
  let list: Action[] = []
  if (r.t === 'item') list = actionsFor(r.item)
  if (r.t === 'other') list = actionsForOther(r.other)
  if (r.t === 'task' && active(r.task)) list = [{ id: 'cancel', label: 'Cancel', run: () => cancel(r.task) }]
  if (r.t === 'item' && view.value === 'updates') {
    const u = updateOf(r.id)
    if (u) list.push({ id: 'skip', label: 'Skip ' + (newName(r.item, u) || 'this build'), run: () => skip(r.id, u.latest) })
  }
  if (!list.length) return
  const from = list.findIndex((a) => ['reveal', 'config', 'web'].includes(a.id))
  menu.value = { x, y, items: list.map((a, n) => ({ label: a.label, run: a.run, danger: a.danger, off: !!a.off, gap: (n === from && n > 0) || (!!a.danger && n > 0) })) }
}

// ---------------------------------------------------------------- the table

const GAP = 14 // as in the style sheet

export function List() {
  const rows = allRows.value
  const v = view.value
  const box = useRef<HTMLDivElement>(null)
  const [port, setPort] = useState({ top: 0, h: 600, w: 720 })
  const at = useMemo(() => {
    const p = new Float64Array(rows.length + 1)
    for (let i = 0; i < rows.length; i++) p[i + 1] = p[i] + heightOf(rows[i])
    return p
  }, [rows])

  useLayoutEffect(() => {
    const el = box.current!
    const see = () => setPort((s) => (s.h === el.clientHeight && s.w === el.clientWidth ? s : { ...s, h: el.clientHeight, w: el.clientWidth }))
    see()
    const o = new ResizeObserver(see)
    o.observe(el)
    return () => o.disconnect()
  }, [])

  // A different list starts at its top.
  const q = words.value.join(' ')
  useLayoutEffect(() => {
    if (box.current) box.current.scrollTop = 0
  }, [v, q, sort.value.key, sort.value.down])

  // Keep the chosen row in sight when it changes.
  const sel = picked.value
  useEffect(() => {
    const i = rows.findIndex((r) => r.id === sel)
    const el = box.current
    if (i < 0 || !el) return
    const top = i > 0 && rows[i - 1].t === 'head' ? at[i - 1] : at[i]
    if (top < el.scrollTop) el.scrollTop = top
    else if (at[i + 1] > el.scrollTop + el.clientHeight) el.scrollTop = at[i + 1] - el.clientHeight
  }, [sel])

  const cols = tabular(v) ? (from.value === 'copies' ? twice : columns[v] ?? usual).filter((c) => port.w >= (c.min ?? 0)) : []
  const template = `minmax(0, 1fr) ${cols.map((c) => c.w + 'px').join(' ')}`
  // A short name column has no room for a description next to the name.
  const tight = port.w - cols.reduce((n, c) => n + c.w + GAP, GAP) < 236

  let a = 0
  let b = rows.length
  while (a < b) { // the first row that ends below the top
    const m = (a + b) >> 1
    if (at[m + 1] > port.top) b = m
    else a = m + 1
  }
  const first = Math.max(0, a - 6)
  let last = a
  while (last < rows.length && at[last] < port.top + port.h) last++
  last = Math.min(rows.length, last + 6)

  return (
    <div class={'table' + (tight ? ' tight' : '')}>
      {tabular(v) && <Header cols={cols} template={template} width={port.w} />}
      <div class="list" ref={box} tabIndex={0} role="grid" aria-label="Results" aria-rowcount={rows.length} aria-activedescendant={sel ? 'row-' + sel : undefined}
        onScroll={(e) => { const top = e.currentTarget.scrollTop; setPort((s) => ({ ...s, top })) }}>
        <div style={`position:relative;height:${at[rows.length]}px`}>
          {rows.slice(first, last).map((r, n) => {
            const i = first + n
            const can = choosable(r)
            return (
              <div key={r.id} id={'row-' + r.id} class={`row ${r.t}` + (r.id === sel ? ' on' : '')} role="row" aria-rowindex={i + 1} aria-selected={can ? r.id === sel : undefined}
                style={{ transform: `translateY(${at[i]}px)`, height: at[i + 1] - at[i] + 'px', gridTemplateColumns: r.t === 'item' || r.t === 'other' ? template : undefined }}
                onMouseDown={can ? () => pick(r.id) : undefined} onClick={r.t === 'more' ? r.go : undefined} onDblClick={can && r.t !== 'more' && r.t !== 'tool' && r.t !== 'hit' ? () => primary(r) : undefined}
                onContextMenu={can ? (e) => { e.preventDefault(); pick(r.id); rowMenu(r, e.clientX, e.clientY) } : undefined}>
                <Content r={r} cols={cols} />
              </div>
            )
          })}
        </div>
      </div>
    </div>
  )
}

function Header({ cols, template, width }: { cols: Col[]; template: string; width: number }) {
  const s = sort.value
  const on = sorted.value
  const head = (key: string, label: string, right?: boolean, down?: boolean, title?: string) => {
    const mine = on && s.key === key
    return (
      <span key={key} role="columnheader" aria-sort={mine ? (s.down ? 'descending' : 'ascending') : 'none'} class={(right ? 'right' : '') + (mine ? ' on' : '')}>
        <button type="button" title={title} onClick={() => sortBy(key, !!down)}>
          {right && mine && <i class={'caret' + (s.down ? ' down' : '')} />}{label}{!right && mine && <i class={'caret' + (s.down ? ' down' : '')} />}
        </button>
      </span>
    )
  }
  return (
    <div class="cols" role="row" style={{ gridTemplateColumns: template, width: width + 'px' }}>
      {head('name', 'Name')}
      {cols.map((c) => (c.plain ? <span key={c.key} /> : head(c.key, c.label, c.right, c.down, c.title)))}
    </div>
  )
}
