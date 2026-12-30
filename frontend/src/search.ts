// Finding things as you type. Everything is prepared once per scan, so a key
// press only has to look through ready-made lower-case text.
import type { Item, Model, Tool } from './types'

export interface Entry {
  item: Item
  name: string // lower case
  tight: string // the name without spaces and punctuation: "lmstudio"
  rest: string // everything else worth finding
  prose: string // what it says about itself, and where it lies
}

export const tighten = (s: string) => s.replace(/[^\p{L}\p{N}]+/gu, '')

export function entry(item: Item, label: string): Entry {
  const name = item.name.toLowerCase()
  const facts = item.facts?.map((f) => f[1]).join(' ') ?? ''
  return {
    item,
    name,
    tight: tighten(name),
    rest: [item.version, item.tags, item.publisher, label, item.source, item.kind, facts].join(' ').toLowerCase(),
    prose: [item.blurb, item.path].join(' ').toLowerCase(),
  }
}

export const split = (q: string) => q.toLowerCase().split(/\s+/).filter(Boolean)

/** How well a text matches one word: 0 best, -1 not at all. */
function at(name: string, tight: string, word: string): number {
  const i = name.indexOf(word)
  if (i === 0) return name.length === word.length ? 0 : 1
  if (i > 0) {
    for (let k = i; k >= 0; k = name.indexOf(word, k + 1)) if (!/[\p{L}\p{N}]/u.test(name[k - 1])) return 2
    return 4
  }
  const t = tighten(word)
  if (t.length > 1) {
    const j = tight.indexOf(t)
    if (j >= 0) return j === 0 ? 3 : 5
  }
  return -1
}

/** 0 is an exact hit; higher is worse; -1 means it does not match. */
export function score(e: Entry, words: string[]): number {
  let sum = 0
  for (const w of words) {
    const s = at(e.name, e.tight, w)
    if (s >= 0) sum += s
    else if (e.rest.includes(w)) sum += 20
    else if (e.prose.includes(w)) sum += 60
    else return -1
  }
  return sum
}

/** Whether every word is somewhere in the name itself. */
export const inName = (e: Entry, words: string[]) => words.every((w) => at(e.name, e.tight, w) >= 0)

export function scoreTool(t: Tool, words: string[]): number {
  let sum = 0
  const name = t.name.toLowerCase()
  const tight = tighten(name)
  const rest = [t.id, t.words, t.install?.[0]?.pkg].join(' ').toLowerCase()
  const prose = t.blurb.toLowerCase()
  for (const w of words) {
    const s = at(name, tight, w)
    if (s >= 0) sum += s
    else if (rest.includes(w)) sum += 12
    else if (prose.includes(w)) sum += 36
    else return -1
  }
  return sum
}

export function scoreModel(m: Model, words: string[]): number {
  let sum = 0
  const name = (m.title + ' ' + m.name).toLowerCase()
  const tight = tighten(name)
  const rest = [m.by, m.blurb, m.use, 'model llm', m.can?.join(' '), m.sizes.map((s) => m.name + ':' + s.tag).join(' ')].join(' ').toLowerCase()
  for (const w of words) {
    const s = at(name, tight, w)
    if (s >= 0) sum += s
    else if (rest.includes(w)) sum += 12
    else return -1
  }
  return sum
}

/** The parts of a name to show in bold. */
export function marks(name: string, words: string[]): [number, number][] {
  const low = name.toLowerCase()
  if (low.length !== name.length) return []
  const out: [number, number][] = []
  for (const w of words) {
    const i = low.indexOf(w)
    if (i >= 0) out.push([i, i + w.length])
  }
  out.sort((a, b) => a[0] - b[0])
  const joined: [number, number][] = []
  for (const m of out) {
    const last = joined.at(-1)
    if (last && m[0] <= last[1]) last[1] = Math.max(last[1], m[1])
    else joined.push(m)
  }
  return joined
}
