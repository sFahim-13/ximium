// Uses the whole window against the made-up PC, the way a person would.
//   go run ./cmd/devserver -root <empty folder> -pace 0.3
//   NODE_PATH=$(npm root -g) node frontend/test/window.mjs
import { createRequire } from 'node:module'
const { chromium } = createRequire(process.env.NODE_PATH + '/')('playwright')

const b = await chromium.launch()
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
await until(async () => (await text('.row.head:has-text("Skipped")')) !== '', 'a skipped version moves below')
await p.click('.row.item:has-text("pm2") button')
await until(async () => !(await p.$('.row.head:has-text("Skipped")')), 'and comes back')
await rail('Programs')
await p.click('.row.item:has-text("VLC")')
await key('Delete')
ok((await text('.dialog h2')).startsWith('Uninstall VLC'), 'Delete asks before uninstalling')
await key('Escape')
ok(!(await p.$('.dialog')) && (await names()).includes('VLC media player'), 'Escape keeps it')
await key('Delete', 'Enter')
await toast('VLC media player is gone')
ok(!(await names()).includes('VLC media player'), 'the row is gone')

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

ok(errs.length === 0, 'no errors in the console', errs)
await b.close()
console.log(bad ? `${bad} failed` : 'all passed')
process.exit(bad ? 1 : 0)
