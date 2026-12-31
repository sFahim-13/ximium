// Draws the app icon at every size Windows asks for. The mark is a switch
// seen as an "X": a warm lever lying across a dark line.
// Usage: NODE_PATH=$(npm root -g) node build/icon/icon.mjs
// Writes winres/icon*.png, build/ximium.ico and build/icon/ximium.svg.
import { createRequire } from 'node:module'
import { readFileSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
const { chromium } = createRequire(process.env.NODE_PATH + '/')('playwright')
const root = fileURLToPath(new URL('../../', import.meta.url))

// Drawn per size so that the tile's edge is a whole number of pixels wide and
// the cut beside the lever stays open.
const draw = (n) => {
  const small = n <= 24
  const pad = small ? 0 : n * 0.03125
  const box = n - pad * 2
  const edge = Math.max(1, Math.round(n / 64))
  const w = { 16: 2.6, 20: 3, 24: 3.5, 28: 4 }[n] ?? n / 8
  const cut = Math.max(small ? 0.9 : 1.2, n * 0.043)
  const c = n / 2, x = box * (small ? 0.255 : 0.2625), y = box * (small ? 0.265 : 0.275)
  const p = (v) => +v.toFixed(3)
  const lever = `M${p(c - x)} ${p(c - y)}L${p(c + x)} ${p(c + y)}`
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${n}" height="${n}" viewBox="0 0 ${n} ${n}">
  <mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="${n}" height="${n}"><rect width="${n}" height="${n}" fill="#fff"/><path d="${lever}" stroke="#000" stroke-width="${p(w + cut * 2)}"/></mask>
  <rect x="${p(pad + edge / 2)}" y="${p(pad + edge / 2)}" width="${p(box - edge)}" height="${p(box - edge)}" rx="${p(box * (small ? 0.2 : 0.215))}" fill="#fff" stroke="#c4c7cc" stroke-width="${edge}"/>
  <g fill="none" stroke-width="${p(w)}" stroke-linecap="round">
    <path d="M${p(c + x)} ${p(c - y)}L${p(c - x)} ${p(c + y)}" stroke="#17181a" mask="url(#m)"/>
    <path d="${lever}" stroke="#ff4f00"/>
  </g></svg>`
}

const b = await chromium.launch()
const p = await b.newPage()
const png = {}
for (const n of [16, 20, 24, 28, 32, 40, 48, 64, 96, 128, 256]) {
  await p.setViewportSize({ width: n, height: n })
  await p.setContent(`<style>html,body{margin:0;background:transparent}svg{display:block}</style>${draw(n)}`)
  png[n] = await p.screenshot({ path: `${root}winres/icon${n}.png`, omitBackground: true })
}
writeFileSync(`${root}build/icon/ximium.svg`, draw(256) + '\n')

// The setup program wants one .ico: plain pixels up to 64, a picture at 256.
const pixels = (n) => p.evaluate(async ([n, src]) => {
  const i = new Image()
  i.src = src
  await i.decode()
  const c = new OffscreenCanvas(n, n).getContext('2d')
  c.drawImage(i, 0, 0)
  return [...c.getImageData(0, 0, n, n).data]
}, [n, 'data:image/png;base64,' + png[n].toString('base64')])
const parts = []
for (const n of [16, 24, 32, 48, 64]) {
  const px = await pixels(n), mask = Math.ceil(n / 32) * 4 * n
  const d = Buffer.alloc(40 + n * n * 4 + mask)
  d.writeUInt32LE(40, 0); d.writeInt32LE(n, 4); d.writeInt32LE(n * 2, 8); d.writeUInt16LE(1, 12); d.writeUInt16LE(32, 14); d.writeUInt32LE(n * n * 4 + mask, 20)
  for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) {
    const f = (y * n + x) * 4, t = 40 + ((n - 1 - y) * n + x) * 4
    d[t] = px[f + 2]; d[t + 1] = px[f + 1]; d[t + 2] = px[f]; d[t + 3] = px[f + 3]
  }
  parts.push([n, d])
}
parts.push([256, readFileSync(`${root}winres/icon256.png`)])
const head = Buffer.alloc(6 + 16 * parts.length)
head.writeUInt16LE(1, 2); head.writeUInt16LE(parts.length, 4)
let at = head.length
parts.forEach(([n, d], i) => {
  const o = 6 + 16 * i
  head[o] = head[o + 1] = n % 256
  head.writeUInt16LE(1, o + 4); head.writeUInt16LE(32, o + 6); head.writeUInt32LE(d.length, o + 8); head.writeUInt32LE(at, o + 12)
  at += d.length
})
writeFileSync(`${root}build/ximium.ico`, Buffer.concat([head, ...parts.map(([, d]) => d)]))
await b.close()
