// node --test scripts/test-roam.mjs. No browser, installation or user profile.
import assert from 'node:assert/strict'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const client = crypto.randomUUID(), other = crypto.randomUUID()
const target = { id: client, label: '草稿 A' }, second = { id: other, label: '草稿 B' }
const url = 'https://example.test/watch?v=x&x=2&x=3#details'
const tab = { id: 18, url, windowId: 7, incognito: false }
const sender = { id: 'test', url, tab, frameId: 0, documentId: crypto.randomUUID(), documentLifecycle: 'active' }
const element = { tag: 'button', selector: '#save', text: '保存', attributes: { title: '保存' }, width: 112, height: 30 }
const payload = { url, elements: [element] }
const empty = { deliveries: [] }

function event() {
  const handlers = []
  return { addListener(fn) { handlers.push(fn) }, emit(...args) { return handlers.map(fn => fn(...args)) } }
}

// Exercise worker.js through the same two listeners as the native host and picker.
async function worker(t, session) {
  if (!session) t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: 1000 })
  session ??= { browser: 'b' }
  const effects = [], pending = new Map()
  const port = { onMessage: event(), onDisconnect: event(), disconnect() {}, postMessage(msg) {
    if (msg.type !== 'hello') pending.get(msg.id)(msg)
  } }
  const api = globalThis.chrome = {
    runtime: { id: sender.id, onMessage: event(), onStartup: event(), onInstalled: event(), connectNative: () => port,
      getURL: s => 'chrome-extension://test/' + s, getManifest: () => ({ version: 'test', action: {} }) },
    storage: { local: { get: async () => ({ profile: 'p' }), set: async () => {} }, session: {
      async get(key) { return key in session ? { [key]: structuredClone(session[key]) } : {} },
      async set(values) { Object.assign(session, structuredClone(values)) },
      async remove(key) { delete session[key] },
    } },
    action: { setBadgeText() {}, setTitle() {} }, alarms: { get: () => true, onAlarm: event() },
    extension: { isAllowedFileSchemeAccess: () => false }, downloads: { onCreated: event() }, debugger: { onDetach: event(), onEvent: event() },
    tabs: { onCreated: event(), onRemoved: event(), get: async () => tab, query: async () => [tab],
      async update(id, options) { effects.push(['tab', id, options]); return tab } },
    windows: { async update(id, options) { effects.push(['window', id, options]) } },
    scripting: { async executeScript({ target, func, args }) {
      effects.push(['inject', target])
      const window = {}; window.top = window
      const node = { checkVisibility: () => true, scrollIntoView: () => effects.push('scroll'), animate: () => effects.push('highlight') }
      const document = { querySelectorAll: s => s === '#save' ? [node] : [] }
      const result = await runInNewContext(`(${func})(...args)`, { args, document, window, location: { href: url } })
      return [{ documentId: sender.documentId, frameId: 0, result }]
    } },
  }
  t.after(() => {
    if (globalThis.chrome === api) { port.onDisconnect.emit(); delete globalThis.chrome }
  })
  await import('../extension/worker.js?' + crypto.randomUUID())
  await new Promise(resolve => setImmediate(resolve))
  function native(request) {
    return new Promise(resolve => {
      const id = crypto.randomUUID()
      pending.set(id, reply => { pending.delete(id); resolve(reply) })
      port.onMessage.emit({ id, request: { op: 'roam', client, ...request } })
    })
  }
  async function call(request) {
    const result = await native(request)
    assert.equal(result.ok, true, result.error?.message)
    return result.data
  }
  function content(message, from = sender) {
    return new Promise(resolve => assert.deepEqual(api.runtime.onMessage.emit(message, from, resolve), [true]))
  }
  const sync = (targets = [target], id = client, groups) => call({ action: 'sync', client: id, targets, groups })
  const pick = (action, revision, payload, from) => content({ type: 'pick.' + action, revision, payload }, from)
  const post = (revision, payload, from) => content({ type: 'roam.send', target: client, revision, payload }, from)
  function restart() {
    port.onDisconnect.emit()
    return worker(t, session)
  }
  const ack = (id, ok = true) => call({ action: 'ack', id, ok })
  const targets = from => content({ type: 'roam.targets' }, from)
  const send = (body = payload, id = client, from) => content({ type: 'roam.send', target: id, payload: body }, from)
  async function confirmed(body = payload) {
    const poll = sync(), result = send(body)
    const [{ id, tab }] = (await poll).deliveries
    assert.deepEqual(await ack(id), { ok: true })
    assert.deepEqual(await result, { ok: true })
    return { action: 'reveal', id, tab, url, selectors: body.elements.map(el => el.selector) }
  }
  return { api, port, effects, native, call, content, sync, ack, targets, send, confirmed, pick, post, restart }
}

test('independent clients, nonblocking native poll, replacement and immediate leave', async t => {
  const w = await worker(t)
  const old = w.sync(), b = w.sync([second], other)
  assert.equal((await w.call({ op: 'tabs' }))[0].tab, String(tab.id))
  assert.deepEqual(await w.targets(), { targets: [target, second] })
  const a = w.sync([{ ...target, label: '新名称' }])
  assert.deepEqual(await old, empty)
  assert.equal((await w.targets()).targets[0].label, '新名称')
  assert.deepEqual(await w.sync([]), empty)
  assert.deepEqual(await a, empty)
  assert.deepEqual(await w.targets(), { targets: [second] })
  assert.match((await w.send()).error, /离线/)
  t.mock.timers.tick(4000)
  assert.deepEqual(await b, empty)
  t.mock.timers.tick(12000)
  assert.deepEqual(await w.targets(), { targets: [] })
})

test('FIFO, one delivery per sync, no redelivery and only the recipient can confirm', async t => {
  const w = await worker(t)
  const first = w.sync()
  let responded = false
  const posted = w.send().then(reply => { responded = true; return reply })
  const second = w.send({ url, elements: [{ ...element, text: '第二次' }] })
  const third = w.send({ url, elements: [{ ...element, text: '第三次' }] })
  const { deliveries } = await first
  const [{ id }] = deliveries
  assert.deepEqual(deliveries, [{ id, target: client, tab: '18', payload }])
  assert.equal((await w.native({ client: other, action: 'ack', id, ok: true })).ok, false)
  assert.equal((await w.native({ action: 'ack', id, ok: 'true' })).ok, false)
  assert.equal(responded, false)
  assert.deepEqual(await w.ack(id), { ok: true })
  assert.deepEqual(await posted, { ok: true })
  for (const [expected, waiting] of [['第二次', second], ['第三次', third]]) {
    const next = (await w.sync()).deliveries
    assert.equal(next.length, 1)
    assert.equal(next[0].payload.elements[0].text, expected)
    await w.ack(next[0].id, false)
    assert.match((await waiting).error, /复制/)
  }
  const poll = w.sync()
  t.mock.timers.tick(4000)
  assert.deepEqual(await poll, empty)
  assert.deepEqual(w.effects, [])
})

test('timeout, withdrawal and disconnect cancel outstanding work without replay', async t => {
  const w = await worker(t)
  const poll = w.sync(), sent = w.send(), queued = w.send()
  const [{ id }] = (await poll).deliveries
  await w.sync([])
  assert.match((await queued).error, /离线/)
  t.mock.timers.tick(15000)
  assert.match((await sent).error, /请先检查草稿.*勿重复/)
  assert.equal((await w.native({ action: 'ack', id, ok: true })).ok, false)
  const next = w.sync()
  t.mock.timers.tick(4000)
  assert.deepEqual(await next, empty)
  const late = w.send(), b = w.sync([second], other)
  w.port.onDisconnect.emit()
  assert.deepEqual(await b, empty)
  assert.match((await late).error, /离线/)
  assert.match((await w.targets()).error, /未连接/)
})

test('sender, payload, UUID and target validation includes the UTF-8 byte boundary', async t => {
  const w = await worker(t)
  const poll = w.sync()
  for (const invalid of [{ id: 'foreign' }, { tab: undefined }, { frameId: 1 }, { documentId: '' },
    { tab: { ...tab, incognito: true } }, { url: 'file:///a', tab: { ...tab, url: 'file:///a' } }, { url: url + 'x' }]) {
    const from = { ...sender, ...invalid }
    assert.ok((await w.targets(from)).error)
    assert.equal((await w.send(payload, client, from)).ok, false)
  }
  for (const targets of [[{ id: 'x', label: 'bad' }], [{ id: client, label: '' }], [target, target]]) {
    assert.equal((await w.native({ action: 'sync', targets })).ok, false)
  }
  assert.equal((await w.native({ action: 'sync', client: other, targets: [target] })).ok, false)
  for (const value of [{ url: url + 'x', elements: [element] }, { url, elements: [] },
    { url, elements: Array(13).fill(element) }, { url, elements: [{ ...element, selector: ' ' }] }]) {
    assert.equal((await w.send(value)).ok, false)
  }
  const body = { url, elements: Array.from({ length: 12 }, () => ({ ...element })) }
  body.elements[0].text += 'a'.repeat(96 * 1024 - Buffer.byteLength(JSON.stringify(body)))
  const tooLarge = structuredClone(body)
  tooLarge.elements[0].text += '超'
  assert.match((await w.send(tooLarge)).error, /96 KiB/)
  const sent = w.send(body)
  const [delivery] = (await poll).deliveries
  assert.deepEqual(delivery.payload, body)
  await w.ack(delivery.id)
  assert.deepEqual(await sent, { ok: true })
})

test('taskTabs only queries requested IDs and drops private, invalid or closed tabs and URL titles', async t => {
  const w = await worker(t)
  const seen = []
  const raw = 'https://user:secret@NEWS.example.org:8443/account?a=secret#private'
  w.api.tabs.query = () => assert.fail('must not list tabs')
  w.api.tabs.get = async id => {
    seen.push(id)
    const data = { id, url: raw, title: '  本机任务  ', incognito: false }
    switch (id) {
      case 1: return data
      case 2: return { ...data, incognito: true }
      case 3: throw new Error('No tab')
      case 4: return { ...data, title: raw }
      case 5: return { ...data, id: 9 }
      case 6: return { ...data, url: 'chrome-extension://test/popup.html' }
      case 7: return { ...data, title: '长'.repeat(190), url: 'https://' + 'a'.repeat(260) + '/private' }
      case 8: return { ...data, title: 'news.example.org/account?a=secret#private' }
      case 9: return { ...data, url: 'file:///private/test', title: '/private/test' }
      case 10: return { ...data, url: 'invalid' }
      case 11: return { ...data, pendingUrl: 'https://next.example.org/path' }
      default: throw new Error('Unexpected lookup')
    }
  }
  const request = { action: 'taskTabs', client: crypto.randomUUID() }
  for (const tabs of [[], null, '1', Array(65).fill('1')]) {
    assert.equal((await w.native({ ...request, tabs })).ok, false)
  }
  assert.equal((await w.native({ ...request, client: '', tabs: ['1'] })).ok, false)
  assert.deepEqual(seen, [])
  const tabs = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '10', '11', '1', 5, '0', '-1', '01', '1.5', '2147483648']
  assert.deepEqual(await w.call({ ...request, tabs }), { tabs: [
    { tab: '1', title: '本机任务', site: 'news.example.org' },
    { tab: '4', title: 'news.example.org', site: 'news.example.org' },
    { tab: '7', title: '长'.repeat(180), site: 'a'.repeat(255) },
    { tab: '8', title: 'news.example.org', site: 'news.example.org' },
    { tab: '9', title: '', site: '' },
    { tab: '11', title: '', site: 'next.example.org' },
  ] })
  assert.deepEqual(seen, [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11])
  assert.deepEqual(w.effects, [])
  assert.deepEqual(await w.targets(), { targets: [] })
})

test('reveal requires a confirmed original selection and focuses only on a match', async t => {
  const w = await worker(t)
  const r = await w.confirmed({ url, elements: [element, { ...element, selector: '#gone' }] })
  await w.sync([])
  for (const invalid of [{ client: other }, { id: crypto.randomUUID() }, { tab: '19' }, { url: 'file:///a' },
    { url: url + 'x' }, { selectors: [] }, { selectors: [''] }, { selectors: ['#another'] }]) {
    assert.equal((await w.native({ ...r, ...invalid })).ok, false)
  }
  for (const changed of [{ incognito: true }, { id: 19 }, { url: url + 'x' }, { pendingUrl: url + 'x' }]) {
    w.api.tabs.get = async () => ({ ...tab, ...changed })
    assert.equal((await w.native(r)).ok, false)
  }
  assert.deepEqual(w.effects, [])
  w.api.tabs.get = async () => tab
  const injection = ['inject', { tabId: 18, documentIds: [sender.documentId] }]
  assert.deepEqual(await w.call({ ...r, selectors: ['#gone'] }), { found: 0 })
  assert.deepEqual(w.effects, [injection])
  assert.deepEqual(await w.call(r), { found: 1 })
  assert.deepEqual(w.effects, [injection, injection, 'scroll', 'highlight', ['tab', 18, { active: true }], ['window', 7, { focused: true }]])
  w.api.scripting.executeScript = async () => { throw new Error('permission denied') }
  assert.match((await w.native(r)).error.message, /授权/)
  w.api.tabs.onRemoved.emit(18)
  assert.match((await w.native(r)).error.message, /失效/)
})

test('a slow, replaced or navigated document never gets a delayed tab switch', async t => {
  const w = await worker(t)
  const r = await w.confirmed()
  const frame = { frameId: 0, documentId: sender.documentId, result: 1 }
  w.api.scripting.executeScript = async () => [{ ...frame, documentId: crypto.randomUUID() }]
  assert.match((await w.native(r)).error.message, /变化/)
  w.api.scripting.executeScript = async () => { t.mock.timers.tick(7000); return [frame] }
  assert.match((await w.native(r)).error.message, /超时/)
  w.api.scripting.executeScript = async () => {
    w.api.tabs.get = async () => ({ ...tab, url: url + 'changed' })
    return [frame]
  }
  assert.match((await w.native(r)).error.message, /变化/)
  assert.deepEqual(w.effects, [])
})

test('pause during injection cancels focus and clears draft confirmations', async t => {
  const w = await worker(t)
  const r = await w.confirmed()
  t.mock.timers.tick(2 * 60 * 60 * 1000)
  assert.match((await w.native(r)).error.message, /失效/)
  const recent = await w.confirmed()
  const poll = w.sync(), unconfirmed = w.send()
  await poll
  w.api.scripting.executeScript = async () => {
    assert.equal(await w.content({ type: 'setPaused', paused: true }, { id: sender.id, url: w.api.runtime.getURL('popup.html') }), true)
    return [{ frameId: 0, documentId: sender.documentId, result: 1 }]
  }
  assert.equal((await w.native(recent)).ok, false)
  assert.match((await unconfirmed).error, /勿重复/)
  assert.match((await w.targets()).error, /未连接/)
  assert.deepEqual(w.effects, [])
})

test('stash persists across worker restart, preserves pick order for undo and groups without routing metadata', async t => {
  const w = await worker(t)
  const url2 = 'https://other.test/courses?tab=selected#list'
  const tab2 = { id: 19, url: url2, windowId: 7, incognito: false }
  const sender2 = { id: sender.id, url: url2, tab: tab2, frameId: 0, documentId: crypto.randomUUID(), documentLifecycle: 'active' }
  const el1 = { ...element, selector: '#cart', text: '选课购物车' }
  const el2 = { ...element, selector: '#enrolled', text: '已选课程' }
  const el3 = { ...element, selector: '#recent', text: '最近操作' }
  const popupSender = { id: sender.id, url: w.api.runtime.getURL('popup.html') }

  assert.deepEqual(await w.pick('status', undefined, undefined, popupSender), { ok: true, revision: '', count: 0, pages: 0 })
  const s1 = await w.pick('stash', '', { url, elements: [el1] })
  assert.equal(s1.ok, true)
  assert.equal(s1.count, 1)
  assert.equal(s1.pages, 1)
  assert.deepEqual(await w.pick('status', undefined, undefined, popupSender), s1)

  // Stale revision must be rejected without modifying the stash.
  assert.match((await w.pick('stash', '', { url: url2, elements: [el2] }, sender2)).error, /已变化/)
  const s2 = await w.pick('stash', s1.revision, { url: url2, elements: [el2] }, sender2)
  assert.equal(s2.count, 2)
  assert.equal(s2.pages, 2)
  const s3 = await w.pick('stash', s2.revision, { url, elements: [el3] })
  assert.equal(s3.count, 3)
  assert.equal(s3.pages, 2)

  // Simulate service worker termination and restart: session storage must survive.
  const r = await w.restart()
  assert.deepEqual(await r.pick('status', undefined, undefined, popupSender), s3)
  const copied = await r.pick('copy', s3.revision)
  assert.deepEqual(copied, {
    ok: true,
    groups: [
      { url, elements: [el1, el3] },
      { url: url2, elements: [el2] },
    ],
  })
  // Undo follows pick order (pops el3 from the revisited first page, not el2).
  const u1 = await r.pick('undo', s3.revision)
  assert.equal(u1.count, 2)
  assert.equal(u1.pages, 2)
  assert.deepEqual(await r.pick('copy', u1.revision), {
    ok: true,
    groups: [
      { url, elements: [el1] },
      { url: url2, elements: [el2] },
    ],
  })
  assert.match((await r.pick('clear', s3.revision)).error, /已变化/)
  assert.deepEqual(await r.pick('clear', u1.revision), { ok: true, revision: '', count: 0, pages: 0 })
  assert.deepEqual(await r.pick('status', undefined, undefined, popupSender), { ok: true, revision: '', count: 0, pages: 0 })
})

test('stashed multi-page delivery locks edits, clears only on positive ack and reveals each page', async t => {
  const w = await worker(t)
  const url2 = 'https://other.test/courses?tab=selected#list'
  const tab2 = { id: 19, url: url2, windowId: 7, incognito: false }
  const sender2 = { id: sender.id, url: url2, tab: tab2, frameId: 0, documentId: crypto.randomUUID(), documentLifecycle: 'active' }
  const el1 = { ...element, selector: '#save', text: '第一页' }
  const el2 = { ...element, selector: '#save', text: '第二页' }
  w.api.tabs.get = async id => (id === 19 ? tab2 : tab)
  w.api.tabs.update = async (id, options) => {
    w.effects.push(['tab', id, options])
    return id === 19 ? tab2 : tab
  }
  w.api.scripting.executeScript = async ({ target, func, args }) => {
    w.effects.push(['inject', target])
    const href = target.tabId === 19 ? url2 : url
    const docId = target.tabId === 19 ? sender2.documentId : sender.documentId
    const window = {}; window.top = window
    const node = { checkVisibility: () => true, scrollIntoView: () => w.effects.push('scroll'), animate: () => w.effects.push('highlight') }
    const document = { querySelectorAll: s => s === '#save' ? [node] : [] }
    const result = await runInNewContext(`(${func})(...args)`, { args, document, window, location: { href } })
    return [{ documentId: docId, frameId: 0, result }]
  }

  const s1 = await w.pick('stash', '', { url, elements: [el1] })
  // An older Pi client that does not advertise groups: true must reject multi-source sends.
  const oldPoll = w.sync([target], client)
  const oldSend = await w.post(s1.revision, { url: url2, elements: [el2] }, sender2)
  assert.equal(oldSend.ok, false)
  assert.match(oldSend.error, /多个网页来源/)
  assert.equal((await w.pick('status')).count, 1)
  t.mock.timers.tick(4000)
  assert.deepEqual(await oldPoll, empty)

  // Stash a second page, then reject on negative ack without clearing the stash.
  const s2 = await w.pick('stash', s1.revision, { url: url2, elements: [el2] }, sender2)
  const pollFail = w.sync([target], client, true)
  const sendFail = w.post(s2.revision)
  const [dFail] = (await pollFail).deliveries
  assert.equal(dFail.also.length, 1)
  // Concurrent edits must fail fast while delivery is awaiting confirmation, while status remains readable.
  assert.match((await w.pick('clear', s2.revision)).error, /正在写入/)
  assert.equal((await w.pick('status')).count, 2)
  await w.ack(dFail.id, false)
  assert.equal((await sendFail).ok, false)
  assert.equal((await w.pick('status')).revision, s2.revision)

  // Positive ack clears the stash and confirms reveal links for both source pages.
  const pollOk = w.sync([target], client, true)
  const sendOk = w.post(s2.revision)
  const [dOk] = (await pollOk).deliveries
  await w.ack(dOk.id, true)
  assert.deepEqual(await sendOk, { ok: true })
  assert.deepEqual(await w.pick('status'), { ok: true, revision: '', count: 0, pages: 0 })

  assert.deepEqual(await w.call({ action: 'reveal', id: dOk.id, tab: '18', url, selectors: ['#save'] }), { found: 1 })
  assert.deepEqual(await w.call({ action: 'reveal', id: dOk.also[0].id, tab: '19', url: url2, selectors: ['#save'] }), { found: 1 })

  // Closing one stashed tab during confirmation must not cancel confirmation for the remaining tab.
  const s3 = await w.pick('stash', '', { url, elements: [el1] })
  const s4 = await w.pick('stash', s3.revision, { url: url2, elements: [el2] }, sender2)
  const pollClose = w.sync([target], client, true)
  const sendClose = w.post(s4.revision)
  const [dClose] = (await pollClose).deliveries
  w.api.tabs.onRemoved.emit(18)
  await w.ack(dClose.id, true)
  assert.deepEqual(await sendClose, { ok: true })
  assert.match((await w.native({ action: 'reveal', id: dClose.id, tab: '18', url, selectors: ['#save'] })).error.message, /失效/)
  assert.deepEqual(await w.call({ action: 'reveal', id: dClose.also[0].id, tab: '19', url: url2, selectors: ['#save'] }), { found: 1 })
})

test('stash enforces 12-element, 96 KiB Pi delivery and 1 MiB storage boundaries', async t => {
  const w = await worker(t)
  const eleven = Array.from({ length: 11 }, (_, i) => ({ ...element, selector: '#el' + i }))
  const s1 = await w.pick('stash', '', { url, elements: eleven })
  assert.equal(s1.count, 11)
  assert.match((await w.pick('stash', s1.revision, { url, elements: [element, element] })).error, /1 到 12/)
  assert.match((await w.pick('copy', s1.revision, { url, elements: [element, element] })).error, /1 到 12/)

  // Oversize >96 KiB combined is allowed in copy but rejected on roam.send.
  const big = { ...element, text: '汉'.repeat(20000) } // ~60 KiB UTF-8
  const cleared = await w.pick('clear', s1.revision)
  const sBig = await w.pick('stash', cleared.revision, { url, elements: [big] })
  assert.equal((await w.pick('copy', sBig.revision, { url, elements: [big] })).ok, true)
  const poll = w.sync([target], client, true)
  assert.match((await w.post(sBig.revision, { url, elements: [big] })).error, /96 KiB/)
  t.mock.timers.tick(4000)
  assert.deepEqual(await poll, empty)

  // Oversize >1 MiB is rejected on stash.
  const huge = { ...element, text: 'a'.repeat(1024 * 1024) }
  assert.match((await w.pick('stash', sBig.revision, { url, elements: [huge] })).error, /1 MiB/)
})
