// Uses the whole window against the made-up PC, the way a person would.
//   go run ./cmd/devserver -root <empty folder> -pace 0.3
//   NODE_PATH=$(npm root -g) node frontend/test/window.mjs
import { createRequire } from 'node:module'
const { chromium } = createRequire(process.env.NODE_PATH + '/')('playwright')

const b = await chromium.launch({ ignoreDefaultArgs: ['--hide-scrollbars'] }) // the real window has them, and they take room
const p = await (await b.newContext({ viewport: { width: 1240, height: 748 } })).newPage()
p.setDefaultTimeout(5000)
const errs = []
let bad = 0
p.on('pageerror', (e) => errs.push(e.message))
p.on('console', (m) => m.type() === 'error' && !/404|500/.test(m.text()) && errs.push(m.text()))
const ok = (yes, what, got) => { if (!yes) bad++; console.log((yes ? 'ok    ' : 'FAIL  ') + what + (yes ? '' : ': ' + JSON.stringify(got))) }
const same = (got, want, what) => ok(JSON.stringify(got) === JSON.stringify(want), what, got)
const text = (sel) => p.locator(sel).first().innerText().catch(() => '')
const names = () => p.$$eval('.row.item .name .n', (l) => l.map((e) => e.textContent))
const key = (...k) => k.reduce((a, x) => a.then(() => p.keyboard.press(x)), Promise.resolve())
const rail = (n) => p.click(`.rail button:has-text("${n}")`)
const on = () => text('.row.on .n')
const until = async (f, what, ms = 15000) => {
  const end = Date.now() + ms
  let v
  while (Date.now() < end) { if ((v = await f())) return ok(true, what); await p.waitForTimeout(60) }
  ok(false, what, v ?? 'timed out')
}
const toast = (t) => until(async () => (await p.$$eval('.toast', (l) => l.map((e) => e.innerText).join('|'))).includes(t), 'says: ' + t)

await p.goto(process.argv[2] ?? 'http://127.0.0.1:7420/')
await p.waitForSelector('.row')

// Search
ok(await p.evaluate(() => document.activeElement.matches('.search input')), 'the search box has the focus')
await p.keyboard.type('lmstudio')
same((await names())[0], 'LM Studio', '“lmstudio” finds LM Studio first')
same(await on(), 'LM Studio', 'the best match is chosen')
await key('Escape')
same(await p.inputValue('.search input'), '', 'Escape clears the search')
ok((await text('.panel h2')) === 'This PC', 'the panel is back to this PC')
await p.keyboard.type('numpy')
ok((await names()).includes('numpy'), 'a hidden dependency is found by its name')
await key('Escape')
await p.keyboard.type('node 24')
same(await names(), ['Node.js'], 'two words narrow it down')
await key('Escape')
await p.keyboard.type('zzzzqq')
ok((await text('.row.more')).includes('zzzzqq'), 'no match offers to look online')
await key('Escape')
await p.keyboard.type('n8n')
same([(await names())[0], (await names()).includes('Node.js')], ['n8n', false], '“n8n” finds n8n and not what it runs on')
await key('Escape')
await rail('Programs')
await p.keyboard.type('redist')
ok((await text('.row.on')).includes('2 matches elsewhere on this PC'), 'a section without a match points to the others', await text('.row.on'))
ok((await text('.panel')).includes('updates available'), 'the panel still counts all updates', await text('.panel'))
await key('Enter')
same(await p.$$eval('.row.item .end', (l) => l.map((e) => e.textContent.trim())), ['(x64)', '(x86)'], 'the end of a long name stays in sight')
await key('Escape')
await rail('All')
await p.keyboard.type('office')
ok((await text('.panel')).includes('Uninstall in Windows Settings'), 'Office is removed in the Windows settings', await text('.panel'))
await key('Escape')
await p.click('.panel h2')
await p.keyboard.type('fire')
same(await p.inputValue('.search input'), 'fire', 'typing anywhere lands in the search box')
await key('Escape')

// Moving about
await key('ArrowDown', 'ArrowDown', 'ArrowDown')
same(await on(), (await names())[2], 'the arrow keys choose rows')
await key('End')
const last = await on()
ok(await p.locator('.row.on').isVisible() && (await p.locator('.row.on').boundingBox()).y < 720, 'End brings the last row into sight', last)
await key('PageUp', 'PageUp', 'Home')
same(await on(), (await names())[0], 'Home goes back to the first row')
await key('Escape')
await p.click('.cols button:has-text("Size")')
const sizes = await p.$$eval('.row.item', (l) => l.sort((a, b) => +a.ariaRowIndex - +b.ariaRowIndex).slice(0, 3).map((e) => e.querySelectorAll('.cell')[2].textContent))
same(sizes[0], '135 GB', 'a click on Size puts the largest first')
await p.click('.cols button:has-text("Name")')
await p.click('.tabs button:has-text("npm")')
ok((await p.$$eval('.row.item .cell:nth-of-type(3)', (l) => l.map((e) => e.textContent))).every((t) => t === 'npm'), 'a filter leaves one source')
await p.click('.tabs button:has-text("All")')
await key('Control+3')
same(await text('.rail .on'), await text('.rail button:nth-child(3)'), 'Ctrl+3 opens the third section')

// Services
await p.keyboard.type('n8n')
await key('Enter')
await until(async () => (await text('.panel .state')).startsWith('Running on 5678'), 'Enter starts n8n')
ok((await text('.panel .state')).includes('no graphics card'), 'n8n runs without the graphics card')
ok((await text('.console')).includes('n8n ready'), 'its log shows', await text('.console'))
await p.click('.panel button:has-text("Stop")')
await until(async () => !(await p.$('.panel .state')), 'Stop stops it')
await key('Escape')

// Installing
await rail('Install')
await p.click('.row.tool:has-text("Node-RED") button:has-text("Install")')
await toast('Node-RED is installed')
ok((await text('.row.tool:has-text("Node-RED")')).includes('Installed'), 'the row says Installed')
await p.keyboard.type('crush')
await key('Enter')
ok((await text('.dialog h2')) === 'Install Crush?', 'Enter on something new asks first', await text('.dialog h2'))
await key('Enter')
await toast('Crush is installed')
await key('Escape')
await p.click('.tabs button:has-text("Models")')
await p.click('.row.llm:has-text("Phi-4 mini") button')
await toast('phi4-mini:3.8b is downloaded')
await p.click('.row.llm:has-text("Gemma 4")')
ok((await text('.entry.tall:has-text("e4b")')).includes('On this PC'), 'a model that is here is marked')
ok((await p.locator('.entry .best').count()) === 1, 'one size is the best match')

// Updating and removing
await rail('Updates')
const before = Number(await text('.rail .on .hot'))
await p.click('.row.item:has-text("Gemini CLI") button')
await toast('Gemini CLI is up to date')
await until(async () => Number(await text('.rail .on .hot')) === before - 1, 'the number of updates goes down')
await p.click('.row.item:has-text("pm2")')
await p.click('.panel button:has-text("Skip")')
// Only rows in sight are drawn, and how many updates there are above depends on the day
const toEnd = () => p.$eval('.list', (e) => e.scrollTo(0, e.scrollHeight)).then(() => p.waitForTimeout(100))
await until(async () => { await toEnd(); return (await text('.row.head:has-text("Skipped")')) !== '' }, 'a skipped version moves below')
await p.click('.row.item:has-text("pm2") button')
await until(async () => { await toEnd(); return !(await p.$('.row.head:has-text("Skipped")')) }, 'and comes back')
await rail('Programs')
await p.click('.row.item:has-text("VLC")')
await key('Delete')
ok((await text('.dialog h2')).startsWith('Uninstall VLC'), 'Delete asks before uninstalling')
await key('Escape')
ok(!(await p.$('.dialog')) && (await names()).includes('VLC media player'), 'Escape keeps it')
await key('Delete', 'Enter')
await toast('VLC media player is gone')
ok(!(await names()).includes('VLC media player'), 'the row is gone')

// Models that are on the PC more than once
await rail('Models')
await p.click('.tabs button:has-text("Copies")')
same((await names()).sort(), ['Kokoro-82M-ONNX', 'gpt-oss-20b-Q4_K_M', 'gpt-oss-20b-Q4_K_M', 'kokoro-v1'], 'copies are found, also under another name')
ok((await text('.row.text')).startsWith('Extra copies take 11.9 GB.'), 'and what they take', await text('.row.text'))
await p.click('.row.item:has-text("kokoro-v1")')
await p.click('.panel .entry.place')
same(await on(), 'Kokoro-82M-ONNX', 'a click goes to the other copy')
await key('Delete')
ok((await text('.dialog')).includes('1 other copy of this model stays on the PC.'), 'the question says what stays', await text('.dialog'))
await key('Enter')
await toast('Kokoro-82M-ONNX is deleted')
await until(async () => (await text('.tabs .on')).replace(/\s/g, '') === 'Copies2', 'the pair is no longer listed')
await p.click('.row.item >> nth=0')
await key('Delete', 'Enter')
await toast('gpt-oss-20b-Q4_K_M is deleted')
await until(async () => (await text('.tabs .on')).startsWith('All'), 'the filter lets go when no copies are left')

// Something that fails
await rail('Install')
await p.keyboard.type('Broken.App')
await p.waitForTimeout(100)
await key('Escape')
await rail('Services')
await p.click('.row.item:has-text("OpenClaw") button:has-text("Start")')
await toast('OpenClaw stopped right after starting')
await rail('Activity')
await p.click('.row.task:has-text("Node-RED")')
await until(async () => (await text('.console')).includes('npm-cli.js'), 'a task keeps its output')
await p.click('text=Clear finished')
await until(async () => (await text('.empty strong')) === 'Nothing has run yet', 'finished tasks can be cleared')

// Settings
await p.keyboard.press('Control+,')
await p.click('.dialog button:has-text("Dark")')
same(await p.evaluate(() => document.documentElement.dataset.theme), 'dark', 'the dark theme applies at once')
await p.click('.dialog [aria-label="Show dependencies"]')
await key('Escape')
await rail('Packages')
ok(!(await p.$('.dialog')), 'Escape closes the settings')
await until(async () => (await text('.strip')).includes('Hide dependencies'), 'dependencies are shown')
await p.click('.hold')
await until(async () => (await text('.hold')) === 'GPU hold off', 'GPU hold can be turned off')
await p.reload()
await p.waitForSelector('.row')
same([await p.evaluate(() => document.documentElement.dataset.theme), await text('.hold')], ['dark', 'GPU hold off'], 'settings survive a restart')
await p.click('.hold')

// Menus
await p.click('.row.item >> nth=2', { button: 'right' })
await key('ArrowDown', 'ArrowDown', 'Escape')
ok(!(await p.$('.menu')), 'Escape closes the menu')
ok((await p.locator('.row.on').count()) === 1, 'a right click chooses the row')

// Leave nothing running
await key('Escape')
await rail('Running')
while (await p.locator('.row button:has-text("Stop")').count()) {
  await p.click('.row button:has-text("Stop")')
  if (await p.$('.dialog')) await key('Enter')
  await p.waitForTimeout(300)
}
await until(async () => (await text('.empty strong')) === 'Nothing is running', 'everything can be stopped')

// Long names in deep folders, with the paths of a real PC
const q = await b.newPage({ viewport: { width: 1226, height: 743 } })
q.on('pageerror', (e) => errs.push(e.message))
const deep = 'C:\\Users\\dev\\Documents\\Work\\2026-12-14\\c-users-dev-documents', film = 'X:\\My Projects\\Film Studio'
const align = '\\models\\align\\models--acme--Wav2Vec2-large-xlsr-hindi'
const files = [
  ['Wav2Vec2-large-xlsr-hindi', deep + '\\outputs\\Voice\\data' + align], ['Wav2Vec2-large-xlsr-hindi', deep + '\\work\\sandbox' + align],
  ['Wav2Vec2-large-xlsr-hindi', film + '\\data' + align], ['Wav2Vec2-large-xlsr-hindi', film + ' - Second Version\\data' + align],
  ['Whisper-Hindi2Hinglish-Apex', film + '\\models\\Whisper-Hindi2Hinglish-Apex.pt'], ['Whisper-Hindi2Hinglish-Apex', film + ' - Second Version\\models\\Whisper-Hindi2Hinglish-Apex.pt'],
  ['Mistral-7B-Instruct-v0.3-AWQ', film + '\\engines\\llm\\Mistral-7B-Instruct-v0.3-AWQ\\model.safetensors'], ['tiny', 'X:\\tiny.gguf'],
  ['sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8', film + '\\models\\sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8\\encoder.onnx'],
  ...Array.from({ length: 20 }, (_, n) => ['small-' + n, `C:\\Models\\small-${n}.gguf`]), // so many that the list scrolls
].map(([name, path]) => ({ id: path, kind: 'model', source: 'file', name, path, size: name.startsWith('small') ? 1e6 : 1e9, facts: [['Parameters', '315M'], ['Quantisation', 'F32']], can: ['reveal', 'delete'] }))
await q.addInitScript(() => { window.EventSource = class {} })
await q.route('**/rpc/boot', async (r) => {
  const a = await (await r.fetch()).json()
  a.sources = [{ id: 'files', label: 'Files on your drives', ms: 9, at: 1, items: files }]
  a.copies = [files.slice(0, 4), files.slice(4, 6)].map((l) => l.map((i) => i.id))
  await r.fulfill({ json: a })
})
await q.goto(process.argv[2] ?? 'http://127.0.0.1:7420/')
await q.click('.rail button:has-text("Models")')
/** The folder of every row as a person sees it; '' where there is no room for one. */
const folders = () => q.$$eval('.row.item', (l) => l.map((r) => {
  const box = r.querySelector('.dir')?.getBoundingClientRect()
  if (!box?.width) return ''
  return [...r.querySelectorAll('.dir > span')].filter((e) => { const x = e.getBoundingClientRect(); return x.top > box.top - 5 && x.top < box.top + 5 })
    .map((e) => (box.width < 60 ? 'too narrow: ' : '') + (e.scrollWidth > e.clientWidth && getComputedStyle(e).textOverflow !== 'ellipsis' ? 'cut: ' : '') + e.textContent).join('')
}))
for (const width of [1226, 1040, 860]) {
  await q.setViewportSize({ width, height: 743 })
  await q.click('.tabs button:has-text("All"), .tabs .more:has-text("Copies")')
  const all = await folders()
  ok(!all.some((f) => /too narrow|cut/.test(f)), `folders have room or are left out in a window ${width} wide`, all)
  if (width === 1226) {
    const names = await q.$$eval('.row.item .n', (l) => l.map((e) => e.textContent))
    ok(all[names.indexOf('Mistral-7B-Instruct-v0.3-AWQ')].endsWith('\\engines\\llm'), 'a folder that only repeats the name is left out', all)
    same(await q.$$eval('.row.item .n .cut', (l) => l.filter((e) => e.scrollWidth > e.clientWidth).map((e) => e.parentElement.textContent)), [], 'every name can be read in full')
    const own = all.filter((_, i) => /^(Wav2Vec2|Whisper)/.test(names[i]))
    ok(own.length === 6 && own.every(Boolean) && new Set(own).size === 6, 'and copies say which is which among all models too', own)
    await q.click('.row.item:has-text("Wav2Vec2")')
    const [act, others] = await q.evaluate(() => [document.querySelector('.panel .rest'), document.querySelector('.panel .place')].map((e) => e.getBoundingClientRect().bottom))
    ok(act < others && act < 700, 'what can be done with a copy comes before the other places', [act, others])
    await q.keyboard.press('Escape') // a narrow window has no room for the panel and the folders
  }
  await q.click('.tabs button:has-text("Copies")')
  const four = (await folders()).slice(0, 4)
  ok(new Set(four).size === 4 && four[1].endsWith('\\work\\sandbox') && four[3].endsWith('\\Film Studio - Second Version\\data'), 'and those of copies are different', four)
}
same(await q.$$eval('.row.item .cell:last-child', (l) => l.map((e) => e.textContent)), ['Drive C:', 'Drive C:', 'Drive X:', 'Drive X:', 'Drive X:', 'Drive X:'], 'files say which drive they are on')

ok(errs.length === 0, 'no errors in the console', errs)
await b.close()
console.log(bad ? `${bad} failed` : 'all passed')
process.exit(bad ? 1 : 0)
