import { internalUrl } from './internal.js'
import { PickError, Stash } from './stash.js'

// Pi routing and confirmed links are ephemeral, per native connection.
const POLL_MS = 4000
const OFFLINE_MS = 16000
const ACK_MS = 15000
const REFERENCE_MS = 2 * 60 * 60 * 1000
const OFFLINE = 'Pi 会话已离线，请重新选择会话或复制引用。'
const UNCONFIRMED = '未收到 Pi 确认，请先检查草稿，勿重复发送。'
const EXPIRED = '原网页引用已失效，请重新选择网页元素。'
const CHANGED = '原网页已变化，请重新选择网页元素。'
const SINGLE_ONLY = '此 Pi 会话暂不支持多个网页来源，请更新 Pi 插件或复制完整内容。'

function fail(code, message) {
  throw Object.assign(new Error(message), { code })
}

function uuid(value) {
  return typeof value === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value)
}
function web(url) {
  return typeof url === 'string' && /^https?:\/\//i.test(url) && URL.canParse(url)
}
function nonempty(value) { return typeof value === 'string' && value.trim().length > 0 }

function checkTab(tab, tabId, url) {
  if (tab?.id !== tabId) fail('NOT_FOUND', '原标签已关闭，请重新选择网页元素。')
  if (tab.incognito) fail('PERMISSION_DENIED', '不支持无痕窗口中的网页引用。')
  if (!web(url) || tab.url !== url || (tab.pendingUrl && tab.pendingUrl !== url)) fail('NAVIGATING', CHANGED)
}

function checkSender(type, sender) {
  if (sender?.id !== chrome.runtime.id || sender.tab?.incognito || chrome.extension.inIncognitoContext) {
    fail('PERMISSION_DENIED', '请在普通网页中选择元素。')
  }
  if (type === 'pick.status' && sender.url === chrome.runtime.getURL('popup.html')) return
  if (sender.frameId !== 0 || !Number.isInteger(sender.tab?.id) || sender.tab.id < 0 ||
      !nonempty(sender.documentId) || (sender.documentLifecycle && sender.documentLifecycle !== 'active')) {
    fail('PERMISSION_DENIED', '请在普通网页中选择元素。')
  }
  checkTab(sender.tab, sender.tab.id, sender.url)
  if (sender.origin !== undefined && sender.origin !== new URL(sender.url).origin) {
    fail('PERMISSION_DENIED', '请在普通网页中选择元素。')
  }
}

// Native-only. A stored task may outlive its tab or have no cached metadata.
// Do not enumerate unrelated tabs or pass Chrome's URL-based fallback as a title.
async function taskTabs(ids) {
  if (!Array.isArray(ids) || !ids.length || ids.length > 64) fail('USAGE', '请提供 1 到 64 个任务标签编号。')
  const tabs = []
  for (const tab of new Set(ids)) {
    if (typeof tab !== 'string' || !/^[1-9]\d{0,9}$/.test(tab) || Number(tab) > 2147483647) continue
    const current = await chrome.tabs.get(Number(tab)).catch(() => null)
    if (current?.id !== Number(tab) || current.incognito) continue
    const url = current.pendingUrl || current.url
    if (typeof url !== 'string' || !URL.canParse(url) || (!/^(https?|file):\/\//i.test(url) && !internalUrl(url))) continue
    const site = new URL(url).hostname.slice(0, 255)
    const raw = url === current.url && typeof current.title === 'string' ? current.title.trim() : ''
    const title = raw.slice(0, 180).replace(/[\ud800-\udbff]$/, '')
    const path = /:\/\/|(?:^|\s)(?:[a-z]:[\\/]|\/)\S|(?:[\w-]+\.[\w-]+|localhost)[/:?#]/i.test(title)
    tabs.push({ tab, title: raw === url || path ? site.slice(0, 180) : title, site })
  }
  return { tabs }
}

// Runs in the original top-level document's isolated world. Pass only the
// previously selected locators, never source code or instructions from a page.
async function highlight(url, selectors) {
  if (window !== window.top || location.href !== url) return -1
  const matches = new Set()
  for (const selector of selectors) {
    let nodes
    try { nodes = document.querySelectorAll(selector) } catch { continue }
    const el = nodes[0]
    if (nodes.length === 1 && el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) matches.add(el)
  }
  if (!matches.size) return 0
  await matches.values().next().value.scrollIntoView({ block: 'center', inline: 'nearest', behavior: 'instant' })
  if (location.href !== url) return -1
  // Temporary outlines follow the elements and leave the page's styles intact.
  for (const el of matches) {
    const ring = { outline: '3px solid #1464ff', outlineOffset: '2px', boxShadow: '0 0 0 6px #ffffffcc' }
    el.animate([ring, ring], 2500)
  }
  return matches.size
}

export class Roam {
  stash = new Stash()
  clients = new Map()
  pending = new Map()
  references = new Map()

  request(r) {
    this.prune()
    if (!uuid(r.client)) fail('USAGE', 'Pi 会话标识无效。')
    switch (r.action) {
      case 'sync': return this.sync(r)
      case 'ack': return this.ack(r)
      case 'reveal': return this.reveal(r)
      case 'taskTabs': return taskTabs(r.tabs)
      default: fail('UNKNOWN_OPERATION', '不支持此 Pi 引用操作。')
    }
  }

  sync({ client, targets, groups }) {
    if (!Array.isArray(targets)) fail('USAGE', 'Pi 会话列表无效。')
    const next = new Map()
    for (const target of targets) {
      if (!uuid(target?.id) || !nonempty(target.label) || target.label.length > 128 || next.has(target.id)) {
        fail('USAGE', 'Pi 会话名称或标识无效。')
      }
      for (const [other, state] of this.clients) {
        if (other !== client && state.targets.has(target.id)) fail('AMBIGUOUS_TARGET', 'Pi 会话标识冲突，请重新打开会话。')
      }
      next.set(target.id, target.label)
    }
    this.clients.get(client)?.reply?.()
    for (const item of this.pending.values()) {
      if (item.client !== client || !item.groups) continue
      if (!next.has(item.target)) this.finish(item, OFFLINE)
      else if (item.groups.length > 1 && groups !== true) this.finish(item, SINGLE_ONLY)
    }
    if (!next.size) {
      this.clients.delete(client)
      return { deliveries: [] }
    }
    const state = { targets: next, groups: groups === true, expires: Date.now() + OFFLINE_MS }
    this.clients.set(client, state)
    return new Promise(resolve => {
      const timer = setTimeout(() => state.reply(), POLL_MS)
      state.reply = delivery => {
        clearTimeout(timer)
        delete state.reply
        resolve({ deliveries: delivery ? [delivery] : [] })
      }
      for (const item of this.pending.values()) {
        if (item.client === client && item.groups) {
          this.deliver(state, item)
          break
        }
      }
    })
  }

  async content(message, sender, connected) {
    try {
      checkSender(message.type, sender)
      if (message.type.startsWith('pick.')) return await this.stash.handle(message, sender)
      if (!connected) fail('DISCONNECTED', '本地控制未连接，请在 Browserctl 中恢复控制或复制引用。')
      this.prune()
      if (message.type === 'roam.targets') {
        const targets = []
        for (const state of this.clients.values()) {
          for (const [id, label] of state.targets) targets.push({ id, label })
        }
        return { targets }
      }
      return await this.stash.handle(message, sender, groups => this.enqueue(message.target, groups, !!message.revision))
    } catch (e) {
      const error = e.code || e instanceof PickError ? e.message : '无法处理网页引用，请核对选择后重试。'
      return message.type === 'roam.targets' ? { error } : { ok: false, error }
    }
  }

  enqueue(target, sources, stashed) {
    this.prune()
    for (const [client, state] of this.clients) {
      if (!state.targets.has(target)) continue
      if (sources.length > 1 && !state.groups) fail('UNSUPPORTED', SINGLE_ONLY)
      if (this.pending.size >= 64) fail('BUSY', '等待确认的引用过多，请稍后再试或复制引用。')
      const groups = sources.map(source => ({ ...source, id: crypto.randomUUID() }))
      const { id, tab } = groups[0]
      return new Promise(resolve => {
        const item = { client, id, target, groups, sourceTab: stashed ? null : tab, resolve, expires: Date.now() + ACK_MS }
        item.timer = setTimeout(() => this.finish(item, UNCONFIRMED), ACK_MS)
        this.pending.set(id, item)
        if (state.reply) this.deliver(state, item)
      })
    }
    fail('NOT_FOUND', OFFLINE)
  }

  deliver(state, item) {
    const { client, target, groups } = item
    // Dequeue before replying. Even a lost native reply must never be replayed.
    delete item.groups
    item.links = groups.map(({ id, tab, documentId, payload }) => ({
      id, client, tab, documentId, url: payload.url, selectors: payload.elements.map(el => el.selector),
    }))
    const [first, ...also] = groups.map(({ id, tab, payload }) => ({ id, tab, payload }))
    state.reply({ ...first, target, ...(also.length ? { also } : {}) })
  }

  ack({ client, id, ok }) {
    if (!uuid(id) || typeof ok !== 'boolean') fail('USAGE', 'Pi 引用确认格式无效。')
    const item = this.pending.get(id)
    if (!item?.links || item.client !== client) fail('NOT_FOUND', '引用不存在或已超过确认时间。')
    if (ok) {
      for (const link of item.links) {
        if (this.references.size >= 128) this.references.delete(this.references.keys().next().value)
        this.references.set(link.id, { ...link, expires: Date.now() + REFERENCE_MS })
      }
    }
    this.finish(item, ok ? null : '未能写入 Pi 草稿，请复制引用后粘贴。')
    return { ok: true }
  }

  finish(item, error) {
    clearTimeout(item.timer)
    this.pending.delete(item.id)
    item.resolve(error ? { ok: false, error } : { ok: true })
  }

  prune() {
    const now = Date.now()
    for (const [client, state] of this.clients) {
      if (state.expires <= now) {
        state.reply?.()
        this.clients.delete(client)
      }
    }
    for (const item of this.pending.values()) {
      if (item.expires <= now) this.finish(item, UNCONFIRMED)
      else if (item.groups && !this.clients.has(item.client)) this.finish(item, OFFLINE)
    }
    for (const [id, link] of this.references) if (link.expires <= now) this.references.delete(id)
  }

  removeTab(tabId) {
    const tab = String(tabId)
    // A stashed batch is independent of its tabs. Closing one must not
    // cancel confirmation for the others or remove the saved selection.
    for (const item of this.pending.values()) {
      if (item.sourceTab === tab) this.finish(item, UNCONFIRMED)
      else if (item.links) item.links = item.links.filter(link => link.tab !== tab)
    }
    for (const [id, link] of this.references) if (link.tab === tab) this.references.delete(id)
  }

  disconnect() {
    for (const state of this.clients.values()) state.reply?.()
    this.clients.clear()
    for (const item of this.pending.values()) this.finish(item, item.groups ? OFFLINE : UNCONFIRMED)
    this.references.clear()
  }

  async reveal({ client, id, tab, url, selectors }) {
    const link = this.references.get(id)
    if (!link || link.client !== client) fail('NOT_FOUND', EXPIRED)
    if (tab !== link.tab || !web(url) || url !== link.url || !Array.isArray(selectors) ||
        !selectors.length || selectors.length > 12 || !selectors.every(s => nonempty(s) && link.selectors.includes(s))) {
      fail('USAGE', '标签、网址或元素与原引用不匹配。')
    }
    const tabId = Number(tab)
    // A suspended page may resume long after the native caller has timed out.
    const deadline = Date.now() + 6000
    const checkOriginal = current => {
      if (Date.now() >= deadline) fail('TIMEOUT', '定位网页元素超时，请检查原标签是否仍可用。')
      if (this.references.get(id) !== link) fail('NOT_FOUND', EXPIRED)
      checkTab(current, tabId, url)
    }
    checkOriginal(await chrome.tabs.get(tabId).catch(() => null))
    const [frame] = await chrome.scripting.executeScript({
      target: { tabId, documentIds: [link.documentId] }, func: highlight, args: [url, selectors],
    }).catch(() => {
      fail('PERMISSION_DENIED', '原网页已刷新或访问授权已失效，请在原标签中重新选择元素。')
    })
    if (frame?.frameId !== 0 || frame.documentId !== link.documentId || !Number.isInteger(frame.result) || frame.result < 0) {
      fail('NAVIGATING', CHANGED)
    }
    const found = frame.result
    if (!found) return { found }
    // Never switch tabs on receipt, on denied access, or after a navigation.
    checkOriginal(await chrome.tabs.get(tabId).catch(() => null))
    const active = await chrome.tabs.update(tabId, { active: true }).catch(() => null)
    checkOriginal(active)
    await chrome.windows.update(active.windowId, { focused: true }).catch(() => {
      fail('NOT_FOUND', '无法切换到原 Chrome 窗口，请检查窗口是否已关闭。')
    })
    return { found }
  }
}
