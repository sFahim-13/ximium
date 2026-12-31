// What can be done with each thing, and the questions asked before doing it.
import { call } from './api'
import { plural, size } from './format'
import {
  ask, byId, copiesOf, edge, facts, factOf, found, go, live, newName, pick, putTask, rescan, reveal, type Row, save, sentence, setQuery, settings, settingsOpen, shelf,
  sourceName, stateOf, taskFor, taskForTool, tell, updateItems, updateOf, view,
} from './store'
import { bin, here, onMac, onWindows, pc, System } from './system'
import type { Goes, Hit, Item, Method, Model, Other, Plan, Task, Tool, Via } from './types'

export interface Action {
  id: string
  label: string
  run: () => void
  danger?: boolean
  off?: string // why it cannot be used now
}

const say = (title: string) => (e: Error) => tell({ kind: 'error', title, text: e.message })

const failed: Record<string, string> = {
  start: 'did not start', stop: 'did not stop', restart: 'did not restart', launch: 'did not open', terminal: 'did not open in a terminal',
  reveal: 'could not be shown', web: 'has no website to open', config: 'has no settings folder yet', run: 'did not open', unload: 'was not unloaded',
  update: 'was not updated', uninstall: 'was not removed', delete: 'was not deleted', backup: 'was not backed up',
}

async function act(id: string, name: string, action: string, args: object = {}) {
  try {
    const t = await call<Task | null>('act', { id, action, ...args })
    if (t?.id && t.kind) putTask(t)
  } catch (e) {
    const why = (e as Error).message
    tell({ kind: 'error', title: `${name} ${failed[action] ?? 'did not work'}`, text: why, item: id })
  }
}

const space = () => (onWindows() ? 'Empty the bin to get the space back.' : 'Empty the Trash to get the space back.')
const gone: Record<string, () => string> = {
  windows: () => 'Its own uninstaller does the work and may ask questions. Files it saved elsewhere usually stay.',
  'python.org': () => 'Its own uninstaller does the work. Tools installed into this Python stop working.',
  'uv-python': () => 'What pip has put into it goes too. uv can download it again at any time.',
  store: () => 'Windows removes the app together with its data.',
  extension: () => 'The editor removes it. Open windows may need a restart to notice.',
  ollama: () => 'It can be downloaded again later.',
  lmstudio: () => `Its files go to the ${bin()}. ${space()}`,
  huggingface: () => `Its folder goes to the ${bin()}. ${space()}`,
  file: () => `It goes to the ${bin()}. ${space()}`,
  venv: () => `The folder goes to the ${bin()}. The project around it stays.`,
  container: () => 'The container is stopped and removed. Data in its volumes stays.',
  image: () => 'Docker downloads it again when something needs it.',
  app: () => 'It goes to the Trash. Its settings and the data it saved stay.',
  appstore: () => 'It goes to the Trash. The App Store can bring it back at any time.',
  appimage: () => 'The file goes to the Trash. Its settings and the data it saved stay.',
  snap: () => 'Snap keeps a copy of its data for about a month.',
}
/** Packages of the distribution: others may need them, and it updates them itself. */
const fromSystem = (i: Item) => i.source === 'apt' || i.source === 'rpm' || i.source === 'pacman'

async function remove(i: Item) {
  const del = i.can?.includes('delete')
  const lines: string[] = []
  let list: string[] | undefined
  if (fromSystem(i) || i.source === 'uv-python') {
    try {
      const g = await call<Goes>('goes', { id: i.id })
      if (g.stop) return tell({ kind: 'error', title: `${i.name} was not removed`, text: g.stop, item: i.id })
      if (g.also.length) {
        lines.push(`${plural(g.also.length, 'more package needs', 'more packages need')} it and ${g.also.length > 1 ? 'go' : 'goes'} too.`)
        list = g.also.length > 12 ? [...g.also.slice(0, 11), `and ${g.also.length - 11} others`] : g.also
      }
    } catch (e) {
      return say(`${i.name} was not removed`)(e as Error)
    }
  }
  if (stateOf(i.id)) lines.push('It is running and will be stopped first.')
  if (i.source === 'pip') lines.push(`pip removes it from ${factOf(i, 'Installed in') || 'its Python'}. Other packages there may need it.`)
  else lines.push(gone[i.source]?.() ?? `Its settings and the data it saved stay on this ${pc()}.`)
  if (fromSystem(i) || i.source === 'snap') lines.push('The system asks for your password.')
  const twins = copiesOf(i.id).length
  if (twins) lines.push(`${plural(twins, 'other copy', 'other copies')} of this model ${twins > 1 ? 'stay' : 'stays'} on the ${pc()}.`)
  if (del && i.size) lines.push(`Size: ${size(i.size)}.`)
  if (await ask({ title: `${del ? 'Delete' : 'Uninstall'} ${i.name}?`, text: lines.join(' '), list, ok: del ? 'Delete' : 'Uninstall', danger: true })) act(i.id, i.name, del ? 'delete' : 'uninstall')
}

export async function update(i: Item) {
  const text = fromSystem(i) ? (i.can?.includes('start') ? 'It is running. The system restarts it with the new version.' : 'It is running. The new version is there the next time you open it.')
    : 'It is running. It stops for the update' + (i.can?.includes('start') ? ' and starts again afterwards.' : ', and you can open it again afterwards.')
  if (stateOf(i.id) && !(await ask({ title: `Update ${i.name}?`, text, ok: 'Update' }))) return
  act(i.id, i.name, 'update')
}

export async function updateAll() {
  const list = updateItems.value.filter((i) => i.source !== 'pip' && !taskFor(i.id))
  if (!list.length) return
  const [system, rest] = [list.filter(fromSystem), list.filter((i) => !fromSystem(i))]
  const on = rest.filter((i) => stateOf(i.id))
  const text = 'They are updated one after another.' + (on.length ? ` ${on.map((i) => i.name).join(', ')} ${on.length === 1 ? 'is' : 'are'} running and will stop for the update.` : '')
    + (system.length ? ` The system asks for your password once, for ${system.length > 1 ? `its ${system.length} packages` : system[0].name}.` : '')
  if (!(await ask({ title: `Update ${plural(list.length, 'item')}?`, text, ok: 'Update all' }))) return
  if (system.length > 1) await begin(call<Task>('update.system', { ids: system.map((i) => i.id) }), 'The system packages were not updated')
  else rest.unshift(...system)
  for (const i of rest) await act(i.id, i.name, 'update')
}

async function stop(id: string, name: string, mine?: boolean) {
  if (!mine && !(await ask({ title: `Stop ${name}?`, text: 'It was not started by Ximium. Anything unsaved in it is lost.', ok: 'Stop' }))) return
  act(id, name, 'stop')
}

export const skip = (id: string, version: string) => call('updates.skip', { item: id, version }).catch(say('The version was not skipped'))
export const openUrl = (url: string) => call('open', { url }).catch(say('The page did not open'))
export const cancel = (t: Task) => call('task.cancel', { id: t.id }).catch(say('The task was not cancelled'))

export async function pickFolder() {
  try {
    return await call<string>('folder.pick')
  } catch (e) {
    say('The folder was not changed')(e as Error)
  }
}

/** Everything possible with an installed item, most likely first. */
export function actionsFor(i: Item): Action[] {
  const st = stateOf(i.id)
  const can = (a: string) => !!i.can?.includes(a)
  const out: Action[] = []
  const add = (id: string, label: string, run: () => void = () => void act(i.id, i.name, id), more: Partial<Action> = {}) => out.push({ id, label, run, ...more })

  if (st) {
    if (st.url && st.state === 'running') add('open', 'Open', () => openUrl(st.url!))
    else if (can('launch')) add('launch', 'Show')
    if (can('terminal') && !can('start')) add('terminal', 'Open in terminal')
    if (st.state !== 'stopping') add('stop', 'Stop', () => stop(i.id, i.name, st.mine || st.state === 'starting' || i.source === 'container' || i.source === 'wsl'))
    if (can('start') && st.state === 'running') add('restart', 'Restart')
    if (can('terminal') && can('start')) add('terminal', 'Open in terminal')
  } else {
    if (can('start')) add('start', 'Start')
    if (can('launch')) add('launch', 'Open')
    if (can('run')) {
      if (i.tags?.includes('embed') || /embed/i.test(i.name)) {
        // these turn text into numbers; there is nothing to chat with
      } else add('run', 'Chat in terminal', undefined, settings.value.holdGpu ? { off: 'GPU hold is on, so models stay unloaded.' } : {})
    }
    if (can('terminal')) add('terminal', 'Open in terminal')
  }
  const u = updateOf(i.id)
  const busy = taskFor(i.id)
  if (can('update') && !busy) {
    if (u) add('update', newName(i, u) ? `Update to ${u.latest}` : 'Update', () => update(i))
    else if (i.source === 'standalone' || i.source === 'scoop' || i.source === 'dotnet') add('update', 'Look for an update', () => update(i))
  }
  if (i.tool === 'n8n' && can('start')) add('backup', 'Back up workflows')
  if (can('reveal')) add('reveal', i.kind === 'model' || i.kind === 'program' || i.source === 'file' ? 'Show in folder' : 'Show files')
  if (can('config')) add('config', i.source === 'mcp' ? 'Show its settings file' : 'Settings folder')
  if (can('web')) add('web', i.source === 'huggingface' || i.source === 'lmstudio' ? 'Model page' : 'Website')
  if (can('settings')) add('settings', 'Uninstall in Windows Settings', undefined, { danger: true })
  if (can('uninstall') && !busy) add('uninstall', 'Uninstall', () => remove(i), { danger: true })
  if (can('delete') && !busy) add('delete', 'Delete', () => remove(i), { danger: true })
  return out
}

export function actionsForOther(o: Other): Action[] {
  const out: Action[] = []
  if (o.url) out.push({ id: 'open', label: 'Open', run: () => openUrl(o.url!) })
  if (o.state !== 'stopping') out.push({ id: 'stop', label: 'Stop', run: () => stop(o.id, o.name) })
  return out
}

/** What Enter and a double click do. */
export function primary(r: Row) {
  switch (r.t) {
    case 'item': {
      const a = actionsFor(r.item).find((a) => a.id !== 'stop' && !a.danger && a.id !== 'update')
      if (a?.off) tell({ kind: 'info', title: r.item.name + ' stays unloaded', text: a.off })
      else a?.run()
      break
    }
    case 'other': actionsForOther(r.other).find((a) => a.id === 'open')?.run(); break
    case 'tool': installAsk(r.tool); break
    case 'llm': go('install'); pick(r.id); break
    case 'hit': if (r.hit.via !== 'ollama') installHitAsk(r.hit); break
    case 'more': r.go(); break
  }
}

export const removeRow = (r: Row) => {
  if (r.t !== 'item' || taskFor(r.id)) return
  if (r.item.can?.includes('uninstall') || r.item.can?.includes('delete')) remove(r.item)
}

export function unload(name: string) {
  const id = 'ollama:' + name
  if (byId.value.has(id)) act(id, name, 'unload')
  else tell({ kind: 'error', title: name + ' was not unloaded', text: 'It is not in the list of models any more' })
}

// ---------------------------------------------------------------- installing

async function begin(job: Promise<Task>, title: string) {
  try {
    putTask(await job)
  } catch (e) {
    tell({ kind: 'error', title, text: (e as Error).message })
  }
}

/** One click: starts at once unless the install brings more than it seems. */
export async function install(t: Tool) {
  if (!t.install) return openUrl(t.home)
  if (taskForTool(t.id)) return
  let plan: Plan
  try {
    plan = await call<Plan>('plan', { tool: t.id })
  } catch (e) {
    return say(t.name + ' was not installed')(e as Error)
  }
  if (plan.stop) return tell({ kind: 'error', title: `${t.name} cannot be installed yet`, text: plan.stop })
  if (plan.ask && !(await ask({ title: `Install ${t.name}?`, text: 'It needs something else first. Ximium will:', list: plan.steps.map((s) => sentence(s)), ok: 'Install' }))) return
  begin(call<Task>('install', { tool: t.id }), t.name + ' was not installed')
}

async function installAsk(t: Tool) {
  const w = viaText(t)
  if (await ask({ title: `Install ${t.name}?`, text: t.install ? `${t.blurb} ${w}` : `${t.name} is installed from its own site.`, ok: t.install ? 'Install' : 'Open the site' })) install(t)
}

export function viaText(t: Tool): string {
  const m = t.install?.[0]
  if (!m) return ''
  const how: Record<Method['via'], string> = {
    winget: 'Installed with winget', npm: 'Installed with npm', uv: 'Installed with uv', docker: 'Runs in Docker', cask: 'Downloaded from its makers', github: 'Downloaded from GitHub',
    node: 'Downloaded from nodejs.org', python: 'Installed with uv', vscode: 'Downloaded from Microsoft', system: `Installed from the packages of ${here.distro || 'your system'}`,
    brew: 'Installed with Homebrew', clt: 'Comes with Apple’s Command Line Tools', script: 'Its own installer opens in a terminal',
  }
  return how[m.via] + (m.disk ? `, about ${size(m.disk * 1024 * 1024)} on disk.` : '.')
}

export const installHit = (h: Hit) => begin(call<Task>('install.package', { via: h.via, name: h.name }), h.title + ' was not installed')

async function installHitAsk(h: Hit) {
  if (await ask({ title: `Install ${h.title}?`, text: [h.blurb && sentence(h.blurb), h.by && `Published by ${h.by}.`].filter(Boolean).join(' '), ok: 'Install' })) installHit(h)
}

/** The graphics card, unless it is the kind that only borrows memory. */
export const card = () => facts.gpus.find((g) => g.vram >= 2 ** 30)

/** The largest that fits the graphics card, or that a processor can run at a bearable speed. */
export function best<T>(sizes: T[], bytes: (s: T) => number): T | undefined {
  const g = card()
  const room = g ? g.vram / 1.1 : Math.min(facts.ram / 2, 6 * 2 ** 30)
  return sizes.filter((s) => bytes(s) <= room).at(-1)
}
export const bestSize = (m: Model) => best(m.sizes, (s) => s.gb * 1e9) ?? m.sizes[0]

/** Where a model of this many bytes would run. It needs about a tenth more than its file. */
export function fitOf(bytes: number): 'gpu' | 'ram' | 'no' {
  const need = bytes * 1.1
  if ((card()?.vram ?? 0) >= need) return 'gpu'
  return !facts.ram || facts.ram * 0.75 >= need ? 'ram' : 'no'
}

export const hasOllama = () => [...byId.value.values()].some((i) => i.tool === 'ollama' && i.source !== 'image') || !!live.value.others?.some((o) => o.tool === 'ollama')

export async function pull(name: string, bytes = 0) {
  if (!hasOllama()) {
    const t = facts.tools.find((x) => x.id === 'ollama')
    if (t && (await ask({ title: 'Install Ollama first?', text: 'It downloads and runs these models.' + (onMac() ? '' : ' Ximium keeps it away from the graphics card while GPU hold is on.'), ok: 'Install Ollama' }))) install(t)
    return
  }
  if (bytes && fitOf(bytes) === 'no' && !(await ask({ title: `Download ${name}?`, text: `It needs about ${size(bytes * 1.1)} of memory, which is more than this ${pc()} can give it. It may not run at all.`, ok: 'Download anyway' }))) return
  begin(call<Task>('pull', { name }), name + ' was not downloaded')
}

export const runFix = (t: Task) => t.fix && begin(call<Task>(t.fix.method, t.fix.args), t.title + ' was not changed')

/** Repeats a task that did not work out. */
export function again(t: Task): (() => void) | undefined {
  const tool = facts.tools.find((x) => x.id === t.tool)
  const ids = t.items?.filter((id) => byId.value.has(id))
  if (ids?.length) return () => begin(call<Task>('update.system', { ids }), t.title + ' were not updated')
  const item = t.item ? byId.value.get(t.item) : undefined
  if (t.kind === 'install' && tool) return () => install(tool)
  if (t.kind === 'pull') return () => pull(t.title)
  if (item && (t.kind === 'update' || t.kind === 'uninstall' || t.kind === 'delete' || t.kind === 'backup')) return () => (t.kind === 'update' ? update(item) : t.kind === 'backup' ? act(item.id, item.name, 'backup') : remove(item))
}

// ---------------------------------------------------------------- the rest

export const checkUpdates = () => call('updates.check').catch(say('Could not look for updates'))
export const scanDrives = (admin: boolean) => call('drives.scan', { admin }).catch(say('The drives were not searched'))
export const stopDrives = () => call('drives.stop').catch(() => {})
export const clearTasks = () => call<Task[] | null>('task.clear').catch(() => null)

export function toggleHold() {
  const on = !settings.value.holdGpu
  save({ holdGpu: on })
  tell(on ? { kind: 'ok', title: 'GPU hold is on', text: 'What Ximium starts from now on runs without the graphics card' }
    : { kind: 'ok', title: 'GPU hold is off', text: 'What Ximium starts from now on may use the graphics card' })
}

export async function copy(text: string, what: string) {
  try {
    await navigator.clipboard.writeText(text)
    tell({ kind: 'ok', title: what + ' copied' })
  } catch {
    tell({ kind: 'error', title: 'Nothing was copied', text: System() + ' did not allow it' })
  }
}

export const shopFor = (what: 'tools' | 'models') => {
  shelf.value = what
  found.value = ''
  go('install')
}

export { edge, go, pick, rescan, reveal, setQuery, settingsOpen, sourceName, view }
export type { Via }
