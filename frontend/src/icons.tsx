// Pictures: the real icon of a program when Windows has one, the mark of the
// product otherwise, and a quiet sign of where it came from for the rest.
import { useState } from 'preact/hooks'
import { iconUrl } from './api'
import { brands } from './brands'
import { dark } from './theme'
import type { Item } from './types'

const cache = new Map<string, string>()

function brandUri(name: string): string | undefined {
  const b = brands[name]
  if (!b) return
  const ink = dark.value ? '#ececee' : '#111214'
  const key = name + ink
  let u = cache.get(key)
  if (!u) {
    u = 'data:image/svg+xml,' + encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="${b[1]}">${b[2].replaceAll('currentColor', ink)}</svg>`)
    cache.set(key, u)
  }
  return u
}

const lines: Record<string, string> = {
  search: 'M11.3 11.3L14 14M12.5 7.25a5.25 5.25 0 1 1-10.5 0 5.25 5.25 0 0 1 10.5 0z',
  refresh: 'M13.2 8a5.2 5.2 0 1 1-1.6-3.75M13.4 2v2.9h-2.9',
  close: 'M4 4l8 8M12 4l-8 8',
  check: 'M3 8.4l3.2 3.2L13 4.8',
  down: 'M4.5 6.3L8 9.8l3.5-3.5',
  right: 'M6.3 4.5L9.8 8l-3.5 3.5',
  copy: 'M5.5 5.5h7v7h-7zM10.5 5.5v-2h-7v7h2',
  out: 'M9 3h4v4M13 3L7.5 8.5M11.5 9.5v3h-8v-8h3',
  layers: 'M8 2.2l5.8 2.9L8 8 2.2 5.1zM2.2 8L8 10.9 13.8 8M2.2 10.9L8 13.8l5.8-2.9',
  box: 'M8 1.9l5.4 3v6.2L8 14.1l-5.4-3V4.9zM2.7 5L8 7.9 13.3 5M8 7.9V14',
  window: 'M2.2 3.2h11.6v9.6H2.2zM2.2 5.9h11.6',
  folder: 'M1.9 4.2h4.3l1.3 1.5h6.6v7H1.9z',
  puzzle: 'M3 5.5h2.6a1.7 1.7 0 1 1 3.3 0h2.6v2.9a1.7 1.7 0 1 1 0 3.2V14H3z',
  prompt: 'M3 4.5L6.5 8 3 11.5M8 11.7h5.2',
}

export function Glyph({ name, size = 16 }: { name: string; size?: number }) {
  return (
    <svg class="glyph" width={size} height={size} viewBox="0 0 16 16" aria-hidden="true">
      <path d={lines[name]} />
    </svg>
  )
}

// Where things without a picture of their own came from.
const origin: Record<string, string> = {
  npm: 'npm', pnpm: 'pnpm', bun: 'bun', yarn: 'yarn', volta: 'nodedotjs', uv: 'uv', pipx: 'python', pip: 'python', conda: 'conda', ollama: 'ollama',
  lmstudio: 'lmstudio', huggingface: 'huggingface', venv: 'python', mcp: 'mcp', cargo: 'rust', rustup: 'rust', go: 'go', choco: 'choco', dotnet: 'dotnet',
  wsl: 'linux', 'python.org': 'python', 'uv-python': 'python', pyenv: 'python', nvm: 'nodedotjs', fnm: 'nodedotjs', container: 'docker', image: 'docker',
  brew: 'homebrew', cask: 'homebrew', flatpak: 'flatpak', snap: 'snap', mise: 'nodedotjs', asdf: 'nodedotjs',
}
const drawn: Record<string, string> = { windows: 'window', store: 'window', file: 'layers', folder: 'folder', extension: 'puzzle', standalone: 'prompt', scoop: 'box', app: 'window', appstore: 'window', appimage: 'window', ximium: 'prompt', clt: 'prompt' }

export function SourceIcon({ source, size = 18 }: { source: string; size?: number }) {
  const u = origin[source] && brandUri(origin[source])
  if (u) return <img class="ico quiet" src={u} width={size} height={size} alt="" draggable={false} />
  return <span class="ico quiet" style={`width:${size}px;height:${size}px`}><Glyph name={drawn[source] ?? 'box'} size={size} /></span>
}

export function BrandIcon({ brand, name, size = 18 }: { brand?: string; name: string; size?: number }) {
  const u = brand && brandUri(brand)
  if (u) return <img class="ico" src={u} width={size} height={size} alt="" draggable={false} />
  return (
    <span class="ico letter" style={`width:${size}px;height:${size}px;font-size:${Math.round(size * 0.58)}px`} aria-hidden="true">
      {(name.match(/[\p{L}\p{N}]/u)?.[0] ?? '?').toUpperCase()}
    </span>
  )
}

const bad = new Set<string>() // programs whose icon could not be read

export function ItemIcon({ item, size = 18 }: { item: Item; size?: number }) {
  const [, again] = useState(0)
  if (item.icon && !bad.has(item.id))
    return <img class="ico" src={iconUrl(item.id)} width={size} height={size} alt="" draggable={false} onError={() => { bad.add(item.id); again((n) => n + 1) }} />
  if ((item.brand && brands[item.brand]) || item.tool) return <BrandIcon brand={item.brand} name={item.name} size={size} />
  return <SourceIcon source={item.source} size={size} />
}
