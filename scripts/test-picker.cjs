// Optional UI regression. Run with playwright-core on NODE_PATH and a recent
// Chrome for Testing (set CHROME_BIN to override Playwright's Chromium).
const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const os = require('node:os')
const { setTimeout: delay } = require('node:timers/promises')

const fixture = `<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<style>
  :root { color-scheme: light dark; font: 16px system-ui }
  body { margin: 48px 28px; height: 180vh }
  button, a, input { padding: 10px 14px; margin: 8px 0; font: inherit }
  button { background: #23613b; color: white; border-radius: 6px; border: none }
  #list { height: 65px; overflow-y: auto; width: 200px }
</style>
<h2>订单详情</h2><form><button id="save"><span>确认订单</span></button>
<a href="/leave?id=42#help">查看帮助</a><br><input type="password" value="SENSITIVE"></form>
<div id="edit" contenteditable><span>编辑草稿</span></div><div id="list"><p>名称</p><p>数量</p><p>备注</p></div>
<input id="query" name="q" type="search" placeholder="搜索" value="INITIAL" data-token="BACKEND">
<textarea id="notes">OLD NOTES</textarea><select id="city"><option>杭州</option><option selected>上海</option></select>
<section id="group" style="padding: 8px">配送说明<input value="UNSELECTED"><textarea>OTHER NOTES</textarea>
  <span contenteditable>OTHER EDITOR</span><span hidden>HIDDEN TEXT</span><strong>请核对</strong></section>
<input id="revealed" type="text" autocomplete="current-password" value="REVEALED">
<yt-formatted-string id="video" class="title" aria-label="视频标题" style="display:block">${'视频标题'.repeat(45)}结尾</yt-formatted-string>
<script>window.hits=0; document.addEventListener('click', () => window.hits++);
  document.querySelector('form').onsubmit = e => e.preventDefault()</script></html>`

async function until(fn, label) {
  const end = Date.now() + 4500
  do {
    const value = await fn()
    if (value) return value
    await delay(25)
  } while (Date.now() < end)
  throw new Error('Timed out waiting for ' + label)
}

// Chrome owns the toolbar popup. It is a separate target, not a Playwright tab.
async function popup(browser, tab, extension) {
  await browser.send('Extensions.triggerAction', { id: extension, targetId: tab })
  const target = await until(async () => (await browser.send('Target.getTargets')).targetInfos
    .find(t => t.url === `chrome-extension://${extension}/popup.html`), 'toolbar popup')
  const { sessionId } = await browser.send('Target.attachToTarget', { targetId: target.targetId })
  let seq = 0
  const cdp = async (method, params = {}) => {
    const id = ++seq
    return new Promise((resolve, reject) => {
      const event = 'Target.receivedMessageFromTarget'
      const timer = setTimeout(() => fail(new Error('No response for ' + method)), 3000)
      function dispose() { clearTimeout(timer); browser.off(event, receive) }
      function fail(err) { dispose(); reject(err) }
      function receive(data) {
        if (data.sessionId !== sessionId) return
        const answer = JSON.parse(data.message)
        if (answer.id !== id) return
        if (answer.error) return fail(new Error(answer.error.message))
        dispose()
        resolve(answer.result)
      }
      browser.on(event, receive)
      browser.send('Target.sendMessageToTarget', { sessionId, message: JSON.stringify({ id, method, params }) }).catch(fail)
    })
  }
  const read = async expression => (await cdp('Runtime.evaluate', { expression, returnByValue: true })).result.value
  await until(() => read('document.body?.dataset.paused && !document.querySelector("#control").disabled'), 'popup state')
  return { read, cdp, async press(selector) {
    const point = await read(`(() => { const r=document.querySelector('${selector}').getBoundingClientRect(); return {x:r.x+10, y:r.y+12} })()`)
    for (const type of ['mousePressed', 'mouseReleased']) {
      await cdp('Input.dispatchMouseEvent', { type, ...point, button: 'left', clickCount: 1 })
    }
  } }
}

async function verify(ctx) {
  const worker = ctx.serviceWorkers()[0] || await ctx.waitForEvent('serviceworker')
  const id = new URL(worker.url()).hostname
  const page = ctx.pages()[0]
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  await page.route('https://sample.test/**', route => route.fulfill({ contentType: 'text/html', body: fixture }))
  const url = 'https://sample.test/watch?v=abc123&t=42s&list=a%2Bb&list=b#chapter-2'
  await page.goto('https://sample.test/watch?v=previous')
  await page.locator('#query').fill('浏览器扩展')
  await page.locator('#notes').fill('第一行\n第二行')
  const browser = await ctx.browser().newBrowserCDPSession()
  const client = await ctx.newCDPSession(page)
  let contextId
  client.on('Runtime.executionContextCreated', ({ context }) => {
    if (context.origin === `chrome-extension://${id}`) contextId = context.id
  })
  await client.send('Runtime.enable')
  const tab = (await browser.send('Target.getTargets', { filter: [{ type: 'tab' }] })).targetInfos
    .find(t => t.url === page.url()).targetId
  async function isolated(expression) {
    const { result, exceptionDetails } = await client.send('Runtime.evaluate', { contextId, expression, returnByValue: true })
    if (exceptionDetails) throw new Error(exceptionDetails.exception.description)
    return result.value
  }
  const picker = expr => isolated(`chrome.dom.openOrClosedShadowRoot(browserctlPicker).${expr}`)
  const count = n => until(async () => await picker(`querySelector('.count').innerText`) === `已选 ${n} 项`, `selection count ${n}`)
  async function click(selector) {
    const pos = await isolated(`(() => { const scope = ${selector.startsWith('.') ? 'chrome.dom.openOrClosedShadowRoot(browserctlPicker)' : 'document'};
      const r = scope.querySelector('${selector}').getBoundingClientRect(); return [r.x+r.width/2,r.y+r.height/2] })()`)
    await page.mouse.click(...pos)
  }
  async function start(menu) {
    await until(() => menu.read('!document.querySelector("#pick").disabled'), 'enabled picker')
    await menu.press('#pick')
    await until(async () => contextId && await isolated('!!globalThis.browserctlPicker?.isConnected'), 'picker')
  }
  const closed = () => until(async () => await isolated('!globalThis.browserctlPicker'), 'picker closed')
  const menu = await popup(browser, tab, id)
  assert.equal(await menu.read('document.body.dataset.paused'), 'false')
  await menu.press('#control')
  await until(() => menu.read('document.body.dataset.paused === "true" && !document.querySelector("#control").disabled'), 'pause')
  assert.equal(await worker.evaluate(() => chrome.action.getBadgeText({})), 'OFF')
  await start(menu)
  assert.equal(await worker.evaluate(async () => (await chrome.storage.local.get('paused')).paused), true)
  // A real click on a page tab replaces both original nodes while browsing.
  // The captured input and full URL must survive, even with local control paused.
  await page.evaluate(() => {
    const mount = document.createElement('section')
    mount.id = 'courses'
    mount.innerHTML = '<button id="cart">选课购物车</button><input id="recent" value="最近操作"><button id="enrolled">已选课程</button>'
    document.body.prepend(mount)
    document.querySelector('#enrolled').onclick = () => {
      document.querySelector('#recent').value = '编辑后的值'
      mount.innerHTML = '<button id="new-tab">第三门课</button><button id="open-modal">查看详情</button><dialog><button id="details">课程详情</button></dialog>'
      document.querySelector('#open-modal').onclick = () => document.querySelector('dialog').showModal()
    }
  })
  const waitSaved = n => until(() => picker(`querySelector('.count').textContent === '已暂存 ${n} 项'`), 'saved ' + n)
  const fit = async (mode) => {
    for (const width of [320, 390, 768, 1280, 1440]) {
      await page.setViewportSize({ width, height: 720 })
      await page.emulateMedia({ colorScheme: width === 320 || width === 768 ? 'dark' : 'light' })
      assert.equal(await picker(`querySelector('.panel').scrollWidth > chrome.dom.openOrClosedShadowRoot(browserctlPicker).querySelector('.panel').clientWidth`), false, mode + width)
      assert.equal(await picker(`querySelector('.panel').getBoundingClientRect().bottom`), 704)
      if (process.env.PICKER_SCREENSHOTS) {
        await page.screenshot({ path: path.join(process.env.PICKER_SCREENSHOTS, mode + width + '.png'),
          clip: { x: Math.max(0, (width - 580) / 2), y: 530, width: Math.min(width, 580), height: 190 } })
      }
    }
    await page.setViewportSize({ width: 1280, height: 720 })
  }
  const current = page.url()
  await click('#cart')
  await click('#recent')
  await count(2)
  await fit('pick')
  await click('.stash')
  await waitSaved(2)
  await fit('browse')
  // Reopening the toolbar popup while stashed must switch the entry to "继续选择".
  const stashedPopup = await popup(browser, tab, id)
  assert.equal(await stashedPopup.read('document.querySelector("#pick span").textContent'), '继续选择')
  assert.match(await stashedPopup.read('document.querySelector("#tip").textContent'), /已暂存 2 项/)
  await stashedPopup.cdp('Runtime.evaluate', { expression: 'window.close()' })
  await click('#enrolled')
  await page.locator('#new-tab').waitFor({ timeout: 2500 })
  await click('#open-modal')
  await until(() => page.evaluate(() => !!document.querySelector('dialog:modal > div[popover]')), 'toolbar inside new modal')
  await click('.resume')
  await click('#details')
  await count(3)
  assert.equal(await picker(`querySelector('.number').textContent`), '3')
  await click('.undo')
  await count(2)
  await click('.stash')
  await page.keyboard.press('Escape')
  await until(() => page.evaluate(() => !document.querySelector('dialog:modal')), 'native escape while browsing')
  await waitSaved(2)
  await click('.resume')
  await click('#new-tab')
  await count(3)
  await fit('resume')
  await click('.copy')
  await closed()
  await ctx.grantPermissions(['clipboard-read'], { origin: 'https://sample.test' })
  const stored = await page.evaluate(() => navigator.clipboard.readText())
  const frozen = JSON.parse(stored.slice(stored.indexOf('\n')))
  assert.equal(frozen.url, current)
  assert.deepEqual(frozen.elements.map(el => el.text), ['选课购物车', '最近操作', '第三门课'])
  assert.equal(frozen.elements[1].selector, '#recent')
  assert.ok(frozen.elements[0].width > 0 && frozen.elements[0].color)
  await ctx.clearPermissions()
  // Also verify undoing a stashed item and the two-step clear confirmation flow.
  await start(await popup(browser, tab, id))
  await click('#new-tab')
  await count(1)
  await click('.stash')
  await waitSaved(1)
  await click('.clear')
  await until(() => picker(`querySelector('.clear').textContent === '确认清空'`), 'clear confirm prompt')
  await click('.cancel')
  await waitSaved(1)
  await click('.resume')
  await count(1)
  await click('.undo')
  await until(() => picker(`querySelector('.count').innerText === '点选网页元素'`), 'empty selection after stashed undo')
  await click('#new-tab')
  await count(1)
  await click('.stash')
  await waitSaved(1)
  await click('.clear')
  await until(() => picker(`querySelector('.clear').textContent === '确认清空'`), 'clear confirm prompt 2')
  await click('.clear')
  await closed()
  assert.match(await isolated(`chrome.dom.openOrClosedShadowRoot(browserctlNotice).textContent`), /已清空暂存/)
  await page.evaluate(() => { document.querySelector('#courses').remove(); window.hits = 0 })
  await start(await popup(browser, tab, id))
  const list = await page.locator('#list').boundingBox()
  await page.mouse.move(list.x + 8, list.y + 8)
  await page.mouse.wheel(0, 35)
  await until(() => page.evaluate(() => document.querySelector('#list').scrollTop > 0), 'nested scroll')
  await click('#save span')
  await click('a')
  await count(2)
  await click('a')
  await count(1)
  await click('a')
  await count(2)
  // The real worker must let us recover to copying when local control is paused.
  await click('.roam')
  await until(() => picker(`querySelector('.retry').checkVisibility()`), 'disconnected worker')
  assert.match(await picker(`querySelector('.detail').innerText`), /未连接|暂停/)
  await click('.back')
  await count(2)
  await click('.undo')
  await count(1)
  await click('input')
  await click('#edit span')
  await click('#query')
  await click('#notes')
  await click('#city')
  await click('#revealed')
  // A single-page player can change videos without reloading the document.
  await page.evaluate(next => history.replaceState(null, '', next), url)
  await click('#video')
  // Click the container's padding, without selecting the fields inside it.
  const group = await page.locator('#group').boundingBox()
  await page.mouse.click(group.x + 3, group.y + 3)
  await count(9)
  assert.equal(await page.evaluate(() => window.hits), 0)
  assert.equal(await page.evaluate(() => document.hasFocus()), true)
  await click('.move')
  assert.equal(await picker(`querySelector('.panel').getBoundingClientRect().top`), 16)
  await click('.copy')
  await closed()
  // Only read the private headless clipboard after the real user-gesture write.
  await ctx.grantPermissions(['clipboard-read'], { origin: 'https://sample.test' })
  const text = await page.evaluate(() => navigator.clipboard.readText())
  const data = JSON.parse(text.slice(text.indexOf('\n')))
  assert.equal(data.url, url)
  assert.doesNotMatch(text, /SENSITIVE|REVEALED|UNSELECTED|OTHER NOTES|OTHER EDITOR|HIDDEN TEXT|BACKEND|INITIAL|OLD NOTES/)
  const [button, password, edit, query, notes, city, revealed, video, container] = data.elements
  assert.equal(button.selector, '#save')
  assert.equal(button.text, '确认订单')
  assert.equal(password.text, '')
  assert.equal(revealed.text, '')
  assert.equal(edit.text, '编辑草稿')
  assert.equal(query.text, '浏览器扩展')
  assert.equal(query.attributes.name, 'q')
  assert.equal(notes.text, '第一行\n第二行')
  assert.equal(city.text, '上海')
  assert.equal(video.text, '视频标题'.repeat(45) + '结尾')
  assert.equal(video.attributes['aria-label'], '视频标题')
  assert.equal(video.attributes.class, 'title')
  assert.equal(video.fontSize, '16px')
  assert.match(container.text, /配送说明.*请核对/s)
  assert.equal(await page.evaluate(items => items.every(i => document.querySelector(i.selector)?.localName === i.tag), data.elements), true)
  await click('#save')
  assert.equal(await page.evaluate(() => window.hits), 1)
  const again = await popup(browser, tab, id)
  assert.equal(await again.read('document.body.dataset.paused'), 'true')
  await again.press('#control')
  await until(() => again.read('document.body.dataset.paused === "false" && !document.querySelector("#control").disabled'), 'resume')
  assert.equal(await worker.evaluate(() => chrome.action.getBadgeText({})), '')
  await start(again)
  await click('a')
  await count(1)
  // The read-only permission override now denies writes.
  await click('.copy')
  await until(() => picker(`querySelector('textarea').value.includes('查看帮助')`), 'manual copy fallback')
  const fallback = await picker(`querySelector('textarea').value`)
  assert.equal(JSON.parse(fallback.slice(fallback.indexOf('\n'))).elements[0].attributes.href, '/leave?id=42#help')
  await click('.cancel')
  await closed()
  assert.equal(await page.evaluate(() => window.hits), 1)
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), text)
  await page.evaluate(() => {
    const modal = document.createElement('dialog')
    modal.innerHTML = '<button id="confirm">支付订单</button>'
    document.body.appendChild(modal)
    modal.showModal()
  })
  await start(await popup(browser, tab, id))
  await click('#confirm')
  await count(1)
  assert.equal(await page.evaluate(() => window.hits), 1)
  await click('.cancel')
  await closed()
  await click('#confirm')
  assert.equal(await page.evaluate(() => window.hits), 2)
  await page.evaluate(() => document.querySelector('dialog').close())

  // Stub only the two replies in this disposable extension's isolated world.
  // Keep the real popup, trusted pointer/keyboard input, UI and element snapshots.
  await start(await popup(browser, tab, id))
  await isolated(`globalThis.calls = []; globalThis.replies = [];
    const original = chrome.runtime.sendMessage.bind(chrome.runtime)
    chrome.runtime.sendMessage = message => message.type.startsWith('pick.') ? original(message) :
      new Promise(resolve => { calls.push(message); replies.push(resolve) })`)
  const reply = value => isolated(`replies.shift()(${JSON.stringify(value)})`)
  const overflow = (selector, axis) => isolated(`(() => {
    const el = chrome.dom.openOrClosedShadowRoot(browserctlPicker).querySelector('${selector}')
    return el.scroll${axis} > el.client${axis}
  })()`)
  const target = { id: '10000000-0000-4000-8000-000000000001', label: '订单 · <草稿>' }
  const targets = [target, { ...target, id: '20000000-0000-4000-8000-000000000002', label: '另一会话'.repeat(40) }]
  assert.equal(await picker(`querySelector('.roam').disabled`), true)
  await click('#save span')
  await click('#query')
  await count(2)
  await picker(`querySelector('.roam').click()`)
  assert.deepEqual(await isolated('calls'), [])
  await click('.roam')
  assert.deepEqual(await isolated('calls'), [{ type: 'roam.targets' }])
  await page.keyboard.press('Escape')
  await reply({ targets })
  assert.equal(await picker(`querySelector('.drafts').hidden`), true)
  assert.equal(await picker(`activeElement.matches('.roam')`), true)
  await count(2)
  await click('.roam')
  await reply({ targets: [] })
  assert.match(await picker(`querySelector('.drafts').innerText`), /未连接/)
  await click('.retry')
  await reply({ error: '会话暂不可用' })
  assert.match(await picker(`querySelector('.drafts').innerText`), /会话暂不可用/)
  await page.setViewportSize({ width: 320, height: 520 })
  await page.emulateMedia({ colorScheme: 'dark' })
  await click('.retry')
  await reply({ targets })
  assert.equal(await picker(`querySelector('.target').textContent`), target.label)
  assert.equal(await picker(`querySelector('.target').childElementCount`), 0)
  assert.equal(await overflow('.panel', 'Width'), false)
  assert.equal(await overflow('.targets', 'Height'), true)
  await page.emulateMedia({ colorScheme: 'light' })
  await picker(`querySelector('.target').click()`)
  assert.equal(await isolated('calls.every(request => request.type === "roam.targets")'), true)
  await click('.target')
  const message = { type: 'roam.send', target: target.id, payload: { url, elements: [button, query] } }
  assert.deepEqual(await isolated('calls.at(-1)'), message)
  await until(() => picker(`querySelector('.copy').disabled`), 'sending')
  assert.match(await picker(`querySelector('.drafts').innerText`), /正在写入/)
  await page.keyboard.press('Escape')
  await click('.copy')
  await reply({ ok: false, error: '写入失败，请复制后粘贴' })
  await until(async () => !await picker(`querySelector('.copy').disabled`), 'copy after failed delivery')
  assert.match(await picker(`querySelector('.drafts').innerText`), /写入失败/)
  assert.equal(await isolated('calls.filter(request => request.type === "roam.send").length'), 1)
  await click('.back')
  await count(2)
  await click('.roam')
  await reply({ targets: [target] })
  await click('.target')
  await reply({ ok: true })
  await closed()
  assert.match(await isolated(`chrome.dom.openOrClosedShadowRoot(browserctlNotice).textContent`), /已将 2 项写入 Pi 草稿/)
  assert.equal(await page.evaluate(() => window.hits), 2)
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), text)

  await page.setViewportSize({ width: 1280, height: 720 })
  await start(await popup(browser, tab, id))
  await click('#query')
  await click('#save')
  await count(2)
  await click('.roam')
  await reply({ targets: [target] })
  await page.evaluate(() => history.replaceState(null, '', '/changed'))
  await click('.target')
  assert.match(await picker(`querySelector('.notice').innerText`), /网址已变化/)
  assert.equal(await isolated('calls.at(-1).type'), 'roam.targets')
  await click('.roam')
  await reply({ targets: [target] })
  await page.evaluate(() => {
    const el = document.querySelector('#save')
    el.replaceWith(el.cloneNode(true))
  })
  await click('.target')
  await count(1)
  assert.equal(await isolated('calls.at(-1).type'), 'roam.targets')
  await page.evaluate(() => { document.querySelector('#query').value = '汉'.repeat(33000) })
  await click('.roam')
  await reply({ targets: [target] })
  await click('.target')
  assert.match(await picker(`querySelector('.drafts').innerText`), /96 KiB/)
  assert.equal(await isolated('calls.at(-1).type'), 'roam.targets')
  await click('.copy')
  await until(() => picker(`querySelector('textarea').value.includes('汉'.repeat(33000))`), 'full oversized manual copy')
  await click('.cancel')
  await closed()
  assert.deepEqual(errors, [])
}

async function main() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'browserctl-test-'))
  try {
    const extension = path.join(dir, 'extension')
    fs.cpSync(path.join(__dirname, '../extension'), extension, { recursive: true })
    // A new extension id prevents contact with the user's registered native host.
    const manifest = JSON.parse(fs.readFileSync(path.join(extension, 'manifest.json')))
    delete manifest.key
    fs.writeFileSync(path.join(extension, 'manifest.json'), JSON.stringify(manifest))
    const ctx = await chromium.launchPersistentContext(path.join(dir, 'profile'), {
      channel: 'chromium', headless: true, executablePath: process.env.CHROME_BIN,
      args: ['--enable-unsafe-extension-debugging', `--disable-extensions-except=${extension}`, `--load-extension=${extension}`],
    })
    try { await verify(ctx) } finally { await ctx.close() }
  } finally { fs.rmSync(dir, { recursive: true, force: true }) }
}
main().then(() => console.log('Picker tests passed'), e => { console.error(e); process.exitCode = 1 })
