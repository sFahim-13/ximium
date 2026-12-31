// Everything around the list: search on top, sections on the left, filters
// above the list and the status line below.
import { useLayoutEffect, useRef, useState } from 'preact/hooks'
import { checkUpdates, clearTasks, openUrl, scanDrives, stopDrives, toggleHold, updateAll } from './actions'
import { Bar, Button, Link, openMenu, percent } from './bits'
import { site, Xim } from './brand'
import { ago, count, ms, plural, size } from './format'
import { Glyph } from './icons'
import { taskTitle } from './list'
import { onMac, onWindows, pc } from './system'
import {
  busyTasks, counts, drives, facts, findings, found, from, go, hiddenDeps, live, origins, query, rescan, rescanning, save, sections, setQuery, settings, settingsOpen, shelf,
  shopList, shopModels, shopName, shops, shopTools, sources, sourceName, tasks, updateItems, updates, view, words,
} from './store'

// ---------------------------------------------------------------- search

export const searchBox = { el: null as HTMLInputElement | null }

export function Search() {
  const box = useRef<HTMLInputElement>(null)
  useLayoutEffect(() => {
    searchBox.el = box.current
    box.current?.focus()
  }, [])
  const working = rescanning.value || Object.values(sources.value).some((s) => s.old)
  const t = busyTasks.value.find((t) => t.state === 'running')
  return (
    <div class="search" role="search">
      <Glyph name="search" size={17} />
      <input ref={box} type="text" value={query.value} placeholder={view.value === 'install' ? `Search tools, models, ${shopList()}` : `Search everything on this ${pc()}`}
        aria-label="Search" spellcheck={false} autocomplete="off" onInput={(e) => setQuery(e.currentTarget.value)} />
      {query.value && <button type="button" class="icon" title="Clear (Esc)" aria-label="Clear the search" onClick={() => { setQuery(''); box.current?.focus() }}><Glyph name="close" size={14} /></button>}
      <button type="button" class={'icon' + (working ? ' turning' : '')} title="Scan again (F5)" aria-label="Scan again" onClick={rescan}><Glyph name="refresh" /></button>
      {(working || t) && (t && !working ? <Bar t={t} /> : <span class="bar roam"><i /></span>)}
    </div>
  )
}

// ---------------------------------------------------------------- sections

export function Rail() {
  const c = counts.value
  const here = view.value
  const asked = words.value.length > 0
  return (
    <nav class="rail" aria-label="Sections">
      {sections.map(({ id, label }) => {
        const n = c[id]
        const first = busyTasks.value.find((t) => t.state === 'running')
        return (
          <button key={id} type="button" class={(id === here ? 'on' : '') + (asked && n === 0 ? ' none' : '') + (id === 'service' || id === 'install' ? ' gap' : '')} aria-current={id === here ? 'page' : undefined} onClick={() => go(id)}>
            <span>{label}</span>
            {id === 'activity' ? (n > 0 && <span class="hot">{(first && percent(first)) || n}</span>)
              : id === 'install' ? null
              : id === 'updates' ? (n > 0 && <span class="hot">{n}</span>)
              : <span class="n">{id === 'running' && n > 0 && <i class="dot running" />}{n > 0 || asked ? count(n) : ''}</span>}
          </button>
        )
      })}
      <span class="grow" />
      <button type="button" onClick={() => (settingsOpen.value = true)}><span>Settings</span></button>
      <button type="button" class="by" title={'Ximium by XIM, ' + site.slice(8)} aria-label="Ximium by XIM, open the website" onClick={() => openUrl(site)}><span>by</span><Xim height={9} /></button>
    </nav>
  )
}

// ---------------------------------------------------------------- filters

interface Tab {
  id: string
  label: string
  n?: string | number
}

/** One line of filters. What does not fit moves into a menu at the end. */
function Tabs({ list, on, set }: { list: Tab[]; on: string; set: (id: string) => void }) {
  const box = useRef<HTMLDivElement>(null)
  const [fit, setFit] = useState(list.length)
  const key = list.map((t) => t.label + t.n).join('|')
  useLayoutEffect(() => {
    const el = box.current!
    const see = () => {
      const kids = [...el.children] as HTMLElement[]
      const i = kids.findIndex((k) => k.offsetTop > kids[0].offsetTop + 4)
      setFit(i < 0 ? list.length : Math.max(1, i))
    }
    see()
    const o = new ResizeObserver(see)
    o.observe(el)
    return () => o.disconnect()
  }, [key])
  const rest = list.slice(fit)
  const hidden = rest.find((t) => t.id === on)
  return (
    <div class="tabs">
      <div class="fit" ref={box} role="tablist">
        {list.map((t, i) => (
          <button key={t.id} type="button" role="tab" aria-selected={t.id === on} class={t.id === on ? 'on' : ''} tabIndex={i < fit ? 0 : -1} onClick={() => set(t.id === on && i > 0 ? list[0].id : t.id)}>
            {t.label}{t.n !== undefined && <span>{t.n}</span>}
          </button>
        ))}
      </div>
      {rest.length > 0 && (
        <button type="button" class={'over' + (hidden ? ' on' : '')} onClick={(e) => openMenu(e, rest.map((t) => ({ label: t.label, count: t.n, on: t.id === on, run: () => set(t.id) })), true)}>
          {hidden ? hidden.label : `${rest.length} more`}<Glyph name="down" size={13} />
        </button>
      )}
    </div>
  )
}

export function Strip() {
  const v = view.value
  if (v === 'install') return <ShopStrip />
  if (v === 'activity') return <div class="strip"><p>Installs, updates and downloads since Ximium opened</p>{tasks.value.some((t) => t.ended) && <Link onClick={async () => { const l = await clearTasks(); if (l) tasks.value = l }}>Clear finished</Link>}</div>
  if (v === 'running') {
    const l = live.value
    const mem = [...Object.values(l.items), ...(l.others ?? [])].reduce((n, s) => n + s.mem, 0)
    return <div class="strip"><p>{counts.value.running ? `Tools and servers running now, using ${size(mem)} of memory` : 'Tools and servers running now'}</p></div>
  }
  const all = v === 'updates' ? counts.value.updates : counts.value[v]
  const tabs: Tab[] = [{ id: '', label: 'All', n: count(all) }, ...origins.value.map(([s, n]) => ({ id: s, label: sourceName(s), n: count(n) }))]
  const deps = hiddenDeps.value
  return (
    <div class="strip">
      {origins.value.length > 1 ? <Tabs list={tabs} on={from.value} set={(id) => (from.value = id)} /> : <p>{origins.value.length ? `All from ${sourceName(origins.value[0][0])}` : ''}</p>}
      {v === 'updates' ? (
        <div class="tail">
          <Link onClick={checkUpdates}>{updates.value.busy ? 'Looking…' : 'Check again'}</Link>
          {updateItems.value.some((i) => i.source !== 'pip') && <Button small kind="main" onClick={updateAll}>Update all</Button>}
        </div>
      ) : settings.value.showDeps && (v === 'all' || v === 'package') ? <div class="tail"><Link onClick={() => save({ showDeps: false })}>Hide dependencies</Link></div>
        : deps > 0 ? <div class="tail"><Link title="Packages that came along because something else needs them" onClick={() => save({ showDeps: true })}>{plural(deps, 'dependency', 'dependencies')} hidden</Link></div> : null}
    </div>
  )
}

function ShopStrip() {
  if (!words.value.length)
    return (
      <div class="strip">
        <Tabs list={[{ id: 'tools', label: 'Tools', n: facts.tools.filter((t) => t.install).length }, { id: 'models', label: 'Models', n: facts.models.length }]} on={shelf.value} set={(id) => (shelf.value = id as 'tools')} />
        <p class="tail">Search to find anything else</p>
      </div>
    )
  const online = shops().map((via) => ({ id: via as string, label: shopName(via), n: findings.value[via]?.busy ? '…' : (findings.value[via]?.hits.length ?? 0) }))
  return (
    <div class="strip">
      <Tabs list={[{ id: '', label: 'Everything' }, { id: 'tools', label: 'Tools', n: shopTools.value.length }, { id: 'models', label: 'Models', n: shopModels.value.length }, ...online]} on={found.value} set={(id) => (found.value = id as '')} />
    </div>
  )
}

/** Below the list of models: where Ximium looked for files on the drives. */
export function DriveLine() {
  const d = drives.value
  if (view.value !== 'model') return null
  const names = (d.list ?? []).filter((x) => x.fixed).map((x) => (onWindows() ? x.root.replace(/\\$/, '') : x.label || x.root)).join(' ')
  return (
    <div class="foot">
      {d.busy ? <><span class="busy">Looking through {names || 'your drives'} for model files…</span><Link onClick={stopDrives}>Stop</Link></>
        : <>
          <span>{d.at ? `Drives searched for model files ${ago(d.at)}, ${count(d.files)} files in ${ms(d.ms)}` : 'Your drives have not been searched for model files yet'}</span>
          <span class="tail">
            <Link onClick={() => scanDrives(false)}>{d.at ? 'Search again' : 'Search'}</Link>
            {onWindows() && <Link title="Reads the drive’s own index, like Everything does. Windows asks for permission." onClick={() => scanDrives(true)}>Faster, as administrator</Link>}
          </span>
        </>}
    </div>
  )
}

// ---------------------------------------------------------------- status

const slow = new Set(['files', 'docker'])

export function Status() {
  const c = counts.value
  const v = view.value
  const list = Object.values(sources.value)
  const waiting = rescanning.value || list.some((s) => s.old)
  const longest = Math.max(0, ...list.filter((s) => !slow.has(s.id)).map((s) => s.ms))
  const errs = list.filter((s) => s.err)
  const busy = busyTasks.value
  const now = busy.find((t) => t.state === 'running') ?? busy[0]
  const n = v === 'install' || v === 'activity' ? c.all : c[v]
  const hold = settings.value.holdGpu
  return (
    <footer class="status">
      <span>{words.value.length && v !== 'install' && v !== 'activity' ? `${plural(n, 'match', 'matches')}` : plural(n, 'item')}</span>
      <span class="dim">{waiting ? 'scanning…' : `${list.length} places checked in ${ms(longest)}`}</span>
      {errs.length > 0 && <button type="button" class="warn" title={errs.map((e) => `${e.label}: ${e.err}`).join('\n')} onClick={(e) => openMenu(e, errs.map((s) => ({ label: `${s.label}: ${s.err}`, off: true })))}>{plural(errs.length, 'place')} could not be read</button>}
      <span class="grow" />
      {now && <button type="button" class="now" onClick={() => go('activity')}><span class="hot">{taskTitle(now)}{percent(now) && ' · ' + percent(now)}</span>{busy.length > 1 && <span class="dim">and {busy.length - 1} more</span>}</button>}
      {!onMac() && <button type="button" class={'hold' + (hold ? ' on' : '')} role="switch" aria-checked={hold} onClick={toggleHold}
        title={hold ? 'What Ximium starts runs without the graphics card, and it loads no models. Click to allow the graphics card.' : 'What Ximium starts may use the graphics card. Click to keep it free for other work.'}>
        <i />GPU hold {hold ? 'on' : 'off'}
      </button>}
    </footer>
  )
}
