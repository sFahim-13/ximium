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

/** A name with the letters that were searched for in bold. */
export function Marked({ text }: { text: string }) {
  const m = marks(text, words.value)
  if (!m.length) return <>{text}</>
  const out: ComponentChildren[] = []
  let at = 0
  for (const [a, b] of m) {
    if (a > at) out.push(text.slice(at, a))
    out.push(<b>{text.slice(a, b)}</b>)
    at = b
  }
  out.push(text.slice(at))
  return <>{out}</>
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
