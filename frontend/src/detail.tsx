// The panel on the right: this PC while nothing is chosen, otherwise
// everything about the chosen row and what can be done with it.
import type { ComponentChildren } from 'preact'
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks'
import {
  type Action, actionsFor, actionsForOther, again, best, cancel, card, checkUpdates, copy, fitOf, hasOllama, install, installHit, openUrl, pickFolder,
  pull, runFix, skip, toggleHold, unload, update,
} from './actions'
import { call } from './api'
import { Bar, Button, Dot, Link, percent } from './bits'
import { ago, collate, count, cpu, day, exactly, plural, size, span } from './format'
import { BrandIcon, Glyph, ItemIcon, SourceIcon } from './icons'
import { haveModel, methodName, pulling, StateText, TaskIcon, taskLine, taskTitle } from './list'
import {
  active, busyTasks, byId, chosen, copiesOf, drives, facts, go, installed, items, live, newName, pick, reveal, settings, shopName, show, sourceName, stateOf, taskFor, taskForTool,
  updateCount, updateOf, updates, view,
} from './store'
import { here, pc, thisPC } from './system'
import type { Drive, Hit, Item, Method, Model, Other, Quant, State, Task, Tool, Workflow } from './types'

export function Panel() {
  const r = chosen.value
  return (
    <aside class="panel" aria-label="Details">
      <div class="scroll" key={r?.id ?? 'pc'}>
        {!r || r.t === 'more' ? <ThisPC />
          : r.t === 'item' ? <ItemDetail i={r.item} />
          : r.t === 'other' ? <OtherDetail o={r.other} />
          : r.t === 'tool' ? <ToolDetail t={r.tool} />
          : r.t === 'llm' ? <ModelDetail m={r.model} />
          : r.t === 'hit' ? <HitDetail h={r.hit} />
          : r.t === 'task' ? <TaskDetail t={r.task} /> : null}
      </div>
    </aside>
  )
}

// ---------------------------------------------------------------- parts

const Section = ({ title, side, children }: { title?: string; side?: ComponentChildren; children: ComponentChildren }) => (
  <section>
    {title && <h3><span>{title}</span>{side}</h3>}
    {children}
  </section>
)

function Head({ icon, name, sub, children }: { icon: ComponentChildren; name: string; sub?: ComponentChildren; children?: ComponentChildren }) {
  return (
    <header>
      <div class="who">
        {icon}
        <div>
          <h2>{name}</h2>
          {sub && <p class="sub">{sub}</p>}
        </div>
      </div>
      {children}
    </header>
  )
}

function Facts({ list }: { list: [string, ComponentChildren][] }) {
  return (
    <dl>
      {list.filter((f) => f[1]).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
    </dl>
  )
}

const Copied = ({ text, what, shown = text }: { text: string; what: string; shown?: string }) => (
  <span class="path">
    <span>{shown}</span>
    <button type="button" class="icon" title={`Copy the ${what.toLowerCase()}`} aria-label={`Copy the ${what.toLowerCase()}`} onClick={() => copy(text, what)}><Glyph name="copy" size={14} /></button>
  </span>
)

const Path = ({ path }: { path: string }) => <Copied text={path} what="Path" />

/** The two or three things most likely wanted, then the rest as a short list. */
function Actions({ list }: { list: Action[] }) {
  const front = list.filter((a) => !['update', 'reveal', 'config', 'web', 'backup', 'uninstall', 'delete'].includes(a.id)).slice(0, 3)
  return front.length ? (
    <div class="acts">
      {front.map((a, n) => <Button key={a.id} kind={n === 0 && !a.off && a.id !== 'stop' ? 'main' : ''} off={!!a.off} title={a.off} onClick={a.run}>{a.label}</Button>)}
    </div>
  ) : null
}

const signs: Record<string, string> = { reveal: 'folder', config: 'folder', web: 'out', backup: 'copy', update: 'refresh', uninstall: 'close', delete: 'close' }

function MoreActions({ list }: { list: Action[] }) {
  const rest = list.filter((a) => ['reveal', 'config', 'web', 'backup', 'uninstall', 'delete'].includes(a.id) || (a.id === 'update' && a.label.startsWith('Look')))
  return rest.length ? (
    <Section>
      <div class="rest">
        {rest.map((a) => <button key={a.id} type="button" class={a.danger ? 'bad' : ''} onClick={a.run}><Glyph name={signs[a.id]} size={15} />{a.label}</button>)}
      </div>
    </Section>
  ) : null
}

function Progress({ t }: { t: Task }) {
  return (
    <Section>
      <div class="job">
        <div class="line"><strong>{taskTitle(t)}</strong><span class="hot">{percent(t)}</span></div>
        <Bar t={t} />
        <div class="line"><span class="dim grow">{taskLine(t)}</span><Link onClick={() => cancel(t)}>Cancel</Link></div>
      </div>
    </Section>
  )
}

function Console({ text }: { text: string }) {
  const box = useRef<HTMLPreElement>(null)
  const low = useRef(true)
  useLayoutEffect(() => {
    if (low.current && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [text])
  return <pre class="console" ref={box} tabIndex={0} onScroll={(e) => { const el = e.currentTarget; low.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24 }}>{text}</pre>
}

/** Calls again and again while the window can be seen. */
function useEvery(ms: number, on: boolean, run: () => Promise<unknown>, keys: unknown[]) {
  useEffect(() => {
    let live = true
    let timer: ReturnType<typeof setTimeout> | undefined
    const tick = async () => {
      if (document.visibilityState === 'visible') await run().catch(() => {})
      if (live && on) timer = setTimeout(tick, ms)
    }
    tick()
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, keys)
}

// ---------------------------------------------------------------- an installed thing

function StateLine({ st }: { st?: State }) {
  if (!st) return null
  const parts = [st.since && st.state === 'running' && 'for ' + span(Date.now() - st.since), st.count && st.count > 1 && st.count + ' copies'].filter(Boolean)
  return (
    <div class="state">
      <p><Dot st={st} /><StateText st={st} port />{parts.length > 0 && <span class="dim">&nbsp;{parts.join(', ')}</span>}</p>
      {st.state === 'running' && <p class="dim">{size(st.mem)} memory · {cpu(st.cpu)} CPU{st.held ? ' · no graphics card' : ''}</p>}
      {st.open && <p class="warn">Other computers on your network can reach it.</p>}
    </div>
  )
}

function subtitle(i: Item): string {
  const s = sourceName(i.source)
  const own = here.distro || 'system'
  switch (i.source) {
    case 'windows': return i.publisher || 'Windows program'
    case 'store': return 'From the Microsoft Store'
    case 'mcp': case 'image': case 'container': case 'dotnet': return s
    case 'venv': return 'Python environment'
    case 'wsl': return 'Linux on Windows'
    case 'extension': return `${i.facts?.find((f) => f[0] === 'Editor')?.[1] ?? 'Editor'} extension`
    case 'standalone': return 'Installed on its own'
    case 'folder': return 'Runs from its folder'
    case 'file': return 'Model file'
    case 'ollama': case 'lmstudio': case 'huggingface': return `Model in ${s}`
    case 'uv': case 'pipx': return `Python tool, installed with ${s}`
    case 'apt': case 'rpm': case 'pacman': return i.kind === 'program' ? i.publisher || `${own} program` : `${own} package`
    case 'app': return i.publisher || 'Installed on its own'
    case 'appstore': return 'From the App Store'
    case 'appimage': return 'AppImage, runs from its file'
    case 'snap': return i.kind === 'program' ? 'Snap from the Snap Store' : 'Snap'
    case 'flatpak': return i.kind === 'program' ? 'Flatpak' : 'Used by apps from Flatpak'
    case 'cask': return 'App from Homebrew'
    case 'ximium': return 'Installed by Ximium'
    case 'clt': return 'Part of Apple’s Command Line Tools'
    case 'system': return `Part of ${here.distro || 'the system'}`
  }
  return i.kind === 'runtime' ? `From ${s}` : `${s} package`
}

function ItemDetail({ i }: { i: Item }) {
  const st = stateOf(i.id)
  const u = updateOf(i.id)
  const t = taskFor(i.id)
  const list = actionsFor(i)
  const off = list.find((a) => a.off)
  const numbered = u && newName(i, u)
  const tool = facts.tools.find((x) => x.id === i.tool)
  return (
    <>
      <Head icon={<ItemIcon item={i} size={36} />} name={i.name} sub={subtitle(i)}>
        {i.blurb && <p>{i.blurb}</p>}
        <StateLine st={st} />
        <Actions list={list} />
        {off && <p class="hint">{off.off} <Link onClick={toggleHold}>Turn it off</Link></p>}
      </Head>
      {t && <Progress t={t} />}
      {u && !t && (
        <Section>
          <div class="fresh">
            <span class="grow"><strong>{numbered ? u.latest : 'A newer build'}</strong> is available</span>
            <Button small onClick={() => update(i)}>Update</Button>
            <Button small kind="plain" title="Do not offer this version again" onClick={() => skip(i.id, u.latest)}>Skip</Button>
          </div>
        </Section>
      )}
      {i.tool === 'ollama' && !!st?.loaded?.length && <LoadedModels st={st} />}
      {i.tool === 'n8n' && i.source !== 'container' && <Workflows st={st} />}
      {i.kind === 'service' && i.tool && <SignIn i={i} on={!!st} />}
      <Section>
        <Facts list={[
          ['Version', i.version],
          ['Size', i.size && size(i.size)],
          [i.kind === 'model' ? 'Added' : 'Installed', i.when && <span title={exactly(i.when)}>{day(i.when)}</span>],
          ['Publisher', i.source !== 'windows' && i.publisher],
          ...(i.facts ?? []).map(([k, v]): [string, ComponentChildren] => [k, v]),
          ['Fits', i.kind === 'model' && i.size && !i.tags?.includes('cloud') && fitText(i.size)],
          ['Where', i.path && <Path path={i.path} />],
          ['Opens in', list.some((a) => a.id === 'terminal') && i.kind === 'agent' && (
            <span class="path"><span>{settings.value.folder || facts.home}</span><Link onClick={pickFolder}>Change</Link></span>
          )],
        ]} />
        {i.facts?.some((f) => f[0] === 'Build') && i.source === 'pip' && <p class="hint">A special build that PyPI does not have. Ximium leaves updating it to you.</p>}
        {tool?.note && i.kind === 'service' && !st && <p class="hint">{tool.note}</p>}
      </Section>
      {(st || i.can?.includes('start')) && i.kind === 'service' && i.source !== 'wsl' && <ServiceLog id={i.id} st={st} />}
      <MoreActions list={list} />
      <Copies list={copiesOf(i.id)} />
    </>
  )
}

function Copies({ list }: { list: Item[] }) {
  if (!list.length) return null
  return (
    <Section title={list.length > 1 ? `The same model in ${list.length} other places` : 'The same model in another place'}>
      {list.map((o) => (
        <button key={o.id} type="button" class="entry press place" title="Go to this copy" onClick={() => show(o.id)}>
          <span class="grow">{o.source !== 'file' && <strong>{sourceName(o.source)}</strong>} {o.path}</span>
        </button>
      ))}
    </Section>
  )
}

function fitText(bytes: number): string {
  const g = card()
  const f = fitOf(bytes)
  if (f === 'no') return `Too large for this ${pc()}’s memory`
  if (g?.shared) return f === 'gpu' ? `In the ${size(facts.ram)} of memory` : 'Barely; everything else would have to close'
  if (f === 'gpu') return `In the graphics card’s ${size(g!.vram)}`
  return g ? `Partly; the graphics card has ${size(g.vram)}` : 'In memory, on the processor'
}

interface LogText {
  text: string
  mine: boolean
  path?: string
  at?: number
}

function ServiceLog({ id, st }: { id: string; st?: State }) {
  const [log, setLog] = useState<LogText | null>(null)
  const on = !!st
  useEvery(1500, on, async () => setLog(await call<LogText>('log', { id })), [id, on])
  if (!log?.text) return null
  return (
    <Section title={on && log.mine ? 'Log' : 'Log of the last run'} side={!(on && log.mine) && log.at ? <span class="dim">{ago(log.at)}</span> : <Link onClick={() => call('logs.folder')}>Folder</Link>}>
      <Console text={log.text.trimEnd()} />
    </Section>
  )
}

/** The account Ximium made up for a service that does not start without one. */
function SignIn({ i, on }: { i: Item; on: boolean }) {
  const [l, setL] = useState<{ user: string; password: string } | null>(null)
  const [open, setOpen] = useState(false)
  useEffect(() => {
    let live = true
    call<typeof l>('login', { id: i.id }).then((x) => live && setL(x), () => {})
    return () => void (live = false)
  }, [i.id, on])
  if (!l) return null
  return (
    <Section title="Sign in" side={<Link onClick={() => setOpen(!open)}>{open ? 'Hide' : 'Show'}</Link>}>
      <Facts list={[
        ['Name', <Copied text={l.user} what="Name" />],
        ['Password', <Copied text={l.password} shown={open ? l.password : '•'.repeat(12)} what="Password" />],
      ]} />
      <p class="hint">Ximium made up this password for the first start. If you change it in {i.name}, yours counts.</p>
    </Section>
  )
}

function LoadedModels({ st }: { st: State }) {
  return (
    <Section title="Loaded models">
      {st.loaded!.map((l) => (
        <div class="entry" key={l.name}>
          <span class="grow"><strong>{l.name}</strong><span class="dim">{l.vram > 0 ? size(l.vram) + ' on the graphics card' : size(l.size) + ' in memory'}</span></span>
          <Button small onClick={() => unload(l.name)}>Unload</Button>
        </div>
      ))}
    </Section>
  )
}

function Workflows({ st }: { st?: State }) {
  const [list, setList] = useState<Workflow[] | null>(null)
  const [err, setErr] = useState('')
  const [all, setAll] = useState(false)
  const on = st?.state === 'running'
  useEffect(() => {
    let live = true
    call<Workflow[]>('workflows').then((w) => live && (setList(w ?? []), setErr('')), (e: Error) => live && setErr(e.message))
    return () => void (live = false)
  }, [on])
  if (err) return <Section title="Workflows"><p class="hint">Ximium cannot list them: {err}.</p></Section>
  if (!list?.length) return null
  const base = (st?.url ?? 'http://localhost:5678').replace(/\/$/, '')
  const shown = all ? list : list.slice(0, 5)
  return (
    <Section title="Workflows" side={<span class="dim">{count(list.length)}</span>}>
      {shown.map((w) => (
        <button key={w.id} type="button" class="entry press" disabled={!on} title={on ? 'Open in the browser' : 'Start n8n to open it'} onClick={() => openUrl(`${base}/workflow/${encodeURIComponent(w.id)}`)}>
          <i class={'dot' + (w.active ? ' running' : '')} />
          <span class="grow cut">{w.name}</span>
          <span class="dim">{w.active ? 'active' : day(w.updated)}</span>
        </button>
      ))}
      {list.length > shown.length && <Link onClick={() => setAll(true)}>Show all {list.length}</Link>}
    </Section>
  )
}

function OtherDetail({ o }: { o: Other }) {
  const tool = facts.tools.find((t) => t.id === o.tool)
  return (
    <>
      <Head icon={o.tool || o.brand ? <BrandIcon brand={o.brand} name={o.name} size={36} /> : <SourceIcon source="windows" size={36} />} name={o.name} sub="Running, but not found as an installed program">
        {tool && <p>{tool.blurb}</p>}
        <StateLine st={o} />
        <Actions list={actionsForOther(o)} />
      </Head>
      <Section>
        <Facts list={[['Ports', o.ports?.join(', ')], ['Process', o.pid && String(o.pid)], ['Where', o.path && <Path path={o.path} />]]} />
      </Section>
    </>
  )
}

// ---------------------------------------------------------------- things to install

/** How Ximium installs something, where a single word is not enough. */
const how: Partial<Record<Method['via'], string>> = {
  cask: 'Download from its makers, checked against Homebrew’s list', github: 'Newest release on GitHub, with its checksum', node: 'Download from nodejs.org, with its checksum',
  python: 'uv, which Ximium brings along', vscode: 'Download from Microsoft, with its checksum', clt: 'Apple’s Command Line Tools', script: 'Its own installer, in a terminal',
}
const named = new Set<Method['via']>(['winget', 'npm', 'uv', 'docker', 'system', 'brew'])

function ToolDetail({ t }: { t: Tool }) {
  const have = installed.value.get(t.id)
  if (have) return <ItemDetail i={have} />
  const m = t.install?.[0]
  const job = taskForTool(t.id)
  return (
    <>
      <Head icon={<BrandIcon brand={t.brand} name={t.name} size={36} />} name={t.name} sub={facts.groups.find((g) => g[0] === t.group)?.[1]}>
        <p>{t.blurb}</p>
        {!job && <div class="acts">{m ? <Button kind="main" onClick={() => install(t)}>Install</Button> : null}<Button onClick={() => openUrl(t.home)}>Website</Button></div>}
      </Head>
      {job && <Progress t={job} />}
      <Section>
        {m ? <Facts list={[['Installs with', how[m.via] ?? methodName(m.via)], ['Package', named.has(m.via) && m.pkg], ['On disk', m.disk && 'About ' + size(m.disk * 1024 * 1024)], ['Needs', m.via === 'npm' ? 'Node.js ' + range(m.node) : m.via === 'uv' ? 'uv, which brings Python along' : m.via === 'docker' ? (here.os === 'linux' ? 'Docker' : 'Docker Desktop') : '']]} />
          : <p class="hint">Ximium finds and runs it, but it has to be installed from its own site.</p>}
        {t.note && <p class="hint">{t.note}</p>}
      </Section>
    </>
  )
}

/** ">=24.16 <25 || >=26.1" as a person would say it. */
const range = (r = '') => r.split('||').map((p) => p.trim().replace(/^>=\s*/, '').replace(/^\^/, '').replace(/\s*<\s*[\d.]+$/, '')).join(' or ') + (r.includes('||') && !/\|\|\s*>=[\d.]+$/.test(r) ? '' : ' or newer')

const abilities: Record<string, string> = { vision: 'sees images', tools: 'uses tools', thinking: 'thinks before answering', embedding: 'makes text searchable' }

function ModelDetail({ m }: { m: Model }) {
  const pickOf = best(m.sizes, (s) => s.gb * 1e9)
  const g = card()
  const can = (m.can ?? []).map((c) => abilities[c] ?? c)
  const about = can.length ? can.join(', ').replace(/, ([^,]*)$/, ' and $1') : ''
  return (
    <>
      <Head icon={<BrandIcon brand={m.brand} name={m.title} size={36} />} name={m.title} sub={`Model by ${m.by}`}>
        <p>{m.blurb}{about && ` It ${about}.`}</p>
      </Head>
      <Section title="Sizes" side={g && <span class="dim">{g.shared ? `${size(facts.ram)} of memory here` : `graphics card ${size(g.vram)}`}</span>}>
        {m.sizes.map((s) => {
          const full = `${m.name}:${s.tag}`
          const have = haveModel(m.name, s.tag)
          return <SizeRow key={s.tag} tag={s.tag} full={full} bytes={s.gb * 1e9} have={have?.id} best={s === pickOf && m.sizes.length > 1} />
        })}
      </Section>
      <Section>
        <div class="rest"><button type="button" onClick={() => openUrl('https://ollama.com/library/' + m.name)}><Glyph name="out" size={15} />Model page</button></div>
      </Section>
    </>
  )
}

function SizeRow({ tag, full, bytes, have, best }: { tag: string; full: string; bytes: number; have?: string; best?: boolean }) {
  const job = pulling(full)
  const f = fitOf(bytes)
  return (
    <div class="entry tall">
      <span class="grow">
        <strong>{tag}</strong> {size(bytes)}
        <span class={'dim' + (best ? ' best' : '')}>{best ? `Best match for this ${pc()}` : f === 'no' ? `Too large for this ${pc()}` : card()?.shared ? (f === 'gpu' ? 'Fits in memory' : 'Barely fits in memory') : f === 'gpu' ? 'Fits the graphics card' : card() ? 'Larger than the graphics card, slower' : 'Runs on the processor'}</span>
      </span>
      {job ? <><Button small kind="plain" title="Cancel" onClick={() => cancel(job)}><span class="hot">{percent(job) || 'Starting…'}</span></Button><Bar t={job} /></>
        : have ? <Button small kind="plain" onClick={() => reveal(have)}>On this {pc()}</Button>
        : <Button small onClick={() => pull(full, bytes)}>Download</Button>}
    </div>
  )
}

function HitDetail({ h }: { h: Hit }) {
  const model = h.via === 'ollama'
  const [list, setList] = useState<Quant[] | null>(null)
  const [err, setErr] = useState('')
  useEffect(() => {
    if (!model) return
    let live = true
    call<Quant[] | null>('quants', { name: h.name }).then((q) => live && setList(q ?? []), (e: Error) => live && setErr(e.message))
    return () => void (live = false)
  }, [h.name])
  const job = busyTasks.value.find((t) => t.kind === 'install' && t.title === h.name)
  const pickOf = list && best(list, (q) => q.size)
  return (
    <>
      <Head icon={<SourceIcon source={model ? 'huggingface' : h.via === 'winget' ? 'windows' : h.via} size={36} />} name={h.title} sub={h.by && `By ${h.by}`}>
        {h.blurb && <p>{h.blurb}</p>}
        <div class="acts">
          {!model && !job && <Button kind="main" onClick={() => installHit(h)}>Install</Button>}
          {h.web && <Button onClick={() => openUrl(h.web!)}>{model ? 'Model page' : 'Website'}</Button>}
        </div>
      </Head>
      {job && <Progress t={job} />}
      {model && (
        <Section title="Sizes">
          {err ? <p class="hint">{err}</p> : !list ? <p class="hint busy">Asking Hugging Face…</p> : !list.length ? <p class="hint">This model has no files Ollama can use.</p>
            : list.map((q) => <SizeRow key={q.tag} tag={q.tag} full={`${h.name}:${q.tag}`} bytes={q.size} have={byId.value.has(`ollama:${h.name}:${q.tag}`) ? `ollama:${h.name}:${q.tag}` : undefined} best={q === pickOf && list.length > 1} />)}
          {!hasOllama() && <p class="hint">Downloads go through Ollama, which is not installed yet.</p>}
        </Section>
      )}
      <Section>
        <Facts list={[['Version', h.version], ['Installs with', model ? 'Ollama' : h.via === 'system' ? here.distro || 'The system' : shopName(h.via)], ['Package', !model && h.name], ['Downloads', h.count && count(h.count) + (h.via === 'npm' ? ' a week' : '')]]} />
        {(h.via === 'npm' || h.via === 'uv') && <p class="hint">Anyone can publish on {shopName(h.via)}. Check that this is the one you mean.</p>}
        {h.via === 'system' && <p class="hint">The system asks for your password before it installs.</p>}
      </Section>
    </>
  )
}

// ---------------------------------------------------------------- a task

function TaskDetail({ t }: { t: Task }) {
  const [text, setText] = useState('')
  const got = useRef({ id: '', next: 0, lines: [] as string[] })
  const on = active(t)
  useEvery(600, on, async () => {
    if (got.current.id !== t.id) got.current = { id: t.id, next: 0, lines: [] }
    const g = got.current
    const r = await call<{ lines: string[] | null; next: number }>('task.log', { id: t.id, from: g.next })
    if (!r.lines?.length || got.current !== g || r.next === g.next) return
    g.lines = [...g.lines, ...r.lines].slice(-4000)
    g.next = r.next
    setText(g.lines.join('\n'))
  }, [t.id, on])
  const redo = t.state === 'failed' || t.state === 'cancelled' ? again(t) : undefined
  const item = t.item ? byId.value.get(t.item) : undefined
  const next = item && !on && t.state === 'done' && t.kind !== 'backup' ? actionsFor(item).find((a) => ['start', 'open', 'launch', 'terminal'].includes(a.id)) : undefined
  return (
    <>
      <Head icon={<TaskIcon t={t} size={36} />} name={taskTitle(t)} sub={t.state === 'failed' ? <span class="bad">It did not work</span> : t.state === 'running' ? percent(t) || 'Working' : taskLine(t)}>
        {on && <><Bar t={t} />{t.state === 'running' && t.step && <p class="dim">{t.step}</p>}</>}
        {t.err && t.state === 'failed' && <p class="keep">{t.err}</p>}
        {t.note && <p>{t.note}</p>}
        <div class="acts">
          {on && <Button onClick={() => cancel(t)}>Cancel</Button>}
          {redo && <Button kind="main" onClick={redo}>Try again</Button>}
          {t.fix && !on && <Button kind="main" onClick={() => runFix(t)}>{t.fix.label}</Button>}
          {next && !t.fix && <Button kind="main" onClick={next.run}>{next.label}</Button>}
          {item && !on && <Button onClick={() => reveal(item.id)}>Details</Button>}
        </div>
      </Head>
      {text && <Section title="Output" side={<Link onClick={() => copy(text, 'Output')}>Copy</Link>}><Console text={text} /></Section>}
    </>
  )
}

// ---------------------------------------------------------------- this PC

function ThisPC() {
  const l = live.value
  const on = Object.keys(l.items).map((id) => byId.value.get(id)).filter((i): i is Item => !!i)
  const others = l.others ?? []
  const idle = items.value.filter((i) => i.kind === 'service' && !l.items[i.id] && i.can?.some((c) => c === 'start' || c === 'launch')).sort((a, b) => Number(b.can!.includes('start')) - Number(a.can!.includes('start')) || collate(a.name, b.name))
  const [all, setAll] = useState(false)
  const shown = all ? idle : idle.slice(0, 5)
  const g = card() ?? facts.gpus[0]
  return (
    <>
      <Head icon={null} name={thisPC()} sub={<>{g && <span class="block">{g.name}{g.vram > 0 && !g.shared && `, ${size(g.vram)}`}</span>}{facts.ram > 0 && size(facts.ram) + ' of memory'}</>} />
      {view.value !== 'running' && <Section title="Running" side={(on.length + others.length > 0) && <span class="dim">{size([...on.map((i) => l.items[i.id].mem), ...others.map((o) => o.mem)].reduce((a, b) => a + b, 0))}</span>}>
        {on.map((i) => <Runner key={i.id} id={i.id} name={i.name} icon={<ItemIcon item={i} />} st={l.items[i.id]} list={actionsFor(i)} />)}
        {others.map((o) => <Runner key={o.id} id={o.id} name={o.name} icon={o.tool || o.brand ? <BrandIcon brand={o.brand} name={o.name} /> : <SourceIcon source="windows" />} st={o} list={actionsForOther(o)} />)}
        {!on.length && !others.length && <p class="hint">None of the tools Ximium knows is running.</p>}
      </Section>}
      {idle.length > 0 && (
        <Section title="Ready to start">
          {shown.map((i) => {
            const a = actionsFor(i)[0]
            const t = taskFor(i.id)
            return (
              <div class="entry" key={i.id}>
                <ItemIcon item={i} />
                <button type="button" class="grow cut name" onClick={() => reveal(i.id)}>{i.name}</button>
                {t ? <span class="hot">{percent(t) || 'Busy'}</span> : <Button small onClick={a.run}>{a.label}</Button>}
              </div>
            )
          })}
          {idle.length > shown.length && <Link onClick={() => setAll(true)}>{plural(idle.length - shown.length, 'more', 'more')}</Link>}
        </Section>
      )}
      <Space />
      {view.value !== 'updates' && <Section title="Updates" side={updates.value.busy ? <span class="dim busy">looking…</span> : updates.value.at ? <span class="dim">{ago(updates.value.at)}</span> : null}>
        <div class="entry">
          <span class="grow">{updateCount.value ? plural(updateCount.value, 'update') + ' available' : updates.value.at ? 'Everything is up to date' : 'Not checked yet'}</span>
          {updateCount.value ? <Button small onClick={() => go('updates')}>Review</Button> : <Button small off={updates.value.busy} onClick={checkUpdates}>Check</Button>}
        </div>
      </Section>}
    </>
  )
}

function Runner({ id, name, icon, st, list }: { id: string; name: string; icon: ComponentChildren; st: State; list: Action[] }) {
  const open = list.find((a) => a.id === 'open' || a.id === 'launch')
  const stop = list.find((a) => a.id === 'stop')
  const show = () => { go('running'); pick(id) }
  return (
    <div class="entry">
      {icon}
      <button type="button" class="grow cut name" onClick={show}>{name}<span class="dim">{st.state !== 'running' ? <StateText st={st} /> : [st.ports?.[0], size(st.mem)].filter(Boolean).join(' · ')}</span></button>
      {st.state === 'running' && open && <Button small onClick={open.run}>{open.label}</Button>}
      {st.state !== 'stopping' && stop && <Button small onClick={stop.run}>Stop</Button>}
    </div>
  )
}

/** "C: Windows", "Macintosh HD", or where a disk is mounted. */
const driveName = (d: Drive) =>
  /^[A-Z]:/i.test(d.root) ? <>{d.root.replace(/\\$/, '')} {d.label && <span class="dim">{d.label}</span>}</> : d.label || (d.root === '/' ? 'System disk' : d.root)

/** Free space, with the part that AI models take. */
function Space() {
  const list = (drives.value.list ?? []).filter((d) => d.fixed && d.total)
  if (!list.length) return null
  const models = items.value.filter((i) => i.kind === 'model' && i.size && i.path)
  const low = (s: string) => s.toLowerCase().replaceAll('/', '\\')
  // the drive with the longest matching start, since "/" is the start of everything
  const on = (p: string) => list.filter((d) => low(p).startsWith(low(d.root))).sort((a, b) => b.root.length - a.root.length)[0]
  let sum = 0
  const rows = list.map((d) => {
    const ai = models.filter((m) => on(m.path!) === d).reduce((n, m) => n + m.size!, 0)
    sum += ai
    return { d, ai, used: d.total - d.free }
  })
  return (
    <Section title="Space" side={sum > 0 && <button type="button" class="link key" onClick={() => go('model')}><i />models {size(sum)}</button>}>
      {rows.map(({ d, ai, used }) => (
        <div class="drive" key={d.root} title={`${d.root}: ${size(used)} of ${size(d.total)} used${ai ? `, ${size(ai)} by models` : ''}`}>
          <div class="line"><span>{driveName(d)}</span><span class={d.free < d.total * 0.07 ? 'warn' : 'dim'}>{size(d.free)} free</span></div>
          <span class="gauge"><i style={{ width: (Math.max(0, used - ai) / d.total) * 100 + '%' }} /><b style={{ width: (Math.min(ai, used) / d.total) * 100 + '%' }} /></span>
        </div>
      ))}
    </Section>
  )
}
