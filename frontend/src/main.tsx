import { useSignalEffect } from '@preact/signals'
import { render } from 'preact'
import { useEffect } from 'preact/hooks'
import { checkUpdates, primary, removeRow } from './actions'
import { call } from './api'
import { Panel } from './detail'
import { DriveLine, Rail, Search, searchBox, Status, Strip } from './frame'
import { List, rowMenu } from './list'
import { Menu, Question, SettingsBox, Toasts } from './overlays'
import {
  broken, chosen, edge, go, menu, pick, picked, query, question, ready, rescan, rows, sections, setQuery, settingsOpen, start, step, tasks, updates, view,
} from './store'
import { Button } from './bits'
import { ago } from './format'
import { command, registries } from './system'
import './style.css'
import './theme'

function Empty() {
  const v = view.value
  const q = query.value.trim()
  const say = (title: string, text: string, label?: string, run?: () => void) => <div class="empty"><strong>{title}</strong><p>{text}</p>{label && <Button onClick={run}>{label}</Button>}</div>
  if (v === 'activity') return q ? say('Nothing matches', `No task is called “${q}”.`) : say('Nothing has run yet', 'Installs, updates and downloads show up here with everything they print.', 'Install something', () => go('install'))
  if (v === 'updates') {
    if (q) return say('Nothing matches', `No update is called “${q}”.`)
    if (updates.value.busy) return say('Looking for updates', `Asking ${registries()} what is new.`)
    return updates.value.at ? say('Everything is up to date', `Checked ${ago(updates.value.at)}.`, 'Check again', checkUpdates) : say('Not checked yet', `Ximium asks ${registries()} what is new.`, 'Check now', checkUpdates)
  }
  if (v === 'running') return q ? say('Nothing matches', `Nothing called “${q}” is running.`) : say('Nothing is running', 'Tools and servers show up here as soon as they start, whoever starts them.', 'Show services', () => go('service'))
  if (v === 'install') return say('Nothing found', 'Try another name.')
  const label = sections.find((s) => s.id === v)!.label.toLowerCase()
  return say(`No ${v === 'all' ? 'items' : label} found`, v === 'model' ? 'Ximium looks in Ollama, LM Studio, the Hugging Face cache and on your drives.' : 'Ximium looks again whenever something is installed.', 'Install something', () => go('install'))
}

function App() {
  // The Go side works less while nobody is looking.
  useEffect(() => {
    const tell = () => void call('seen', { seen: document.visibilityState !== 'visible' ? 0 : document.hasFocus() ? 2 : 1 }).catch(() => {})
    tell()
    for (const e of ['focus', 'blur']) addEventListener(e, tell)
    document.addEventListener('visibilitychange', tell)
  }, [])
  useSignalEffect(() => {
    const t = tasks.value.filter((t) => t.state === 'running').length
    document.title = t ? `Ximium (${t})` : 'Ximium'
  })
  if (broken.value) return <div class="empty whole"><strong>Ximium could not start its engine</strong><p>{broken.value}</p><Button onClick={() => location.reload()}>Try again</Button></div>
  if (!ready.value) return <div class="app"><div class="search" /></div>
  return (
    <div class={'app' + (chosen.value ? ' has' : '')}>
      <Search />
      <Rail />
      <main>
        <Strip />
        {rows.value.length ? <List /> : <Empty />}
        <DriveLine />
      </main>
      <Panel />
      <Status />
      <Toasts />
      <SettingsBox />
      <Question />
      <Menu />
    </div>
  )
}

// ---------------------------------------------------------------- keys

const typing = (e: KeyboardEvent) => e.key.length === 1 && !e.ctrlKey && !e.altKey && !e.metaKey

addEventListener('keydown', (e) => {
  if (!ready.value) return
  if (e.key === 'F5' || (command(e) && e.key.toLowerCase() === 'r')) {
    e.preventDefault()
    if (!e.repeat) rescan()
    return
  }
  if (question.value || settingsOpen.value || menu.value) return
  const box = searchBox.el
  const at = document.activeElement as HTMLElement | null
  const inBox = at === box
  const onButton = at instanceof HTMLButtonElement
  if (command(e)) {
    const k = e.key.toLowerCase()
    const n = Number.parseInt(e.key, 10)
    if (k === 'f' || k === 'k' || k === 'l') box?.focus(), box?.select()
    else if (k === ',') settingsOpen.value = true
    else if (k === 'i') go('install')
    else if (n >= 1 && n <= 9) go(sections[n - 1].id)
    else return
    e.preventDefault()
    return
  }
  const page = Math.max(4, Math.floor((innerHeight - 170) / 30) - 1)
  const moves: Record<string, () => void> = {
    ArrowDown: () => step(1), ArrowUp: () => step(-1), PageDown: () => step(page), PageUp: () => step(-page),
    ...(inBox && query.value ? {} : { Home: () => edge(false), End: () => edge(true) }),
  }
  const move = moves[e.key]
  if (move && !(at?.closest('.console'))) {
    e.preventDefault()
    move()
  } else if (e.key === 'Enter' && !onButton) {
    e.preventDefault()
    if (e.repeat) return
    if (chosen.value) primary(chosen.value)
    else step(1)
  } else if (e.key === 'Escape') {
    if (query.value) setQuery('')
    else pick('')
    box?.focus()
  } else if (e.key === 'Delete' && (!inBox || !query.value) && chosen.value) {
    removeRow(chosen.value)
    e.preventDefault()
  } else if ((e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) && chosen.value) {
    const r = document.getElementById('row-' + picked.value)?.getBoundingClientRect()
    if (r) rowMenu(chosen.value, r.left + 60, r.bottom)
    e.preventDefault()
  } else if (typing(e) && !inBox && !(onButton && e.key === ' ')) {
    box?.focus() // the letter lands in the box by itself
  }
})
addEventListener('contextmenu', (e) => {
  const el = e.target as HTMLElement
  if (!el.closest('input, .console, .selectable')) e.preventDefault()
})
// A file dropped on the window must not replace the page.
for (const n of ['dragover', 'drop']) addEventListener(n, (e) => e.preventDefault())

start()
render(<App />, document.getElementById('app')!)
