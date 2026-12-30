// Small pieces used all over the window.
import type { ComponentChildren } from 'preact'
import { menu, type MenuItem, words } from './store'
import { marks } from './search'
import type { State, Task } from './types'

type Press = (e: MouseEvent) => void

export function Button({ children, onClick, kind = '', small, title, off, class: more = '' }: {
  children: ComponentChildren
  onClick?: Press
  kind?: '' | 'main' | 'plain' | 'bad'
  small?: boolean
  title?: string
  off?: boolean
  class?: string
}) {
  return (
    <button type="button" class={`btn ${kind} ${small ? 'small' : ''} ${more}`} title={title} disabled={off} onClick={(e) => { e.stopPropagation(); onClick?.(e) }} onDblClick={(e) => e.stopPropagation()}>
      {children}
    </button>
  )
}

export const Link = ({ children, onClick, title }: { children: ComponentChildren; onClick: Press; title?: string }) => (
  <button type="button" class="link" title={title} onClick={onClick}>{children}</button>
)

export function Switch({ on, onChange, label }: { on: boolean; onChange: (on: boolean) => void; label: string }) {
  return (
    <button type="button" role="switch" aria-checked={on} aria-label={label} class="switch" onClick={() => onChange(!on)}>
      <i />
    </button>
  )
}

/** A name with the letters that were searched for in bold, or a part of one. */
export function Marked({ text, from = 0, to = text.length }: { text: string; from?: number; to?: number }) {
  const out: ComponentChildren[] = []
  let at = from
  for (const [a, b] of marks(text, words.value)) {
    if (b <= from || a >= to) continue
    if (a > at) out.push(text.slice(at, a))
    out.push(<b>{text.slice(Math.max(a, from), Math.min(b, to))}</b>)
    at = Math.min(b, to)
  }
  out.push(text.slice(at, to))
  return <>{out}</>
}

/** Where a long name can be cut so that its end stays: "(x64)" or "-Q4_K_M" is often all that tells two things apart. */
function tail(name: string): number {
  if (name.length < 24) return name.length
  const m = /\s*\([^()]{1,16}\)$/.exec(name) ?? (/\s/.test(name) ? /\s+\S{1,14}$/ : /[-_.][^\s]{5,13}$/).exec(name)
  return m ? m.index : /\s/.test(name) ? name.length : name.length - 8
}

/** A name in a list, cut in the middle when there is no room for all of it. */
export function Title({ text }: { text: string }) {
  const at = tail(text)
  const whole = (e: MouseEvent) => {
    const el = e.currentTarget as HTMLElement
    const head = el.firstElementChild as HTMLElement
    el.title = head.scrollWidth > head.clientWidth ? text : ''
  }
  return (
    <span class="n" onMouseEnter={whole}>
      <span class="cut"><Marked text={text} to={at} /></span>
      {at < text.length && <span class="end"><Marked text={text} from={at} /></span>}
    </span>
  )
}

export const Dot = ({ st }: { st?: State }) => <i class={'dot ' + (st?.state ?? '')} />

export function Bar({ t }: { t: Task }) {
  const known = t.progress >= 0 && t.state === 'running'
  return <span class={'bar' + (known ? '' : t.state === 'running' ? ' roam' : ' wait')} role="progressbar" aria-valuenow={known ? Math.round(t.progress * 100) : undefined}><i style={known ? { width: t.progress * 100 + '%' } : undefined} /></span>
}

export const percent = (t: Task) => (t.state === 'queued' ? 'Waiting' : t.progress >= 0 ? Math.floor(t.progress * 100) + '%' : '')

/** Opens a menu below a button. */
export function openMenu(e: MouseEvent, items: MenuItem[], right = false) {
  const r = (e.currentTarget as HTMLElement).getBoundingClientRect()
  menu.value = { x: right ? r.right : r.left, y: r.bottom + 4, items, right }
}
