// Numbers, sizes and times, written the way file managers write them.

import { signal } from '@preact/signals'

const KB = 1024
// Linux can also give "C", which is no language at all.
const lang = (() => {
  try {
    return Intl.getCanonicalLocales(navigator.language)[0] ?? 'en'
  } catch {
    return 'en'
  }
})()

export function size(n?: number): string {
  if (!n || n < 0) return ''
  if (n < KB) return n + ' B'
  if (n < KB * KB) return Math.round(n / KB) + ' KB'
  if (n < KB ** 3) {
    const v = n / KB ** 2
    return (v < 10 ? trim(v, 1) : Math.round(v)) + ' MB'
  }
  if (n < KB ** 4) return trim(n / KB ** 3, n < 100 * KB ** 3 ? 1 : 0) + ' GB'
  return trim(n / KB ** 4, 2) + ' TB'
}

const trim = (v: number, d: number) => v.toFixed(d).replace(/\.0+$/, '')

export const count = (n: number) => n.toLocaleString('en')

export function short(n: number): string {
  if (n < 1000) return String(n)
  if (n < 1e6) return trim(n / 1e3, n < 1e4 ? 1 : 0) + 'k'
  return trim(n / 1e6, n < 1e7 ? 1 : 0) + 'M'
}

export const plural = (n: number, one: string, many = one + 's') => `${count(n)} ${n === 1 ? one : many}`

const thisYear = new Intl.DateTimeFormat(lang, { day: 'numeric', month: 'short' })
const otherYear = new Intl.DateTimeFormat(lang, { day: 'numeric', month: 'short', year: 'numeric' })
const time = new Intl.DateTimeFormat(lang, { hour: 'numeric', minute: '2-digit' })

/** A day, from seconds: "Today", "Yesterday", "3 Mar" or "3 Mar 2025". */
export function day(sec?: number): string {
  if (!sec) return ''
  const d = new Date(sec * 1000)
  const now = new Date()
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  if (d.getTime() >= start && d.getTime() < start + 864e5) return 'Today'
  if (d.getTime() >= start - 864e5 && d.getTime() < start) return 'Yesterday'
  return (d.getFullYear() === now.getFullYear() ? thisYear : otherYear).format(d)
}

/** A day with its time, for tooltips. */
export const exactly = (sec?: number) => (sec ? `${otherYear.format(sec * 1000)}, ${time.format(sec * 1000)}` : '')

/** How long something has been going, from milliseconds. */
export function span(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return s + ' s'
  const m = Math.floor(s / 60)
  if (m < 60) return m + ' min'
  const h = Math.floor(m / 60)
  if (h < 24) return m % 60 ? `${h} h ${m % 60} min` : h + ' h'
  const d = Math.floor(h / 24)
  return h % 24 ? `${d} d ${h % 24} h` : d + ' d'
}

// Moves on now and then, so that "2 minutes ago" does not stand still.
const clock = signal(0)
setInterval(() => document.visibilityState === 'visible' && clock.value++, 20_000)

/** How long ago, from seconds. */
export function ago(sec: number): string {
  void clock.value
  const s = Date.now() / 1000 - sec
  if (s < 60) return 'just now'
  if (s < 3600) return plural(Math.floor(s / 60), 'minute') + ' ago'
  if (s < 86400) return plural(Math.floor(s / 3600), 'hour') + ' ago'
  if (s < 86400 * 14) return plural(Math.floor(s / 86400), 'day') + ' ago'
  return 'on ' + day(sec)
}

export const cpu = (v: number) => (v >= 10 ? Math.round(v) : v < 0.05 ? 0 : trim(v, 1)) + '%'

export const ms = (v: number) => (v < 1 ? 'under 1 ms' : v < 1000 ? Math.round(v) + ' ms' : trim(v / 1000, 1) + ' s')

/** 1.10 comes after 1.9. */
export function compareVersions(a = '', b = ''): number {
  const x = a.split(/[.\-+_]/)
  const y = b.split(/[.\-+_]/)
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const p = Number.parseInt(x[i] ?? '', 10)
    const q = Number.parseInt(y[i] ?? '', 10)
    if (Number.isNaN(p) !== Number.isNaN(q)) return Number.isNaN(p) ? -1 : 1
    const d = Number.isNaN(p) ? collate(x[i] ?? '', y[i] ?? '') : p - q
    if (d) return d
  }
  return 0
}

export const collate = new Intl.Collator('en', { numeric: true, sensitivity: 'base' }).compare
