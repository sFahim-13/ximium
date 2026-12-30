// Draws the app icon at every size Windows asks for. The mark is a switch
// seen as a "Y": one stem, a lever and a second contact.
// Usage: NODE_PATH=$(npm root -g) node build/icon/icon.mjs <out folder>
import { createRequire } from 'node:module'
import { writeFileSync, mkdirSync } from 'node:fs'
const { chromium } = createRequire(process.env.NODE_PATH + '/')('playwright')
const out = process.argv[2]
mkdirSync(out, { recursive: true })

// Drawn per size so that edges land on whole pixels where it matters.
const draw = (n) => {
  const small = n <= 24
  const pad = small ? 0 : n * 0.03125
  const box = n - pad * 2
  const r = box * (small ? 0.2 : 0.215)
  const w = { 16: 2.2, 20: 3, 24: 3.4, 28: 4 }[n] ?? n / 8 // an even width keeps the stem sharp
  const c = n / 2
  const top = pad + box * (small ? 0.2 : 0.225)
  const bottom = pad + box * (small ? 0.82 : 0.79)
  const mid = pad + box * 0.53
  const reach = box * (small ? 0.29 : 0.262)
  // the second contact stops short of the joint
  const stop = small ? 0.56 : 0.54
  const lx = c - reach, sx = lx + reach * stop, sy = top + (mid - top) * stop
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${n}" height="${n}" viewBox="0 0 ${n} ${n}">
  <defs><linearGradient id="g" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#ff6a1f"/><stop offset="1" stop-color="#f24600"/></linearGradient></defs>
  <rect x="${pad}" y="${pad}" width="${box}" height="${box}" rx="${r}" fill="url(#g)"/>
  <g fill="none" stroke="#fff" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round">
    <path d="M${c} ${bottom}V${mid}L${c + reach} ${top}"/>
    <path d="M${lx} ${top}L${sx} ${sy}"/>
  </g></svg>`
}

const b = await chromium.launch()
const p = await b.newPage()
for (const n of [16, 20, 24, 28, 32, 40, 48, 64, 96, 128, 256]) {
  await p.setViewportSize({ width: n, height: n })
  await p.setContent(`<style>html,body{margin:0;background:transparent}svg{display:block}</style>${draw(n)}`)
  await p.screenshot({ path: `${out}/${n}.png`, omitBackground: true })
}
writeFileSync(`${out}/icon.svg`, draw(256))
await b.close()
