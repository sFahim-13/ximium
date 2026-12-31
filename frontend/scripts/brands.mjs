// Builds src/brands.ts from two open icon packs, keeping only what Ximium shows.
// usage: node scripts/brands.mjs <lobehub icons folder> <simple-icons folder>
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const [lobe, simple] = process.argv.slice(2)
const names = JSON.parse(readFileSync(join(simple, 'data/simple-icons.json'), 'utf8'))
const hexOf = Object.fromEntries(names.map((n) => [n.slug, n.hex]))

// brand -> icon in the lobehub pack; "+" asks for the coloured one
const fromLobe = {
  n8n: '+n8n', ollama: 'ollama', lmstudio: 'lmstudio', openwebui: 'openwebui', menlo: '+menlo', cherrystudio: '+cherrystudio',
  unsloth: '+unsloth', claude: '+claude', claudecode: '+claudecode', codex: '+codex', openai: 'openai', geminicli: '+geminicli',
  githubcopilot: 'githubcopilot', opencode: 'opencode', qwen: '+qwen', kimi: '+kimi', goose: 'goose', cline: 'cline', kilocode: 'kilocode',
  amp: '+amp', pi: 'pi', mistral: '+mistral', cursor: 'cursor', devin: '+devin', antigravity: '+antigravity', kiro: '+kiro',
  trae: '+trae', comfyui: '+comfyui', crewai: '+crewai', huggingface: '+huggingface', mcp: 'mcp', openclaw: '+openclaw',
  deepseek: '+deepseek', nvidia: '+nvidia', llava: '+llava', gemma: '+gemma',
  alibaba: '+alibaba', ibm: 'ibm', zai: 'zai', cohere: '+cohere', aya: '+aya', chatglm: '+chatglm', zhipu: '+zhipu', minimax: '+minimax',
  hunyuan: '+hunyuan', lightricks: 'lightricks', flux: 'flux', stability: '+stability', internlm: '+internlm', liquid: 'liquid',
  ai2: '+ai2', baai: 'baai', rwkv: '+rwkv', lg: '+lg', tii: '+tii', xiaomimimo: 'xiaomimimo', meta: '+meta', microsoft: '+microsoft',
  yi: '+yi', upstage: '+upstage', grok: 'grok', ideogram: 'ideogram', nousresearch: 'nousresearch',
}
// brand -> icon in simple-icons, tinted with the brand's own colour unless that is close to black or white
const fromSimple = {
  nodered: 'nodered', langflow: 'langflow', ffmpeg: 'ffmpeg', jupyter: 'jupyter', qdrant: 'qdrant', postgresql: 'postgresql', redis: 'redis',
  nodedotjs: 'nodedotjs', python: 'python', uv: 'uv', git: 'git', docker: 'docker', github: 'github', bun: 'bun', pnpm: 'pnpm',
  zedindustries: 'zedindustries', npm: 'npm', yarn: 'yarn', pypi: 'pypi', conda: 'anaconda', rust: 'rust', go: 'go',
  dotnet: 'dotnet', openjdk: 'openjdk', cplusplus: 'cplusplus', android: 'android', podman: 'podman', anaconda: 'anaconda', choco: 'chocolatey', linux: 'linux', ubuntu: 'ubuntu', debian: 'debian', deno: 'deno', homebrew: 'homebrew', flatpak: 'flatpak', snap: 'snapcraft',
}

const out = {}
const dark = (hex) => {
  const [r, g, b] = [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16))
  const l = 0.299 * r + 0.587 * g + 0.114 * b
  return l < 40 || l > 215
}
function tidy(svg) {
  const box = /viewBox="([^"]+)"/.exec(svg)?.[1] ?? '0 0 24 24'
  const fill = /<svg[^>]*\sfill="([^"]+)"/.exec(svg)?.[1]
  const rule = /<svg[^>]*\sfill-rule="([^"]+)"/.exec(svg)?.[1]
  let body = svg.replace(/^[\s\S]*?<svg[^>]*>/, '').replace(/<\/svg>\s*$/, '').replace(/<title>[\s\S]*?<\/title>/, '')
  body = body.replace(/><\/(path|stop|circle|rect|ellipse|polygon|use)>/g, '/>').replace(/\n/g, '')
  const attrs = (fill && fill !== 'none' ? ` fill="${fill}"` : '') + (rule ? ` fill-rule="${rule}"` : '')
  return { box, body, attrs: attrs || ' fill="currentColor"' }
}
for (const [brand, spec] of Object.entries(fromLobe)) {
  const colour = spec.startsWith('+')
  const file = join(lobe, spec.replace('+', '') + (colour ? '-color' : '') + '.svg')
  if (!existsSync(file)) { console.log('missing', file); continue }
  const { box, body, attrs } = tidy(readFileSync(file, 'utf8'))
  const mono = !/fill="(?!none|currentColor|evenodd)|url\(#/.test(attrs + body)
  out[brand] = [mono ? 'm' : 'c', box, `<g${attrs}>${body}</g>`]
}
for (const [brand, slug] of Object.entries(fromSimple)) {
  const file = join(simple, 'icons', slug + '.svg')
  if (!existsSync(file)) { console.log('missing', file); continue }
  const { box, body } = tidy(readFileSync(file, 'utf8'))
  const hex = hexOf[slug]
  if (!hex) console.log('no colour for', slug)
  const mono = !hex || dark(hex)
  out[brand] = [mono ? 'm' : 'c', box, `<g fill="${mono ? 'currentColor' : '#' + hex}">${body}</g>`]
}
const lines = Object.entries(out).sort(([a], [b]) => (a < b ? -1 : 1)).map(([k, v]) => `  ${/^[a-z]\w*$/.test(k) ? k : `'${k}'`}: ${JSON.stringify(v)},`)
writeFileSync('src/brands.ts', `// Made by scripts/brands.mjs from lobehub/lobe-icons (MIT) and simple-icons (CC0).
// c: coloured artwork, m: one colour. currentColor stands for the colour of the text around it.
export const brands: Record<string, ['c' | 'm', string, string]> = {\n${lines.join('\n')}\n}\n`)
console.log(Object.keys(out).length, 'icons', Math.round(readFileSync('src/brands.ts').length / 1024) + ' KB', 'mono:', Object.entries(out).filter(([, v]) => v[0] === 'm').map(([k]) => k).join(' '))
