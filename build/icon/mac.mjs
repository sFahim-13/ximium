// Draws the icon for Macs, which sits in Apple's grid with air around it, and
// the picture behind the icons in the disk image.
// Usage: NODE_PATH=$(npm root -g) node build/icon/mac.mjs
// Writes build/mac/ximium.icns, build/mac/back.png and build/mac/back@2x.png.
import { createRequire } from 'node:module'
import { writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
const { chromium } = createRequire(process.env.NODE_PATH + '/')('playwright')
const out = fileURLToPath(new URL('../mac/', import.meta.url))

const icon = (n) => {
  // 824 of 1024 is the tile; the smallest sizes get a little more of it.
  const box = n <= 16 ? 14 : n <= 32 ? 27 : n * 824 / 1024, pad = (n - box) / 2, c = n / 2
  const x = box * 0.262, y = box * 0.274, w = box * (n <= 32 ? 0.155 : 0.133), cut = box * 0.046, edge = Math.max(n <= 32 ? 0.75 : 1, n / 256)
  const lever = `M${c - x} ${c - y}L${c + x} ${c + y}`
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${n}" height="${n}" viewBox="0 0 ${n} ${n}">
  <defs><linearGradient id="g" x2="0" y2="1"><stop stop-color="#fff"/><stop offset="1" stop-color="#eeeff1"/></linearGradient>
  <mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="${n}" height="${n}"><rect width="${n}" height="${n}" fill="#fff"/><path d="${lever}" stroke="#000" stroke-width="${w + cut * 2}"/></mask>
  <filter id="s" x="-20%" y="-20%" width="140%" height="150%"><feDropShadow dx="0" dy="${n / 100}" stdDeviation="${n / 100}" flood-opacity="0.3"/></filter></defs>
  <rect x="${pad}" y="${pad}" width="${box}" height="${box}" rx="${box * 0.225}" fill="url(#g)" ${n > 32 ? 'filter="url(#s)"' : ''}/>
  <rect x="${pad + edge / 2}" y="${pad + edge / 2}" width="${box - edge}" height="${box - edge}" rx="${box * 0.225 - edge / 2}" fill="none" stroke="#000" stroke-opacity="0.14" stroke-width="${edge}"/>
  <g fill="none" stroke-width="${w}" stroke-linecap="round"><path d="M${c + x} ${c - y}L${c - x} ${c + y}" stroke="#17181a" mask="url(#m)"/><path d="${lever}" stroke="#ff4f00"/></g></svg>`
}

// Two places for icons, an arrow between them, and what to do on the first start.
const back = `<style>*{margin:0}body{width:640px;height:420px;background:#fbfbfa;font:14px/20px Inter,system-ui;color:#3f4248;text-align:center;position:relative}
  p{position:absolute;left:0;right:0}b{color:#111214;font-weight:600}</style>
  <svg width="640" height="420" style="position:absolute;left:0;top:0" fill="none"><path d="M282 178h70M334 160l19 18-19 18" stroke="#ff4f00" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/><path d="M0 306.5h640" stroke="#e3e4e7"/></svg>
  <p style="top:40px;font-size:17px;line-height:24px"><b>Drag Ximium into Applications</b></p>
  <p style="top:325px">If your Mac does not open it the first time, allow it once in<br><b>System Settings › Privacy &amp; Security › Open Anyway</b></p>
  <p style="top:383px;color:#686c73;font-size:12px">Made by XIM · ximworks.com/ximium</p>`

// Macs read the two smallest sizes only as runs of single colours: first all of
// the opacity, then red, green and blue. As a PNG they come out scrambled.
const runs = (rgba) => {
  const out = [Buffer.from('ARGB')]
  for (const channel of [3, 0, 1, 2]) {
    const v = rgba.filter((_, i) => i % 4 === channel)
    const same = (i) => { let n = 1; while (n < 130 && v[i + n] === v[i]) n++; return n }
    for (let i = 0; i < v.length;) {
      let n = same(i)
      if (n >= 3) { out.push(Buffer.from([n + 125, v[i]])); i += n; continue }
      for (n = 1; n < 128 && i + n < v.length && same(i + n) < 3;) n++
      out.push(Buffer.from([n - 1, ...v.slice(i, i + n)])); i += n
    }
  }
  return Buffer.concat(out)
}

const b = await chromium.launch()
const kinds = { 16: ['ic04'], 32: ['ic05', 'ic11'], 64: ['ic12'], 128: ['ic07'], 256: ['ic08', 'ic13'], 512: ['ic09', 'ic14'], 1024: ['ic10'] }
const parts = []
const p = await b.newPage()
for (const [n, names] of Object.entries(kinds)) {
  await p.setViewportSize({ width: +n, height: +n })
  await p.setContent(`<style>html,body{margin:0;background:transparent}svg{display:block}</style>${icon(+n)}`)
  const png = await p.screenshot({ omitBackground: true, path: process.env.SHOW && `${process.env.SHOW}/mac${n}.png` })
  for (const k of names) {
    const data = k === 'ic04' || k === 'ic05' ? runs(await p.evaluate(async (src) => {
      const i = new Image(); i.src = src; await i.decode()
      const g = new OffscreenCanvas(i.width, i.height).getContext('2d'); g.drawImage(i, 0, 0)
      return [...g.getImageData(0, 0, i.width, i.height).data]
    }, 'data:image/png;base64,' + png.toString('base64'))) : png
    const head = Buffer.alloc(8)
    head.write(k, 0, 'ascii'); head.writeUInt32BE(data.length + 8, 4)
    parts.push(head, data)
  }
}
const body = Buffer.concat(parts), head = Buffer.alloc(8)
head.write('icns', 0, 'ascii'); head.writeUInt32BE(body.length + 8, 4)
writeFileSync(out + 'ximium.icns', Buffer.concat([head, body]))
for (const [scale, name] of [[1, 'back.png'], [2, 'back@2x.png']]) {
  const q = await b.newPage({ viewport: { width: 640, height: 420 }, deviceScaleFactor: scale })
  await q.setContent(back)
  await q.screenshot({ path: out + name })
}
await b.close()
