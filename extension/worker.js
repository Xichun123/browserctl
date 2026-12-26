import { debug, expire, release } from './debug.js'
import { manageExtensions } from './management.js'
import { internalUrl } from './internal.js'
import { Roam } from './roam.js'

const HOST = 'dev.browserctl.chrome'
const workerId = crypto.randomUUID()
const operationContexts = new Map()
const operationEvents = new Map()
const EVENT_LIMIT = 100
const roam = new Roam()
const pickerMessages = new Set(['pick.status', 'pick.stash', 'pick.undo', 'pick.clear', 'pick.copy', 'roam.targets', 'roam.send'])
let port, starting = false

chrome.tabs.onRemoved.addListener(tabId => roam.removeTab(tabId))

function cleanupOperations() {
  const now = Date.now()
  for (const [token, context] of operationContexts) {
    if (context.expiresAt <= now) {
      operationContexts.delete(token)
      operationEvents.delete(token)
    }
  }
}

function contextFor(token, tabId, timeout = 30) {
  if (!token) return
  cleanupOperations()
  const current = operationContexts.get(token)
  const context = current ?? { token, tabId, tabs: [], downloads: [] }
  if (context.tabId !== tabId) return
  context.expiresAt = Date.now() + Math.max(30000, Number(timeout) * 3000 || 30000)
  operationContexts.set(token, context)
  if (!operationEvents.has(token)) operationEvents.set(token, { tabs: [], downloads: [] })
  return context
}

function recordEvent(context, type, value) {
  if (!context) return
  const events = operationEvents.get(context.token) ?? { tabs: [], downloads: [] }
  const dup = type === 'downloads'
    ? events[type].some(e => e.id === value.id)
    : events[type].some(e => e.tab === value.tab)
  if (dup) return
  events[type].push(value)
  if (events[type].length > EVENT_LIMIT) events[type].shift()
  operationEvents.set(context.token, events)
}

chrome.tabs.onCreated.addListener(tab => {
  cleanupOperations()
  let contexts = [...operationContexts.values()].filter(context => context.tabId === tab.openerTabId)
  // Chrome can omit openerTabId for a target=_blank navigation. A single active
  // tracked operation still gives a safe attribution boundary. Concurrent tracked
  // operations remain ambiguous and are deliberately ignored.
  if (!contexts.length) {
    const active = [...operationContexts.values()]
    if (active.length === 1) contexts = active
  }
  if (contexts.length === 1 && !tab.incognito)
    recordEvent(contexts[0], 'tabs', { tab: String(tab.id), windowType: tab.windowType, url: tab.pendingUrl || tab.url || '', title: tab.title })
})

chrome.downloads.onCreated.addListener(item => {
  cleanupOperations()
  const candidates = [...operationContexts.values()].filter(context => item.tabId > 0 ? context.tabId === item.tabId : true)
  if (candidates.length === 1 && !item.incognito)
    recordEvent(candidates[0], 'downloads', { id: item.id })
})

function reject(code, message) {
  throw Object.assign(new Error(message), { code })
}

function web(url) { return /^(https?|file):/i.test(url || '') }
function supported(url) { return web(url) || !!internalUrl(url) }

async function profileInfo() {
  const local = await chrome.storage.local.get(['profile', 'label'])
  const session = await chrome.storage.session.get('browser')
  if (!local.profile) {
    local.profile = 'p-' + crypto.randomUUID()
    await chrome.storage.local.set({ profile: local.profile })
  }
  if (!session.browser) {
    session.browser = 'b-' + crypto.randomUUID()
    await chrome.storage.session.set({ browser: session.browser })
  }
  return { type: 'hello', ...local, ...session, workerId, extensionVersion: chrome.runtime.getManifest().version,
    extensionManagement: !!chrome.management?.getAll, networkStreams: true, internalPages: true, fastViewport: true,
    fileAccess: await chrome.extension.isAllowedFileSchemeAccess() }
}

function summarize(t) {
  return { tab: String(t.id), url: t.pendingUrl || t.url || '', title: t.title, window: t.windowId,
    group: t.groupId, active: t.active, pinned: t.pinned, muted: t.mutedInfo?.muted, status: t.status }
}

async function operationRows(tabId, token, type) {
  cleanupOperations()
  const key = type === 'tab' ? 'tabs' : 'downloads'
  const events = operationEvents.get(token)?.[key] ?? []
  if (type === 'tab') {
    const rows = []
    const seen = new Set()
    for (const event of events) {
      if (seen.has(event.tab)) continue
      seen.add(event.tab)
      try {
        const tab = await chrome.tabs.get(Number(event.tab))
        if (!tab.incognito && supported(tab.pendingUrl || tab.url))
          rows.push({ ...summarize(tab), windowType: tab.windowType })
      } catch { /* A popup may close before the caller observes it. */ }
    }
    return rows
  }
  const rows = []
  const seen = new Set()
  for (const event of events) {
    if (seen.has(event.id)) continue
    seen.add(event.id)
    try {
      const [item] = await chrome.downloads.search({ id: event.id })
      if (item && !item.incognito) {
        const { id, filename, state, totalBytes, bytesReceived, error, startTime, endTime } = item
        rows.push({ id, filename, state, totalBytes, bytesReceived, error, startTime, endTime })
      }
    } catch { /* Download metadata can disappear during cleanup. */ }
  }
  return rows
}

async function groupTab(tab, title, { color, collapseOnCreate = false } = {}) {
  if (!title || !chrome.tabGroups) return
  const match = (await chrome.tabGroups.query({ windowId: tab.windowId })).find(g => g.title === title)
  if (match) {
    const wasCollapsed = match.collapsed
    const id = await chrome.tabs.group({ tabIds: [tab.id], groupId: match.id })
    if (wasCollapsed && !tab.active) {
      await chrome.tabGroups.update(id, { collapsed: true }).catch(() => {})
    }
    return id
  }
  const id = await chrome.tabs.group({ tabIds: [tab.id] })
  const props = { title }
  if (color) props.color = color
  await chrome.tabGroups.update(id, props)
  if (collapseOnCreate && !tab.active) {
    await chrome.tabGroups.update(id, { collapsed: true }).catch(() => {})
  }
  return id
}

async function dispatch(r, connection) {
  if (r.op === 'roam') {
    if (connection !== port) reject('DISCONNECTED', '本地控制已断开。')
    return roam.request(r)
  }
  if (r.op === 'extensions') return manageExtensions(r)
  if (r.op === 'label') {
    await chrome.storage.local.set({ label: r.label })
    connection.postMessage(await profileInfo())
    return { label: r.label }
  }
  if (r.op === 'tabs') {
    const tabs = await chrome.tabs.query({})
    return tabs.filter(t => !t.incognito && supported(t.pendingUrl || t.url)).map(summarize)
  }
  if (r.op === 'bookmarks') {
    const rows = await chrome.bookmarks.search(r.query)
    return rows.filter(item => item.url).slice(0, r.limit).map(({ id, title, url }) => ({ id, title, url }))
  }
  if (r.op === 'visits') {
    const rows = await chrome.history.search({ text: r.query, startTime: 0, maxResults: r.limit })
    return rows.map(({ title, url, lastVisitTime, visitCount }) => ({ title, url, lastVisitTime, visitCount }))
  }
  if (r.op === 'download') {
    if (!/^https?:\/\//i.test(r.url)) reject('INVALID_URL', '仅支持下载网页文件')
    const id = await chrome.downloads.download({ url: r.url, filename: r.filename, conflictAction: 'uniquify' })
    return { id, started: true }
  }
  if (r.op === 'downloads') {
    const rows = await chrome.downloads.search({ id: r.id, limit: r.limit, orderBy: ['-startTime'] })
    return rows.filter(t => !t.incognito).map(({ id, filename, state, totalBytes, bytesReceived, error }) =>
      ({ id, filename, state, totalBytes, bytesReceived, error }))
  }
  if (r.op === 'open') {
    if (!supported(r.url)) reject('INVALID_URL', '不支持该网址')
    if (r.url.startsWith('file:') && !await chrome.extension.isAllowedFileSchemeAccess())
      reject('PERMISSION_DENIED', '扩展未获本地文件访问权限')
    const hasNormalWindow = !r.window && (await chrome.windows.getAll({ windowTypes: ['normal'] })).length > 0
    const tab = (r.window || !hasNormalWindow)
      ? (await chrome.windows.create({ url: r.url, focused: false, incognito: false })).tabs[0]
      : await chrome.tabs.create({ url: r.url, active: false })
    const output = summarize(tab)
    if (r.group) {
      try { output.group = await groupTab(tab, r.group) }
      catch (e) { output.warning = e.message }
    }
    return output
  }
  const tabId = Number(r.tab)
  const tab = await chrome.tabs.get(tabId)
  if (tab.incognito) reject('PERMISSION_DENIED', '不控制无痕窗口')
  const url = tab.pendingUrl || tab.url
  if (!supported(url)) {
    if (tab.status === 'loading' || !tab.url || tab.url === 'about:blank') reject('NAVIGATING', '等待页面加载')
    reject('PERMISSION_DENIED', '此页面不支持操作')
  }
  const internal = !!internalUrl(url)
  if (r.op === 'operationBegin') {
    if (!r.operationToken) reject('USAGE', '缺少操作归因 ID')
    contextFor(String(r.operationToken), tabId, r.timeout)
    return { tracked: true }
  }
  if (r.op === 'operationEvents') {
    if (!r.operationToken) reject('USAGE', '缺少操作归因 ID')
    contextFor(String(r.operationToken), tabId, r.timeout)
    return operationRows(tabId, String(r.operationToken), r.type)
  }
  if (r.op === 'operationEnd') {
    if (r.operationToken) {
      operationContexts.delete(String(r.operationToken))
      operationEvents.delete(String(r.operationToken))
    }
    return { tracked: false }
  }
  const token = r.operationToken && String(r.operationToken)
  if (token && operationContexts.has(token)) contextFor(token, tabId, r.timeout)
  if (r.op === 'pageKind') return { internal }
  if (r.op === 'pageTarget') {
    // The tab ID belongs to this profile. Never infer a DevTools target from its URL or title.
    if (tab.pendingUrl && tab.pendingUrl !== tab.url) reject('NAVIGATING', '等待新页面')
    const matches = (await chrome.debugger.getTargets()).filter(t => t.tabId === tabId && t.type === 'page')
    if (matches.length !== 1) reject('NAVIGATING', '未找到唯一的标签调试目标')
    return { targetId: matches[0].id, url }
  }
  switch (r.op) {
    case 'close':
      await chrome.tabs.remove(tabId)
      return { closed: true }
    case 'switch':
      await chrome.tabs.update(tabId, { active: true })
      return { active: true }
    case 'detach':
      await release(tabId)
      return { detached: true }
    case 'pin':
    case 'mute':
      return summarize(await chrome.tabs.update(tabId, { [r.op === 'pin' ? 'pinned' : 'muted']: r.enabled }))
    case 'zoom':
      if (typeof r.factor === 'number') await chrome.tabs.setZoom(tabId, r.factor)
      return { factor: await chrome.tabs.getZoom(tabId) }
    case 'group':
      if (!r.title) {
        await chrome.tabs.ungroup([tabId])
        return { group: -1 }
      }
      return { group: await groupTab(tab, r.title) }
    case 'bookmark': {
      const { id, title, url } = await chrome.bookmarks.create({ title: r.title || tab.title, url: tab.url })
      return { id, title, url }
    }
    case 'dialog':
      if (internal) reject('INTERNAL_PAGE', '此命令不支持通过扩展直接操作 Chrome 内部页')
      return debug(tabId, { op: 'dialog', action: r.action, promptText: r.promptText })
    default:
      if (internal) reject('INTERNAL_PAGE', '此命令不支持通过扩展直接操作 Chrome 内部页')
      if (!web(tab.url)) reject('NAVIGATING', '等待新页面')
      return debug(tabId, r)
  }
}

async function respond(connection, { id, request }) {
  try {
    const data = await dispatch(request, connection)
    connection.postMessage({ id, ok: true, data })
    if (request.op === 'extensions' && request.operation === 'reload' && data.dispatched && data.item.self)
      chrome.runtime.reload()
  } catch (e) {
    const code = typeof e.code === 'string' ? e.code : undefined
    const errPayload = { code, message: e.message }
    if (e.details && typeof e.details === 'object') errPayload.details = e.details
    try { connection.postMessage({ id, ok: false, error: errPayload }) }
    catch { /* The native host has already exited. */ }
  }
}

async function start() {
  if (starting || port) return
  starting = true
  try {
    if ((await chrome.storage.local.get('paused')).paused) return
    const hello = await profileInfo()
    // A pause can arrive while the profile is being read.
    if ((await chrome.storage.local.get('paused')).paused) return
    const connection = chrome.runtime.connectNative(HOST)
    port = connection
    connection.onMessage.addListener(message => { void respond(connection, message) })
    connection.onDisconnect.addListener(() => {
      const reason = chrome.runtime.lastError?.message
      if (reason) console.warn('Browserctl', reason)
      if (port === connection) {
        port = undefined
        roam.disconnect()
      }
      void expire(true)
    })
    connection.postMessage(hello)
  } finally { starting = false }
}

async function showPaused(paused) {
  await chrome.action.setBadgeText({ text: paused ? 'OFF' : '' })
  await chrome.action.setTitle({ title: paused ? 'Browserctl · 本地控制已暂停' : chrome.runtime.getManifest().action.default_title })
}

async function boot() {
  if (!await chrome.alarms.get('maintain')) await chrome.alarms.create('maintain', { periodInMinutes: 0.5 })
  await showPaused((await chrome.storage.local.get('paused')).paused)
  await start()
}
chrome.alarms.onAlarm.addListener(async alarm => {
  if (alarm.name !== 'maintain') return
  roam.prune()
  await expire()
  await start()
})
chrome.runtime.onInstalled.addListener(boot)
chrome.runtime.onStartup.addListener(boot)
async function setPaused(paused) {
  await chrome.storage.local.set({ paused })
  if (paused) {
    port?.disconnect()
    port = undefined
    roam.disconnect()
    await expire(true)
  } else await start()
  await showPaused(paused)
}
chrome.runtime.onMessage.addListener((message, sender, respond) => {
  if (pickerMessages.has(message?.type)) {
    void roam.content(message, sender, !!port).then(respond)
    return true
  }
  if (sender.id !== chrome.runtime.id || sender.url !== chrome.runtime.getURL('popup.html') ||
      message?.type !== 'setPaused' || typeof message.paused !== 'boolean') return
  void setPaused(message.paused).then(() => respond(true), () => respond(false))
  return true
})
chrome.debugger.onDetach.addListener((_, reason) => {
  if (reason === 'canceled_by_user') void setPaused(true)
})
void boot()
