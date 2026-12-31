// What appears on top of the window: menus, questions, settings, messages.
import type { ComponentChildren } from 'preact'
import { useLayoutEffect, useRef } from 'preact/hooks'
import { openUrl, pickFolder, scanDrives, toggleHold } from './actions'
import { call } from './api'
import { Button, Link, Switch } from './bits'
import { Icon, site, Word, Xim } from './brand'
import { ago } from './format'
import { Glyph } from './icons'
import { byId, drives, drop, facts, menu, question, reveal, save, settings, settingsOpen, showTask, toasts } from './store'
import { onMac, onWindows, registries } from './system'
import type { Settings } from './types'

// ---------------------------------------------------------------- menu

export function Menu() {
  const m = menu.value
  const box = useRef<HTMLDivElement>(null)
  const back = useRef<HTMLElement | null>(null)
  useLayoutEffect(() => {
    const el = box.current
    if (!m || !el) return
    back.current ??= document.activeElement as HTMLElement
    const { offsetWidth: w, offsetHeight: h } = el
    el.style.left = Math.max(6, Math.min(m.right ? m.x - w : m.x, innerWidth - w - 6)) + 'px'
    el.style.top = Math.max(6, m.y + h > innerHeight - 6 ? m.y - h - 4 : m.y) + 'px'
    el.querySelector<HTMLElement>('button:not(:disabled)')?.focus()
  }, [m])
  if (!m) return null
  const close = () => {
    menu.value = null
    back.current?.focus({ preventScroll: true })
    back.current = null
  }
  const keys = (e: KeyboardEvent) => {
    const list = [...box.current!.querySelectorAll<HTMLElement>('button:not(:disabled)')]
    const i = list.indexOf(document.activeElement as HTMLElement)
    if (e.key === 'ArrowDown') list[(i + 1) % list.length]?.focus()
    else if (e.key === 'ArrowUp') list[(i - 1 + list.length) % list.length]?.focus()
    else if (e.key === 'Escape' || e.key === 'Tab') close()
    else if (e.key !== 'Enter' && e.key !== ' ') return
    else return e.stopPropagation()
    e.preventDefault()
    e.stopPropagation()
  }
  return (
    <div class="veil clear" onMouseDown={(e) => { if (e.target === e.currentTarget) close() }} onContextMenu={(e) => { e.preventDefault(); close() }}>
      <div class="menu" role="menu" ref={box} onKeyDown={keys}>
        {m.items.map((i, n) => (
          <button key={n} type="button" role={i.on === undefined ? 'menuitem' : 'menuitemradio'} aria-checked={i.on} class={(i.gap ? 'gap' : '') + (i.danger ? ' bad' : '')} disabled={i.off} onClick={() => { close(); i.run?.() }}>{i.label}{i.count !== undefined && <span class="dim">{i.count}</span>}</button>
        ))}
      </div>
    </div>
  )
}

// ---------------------------------------------------------------- dialogs

function Dialog({ title, close, children, foot }: { title: string; close: () => void; children?: ComponentChildren; foot: ComponentChildren }) {
  const box = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const back = document.activeElement as HTMLElement | null
    ;(box.current?.querySelector<HTMLElement>('[data-first]') ?? box.current?.querySelector<HTMLElement>('footer button:last-child'))?.focus()
    return () => back?.focus({ preventScroll: true })
  }, [])
  const keys = (e: KeyboardEvent) => {
    e.stopPropagation()
    if (e.key === 'Enter' && e.repeat) e.preventDefault() // a key held down is not an answer
    if (e.key === 'Escape') close()
    if (e.key !== 'Tab') return
    const list = [...box.current!.querySelectorAll<HTMLElement>('button:not(:disabled), input, [tabindex="0"]')]
    const [first, last] = [list[0], list.at(-1)]
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last?.focus() }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first?.focus() }
  }
  return (
    <div class="veil" onMouseDown={(e) => { if (e.target === e.currentTarget) close() }}>
      <div class="dialog" role="dialog" aria-modal="true" aria-label={title} ref={box} onKeyDown={keys}>
        <h2>{title}</h2>
        {children}
        <footer>{foot}</footer>
      </div>
    </div>
  )
}

export function Question() {
  const q = question.value
  if (!q) return null
  return (
    <Dialog key={q.title} title={q.title} close={() => q.answer(false)} foot={<><Button onClick={() => q.answer(false)}>Cancel</Button><Button kind={q.danger ? 'bad' : 'main'} onClick={() => q.answer(true)}>{q.ok}</Button></>}>
      {q.text && <p>{q.text}</p>}
      {q.list && <ol>{q.list.map((l) => <li key={l}>{l}</li>)}</ol>}
    </Dialog>
  )
}

const Line = ({ label, about, children }: { label: string; about?: ComponentChildren; children: ComponentChildren }) => (
  <div class="set">
    <div><strong>{label}</strong>{about && <span class="dim">{about}</span>}</div>
    {children}
  </div>
)

const looks = (): [Settings['theme'], string][] => [['system', onWindows() ? 'Windows' : 'System'], ['light', 'Light'], ['dark', 'Dark']]

export function SettingsBox() {
  if (!settingsOpen.value) return null
  const s = settings.value
  const d = drives.value
  const close = () => (settingsOpen.value = false)
  return (
    <Dialog title="Settings" close={close} foot={<Button kind="main" onClick={close}>Done</Button>}>
      {!onMac() && <Line label="GPU hold" about="Services and terminals started here run without the graphics card, and no model is loaded.">
        <Switch label="GPU hold" on={s.holdGpu} onChange={toggleHold} />
      </Line>}
      <Line label="Look for updates by itself" about={`Once a day, from ${registries()}. Nothing is installed without you.`}>
        <Switch label="Look for updates by itself" on={s.updates} onChange={(on) => save({ updates: on })} />
      </Line>
      <Line label="Look for model files by itself" about={<>Once a day, on all drives.{d.at ? ` Last time ${ago(d.at)}.` : ''} {!d.busy && <Link onClick={() => scanDrives(false)}>Now</Link>}</>}>
        <Switch label="Look for model files by itself" on={s.drives} onChange={(on) => save({ drives: on })} />
      </Line>
      <Line label="Show dependencies" about="Packages that are only there because another package needs them.">
        <Switch label="Show dependencies" on={s.showDeps} onChange={(on) => save({ showDeps: on })} />
      </Line>
      <Line label="Colours">
        <div class="choice" role="radiogroup" aria-label="Colours">
          {looks().map(([id, label]) => <button key={id} type="button" role="radio" aria-checked={s.theme === id} class={s.theme === id ? 'on' : ''} onClick={() => save({ theme: id })}>{label}</button>)}
        </div>
      </Line>
      <Line label="Terminals open in" about={<span class="cut">{s.folder || facts.home}</span>}>
        <Button small onClick={pickFolder}>Change</Button>
      </Line>
      <Line label="Logs of services" about="What each service printed, one file each.">
        <Button small onClick={() => call('logs.folder')}>Show</Button>
      </Line>
      <div class="about">
        <Icon size={44} />
        <div>
          <p><Word height={13} /> <span class="dim">{facts.version}</span></p>
          <p>All your AI tools. One small window.</p>
          <p class="dim">Made by <Xim height={9} /> · <Link onClick={() => openUrl(site)}>{site.slice(8)}</Link></p>
        </div>
      </div>
      <p class="hint"><Link onClick={() => openUrl('https://github.com/sFahim-13/ximium')}>Free software</Link> under the <span class="keep"><Link onClick={() => openUrl('https://www.gnu.org/licenses/gpl-3.0.html')}>GPL 3</Link>.</span> Icons by <Link onClick={() => openUrl('https://github.com/lobehub/lobe-icons')}>Lobe Icons</Link> and <span class="keep"><Link onClick={() => openUrl('https://simpleicons.org')}>Simple Icons</Link>.</span> Product names and marks belong to their owners.</p>
    </Dialog>
  )
}

// ---------------------------------------------------------------- messages

export function Toasts() {
  return (
    <div class="toasts" role="status" aria-live="polite">
      {toasts.value.map((t) => (
        <div key={t.n} class={'toast ' + t.kind}>
          <div><strong>{t.title}</strong>{t.text && <p>{t.text}</p>}
            {t.task ? <Link onClick={() => { drop(t.n); showTask(t.task!) }}>{t.kind === 'error' ? 'What it printed' : 'Details'}</Link>
              : t.item && byId.value.has(t.item) && t.kind === 'error' ? <Link onClick={() => { drop(t.n); reveal(t.item!) }}>Show {byId.value.get(t.item)!.name}</Link> : null}
          </div>
          <button type="button" class="icon" title="Dismiss" aria-label="Dismiss" onClick={() => drop(t.n)}><Glyph name="close" size={12} /></button>
        </div>
      ))}
    </div>
  )
}
