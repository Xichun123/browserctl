import { network } from './network.js'
import { frameEvent, frameList, frameCommand } from './frames.js'

// Each buffer belongs to a live debugging session. Never persist page contents.
const attached = new Map()
const MAX_ITEMS = 300
const clipped = (text, limit = 2048) => String(text ?? '').slice(0, limit)
const command = (tabId, method, params = {}, sessionId) => chrome.debugger.sendCommand(sessionId ? { tabId, sessionId } : { tabId }, method, params)

function statusError(code, message) {
  return Object.assign(new Error(message), { code })
}

async function connect(tabId) {
  let state = attached.get(tabId)
  if (!state) {
    state = { ready: chrome.debugger.attach({ tabId }, '1.3'), busy: 0, children: new Map(), dialog: null }
    state.eventsReady = state.ready.then(() => command(tabId, 'Page.enable'))
    attached.set(tabId, state)
  }
  try { await (state.eventsReady ?? state.ready) }
  catch (e) {
    if (attached.get(tabId) === state) attached.delete(tabId)
    throw e
  }
  return state
}

export async function release(tabId) {
  const state = attached.get(tabId)
  if (!state) return
  attached.delete(tabId)
  const detach = () => chrome.debugger.detach({ tabId }).catch(() => {})
  // A long Runtime.evaluate or input sequence can keep the debugger API promise
  // pending. Detach must still return the task handoff immediately so another
  // CLI can pause or inspect the tab.
  if (state.busy) {
    void detach()
    return
  }
  try {
    await (state.eventsReady ?? state.ready)
    await detach()
  } catch { /* Target may already be gone. */ }
}

export async function expire(all = false) {
  const tasks = []
  for (const [id, s] of attached) {
    if (all || (!s.busy && !s.network && !s.console && Date.now() - s.used > 30000)) tasks.push(release(id))
  }
  await Promise.all(tasks)
}

chrome.debugger.onDetach.addListener(({ tabId }) => attached.delete(tabId))
chrome.tabs.onRemoved.addListener(id => attached.delete(id))
chrome.debugger.onEvent.addListener((source, method, p) => {
  const { tabId } = source
  const state = attached.get(tabId)
  if (!state) return
  frameEvent(tabId, state, method, p)
  if (method === 'Page.javascriptDialogOpening') {
    state.dialog = { type: p.type, message: clipped(p.message, 400), defaultPrompt: clipped(p.defaultPrompt, 400), openedAt: Date.now() }
  } else if (method === 'Page.javascriptDialogClosed') state.dialog = null
  if (state.network && method.startsWith('Network.')) state.network.record(method, p)
  const log = state.console
  if (!log) return
  if (method === 'Runtime.consoleAPICalled') {
    const text = p.args.slice(0, 30).map(item => clipped(item.value ?? item.description ?? item.type, 500)).join(' ')
    log.push({ level: p.type, text: clipped(text), time: p.timestamp })
  } else if (method === 'Runtime.exceptionThrown') {
    const { exception, text } = p.exceptionDetails
    log.push({ level: 'error', text: clipped(exception?.description ?? text), time: p.timestamp })
  }
  if (log.length > MAX_ITEMS) log.shift()
})

async function watchConsole(tabId, state, { action, limit = 50 }) {
  if (action === 'start' && !state.console) {
    state.console = []
    try { await command(tabId, 'Runtime.enable') }
    catch (e) { delete state.console; throw e }
  }
  if (action === 'stop' && state.console) {
    await command(tabId, 'Runtime.disable')
    delete state.console
  }
  const buffer = state.console
  if (action === 'start' || action === 'stop') return { recording: !!buffer }
  if (!buffer) throw statusError('NOT_RECORDING', '请先执行 console start')
  if (action === 'clear') { buffer.length = 0; return { cleared: true } }
  return { recording: true, total: buffer.length, items: buffer.slice(-limit) }
}

export async function debug(tabId, request) {
  const state = await connect(tabId)
  state.busy++
  try {
    switch (request.op) {
      case 'cdp': return await command(tabId, request.method, request.params) ?? {}
      case 'sequence': {
        const results = []
        for (const [method, params] of request.steps) results.push(await command(tabId, method, params) ?? {})
        return results
      }
      case 'boxModels': {
        const ids = Array.isArray(request.backendNodeIds) ? request.backendNodeIds : []
        const results = new Array(ids.length).fill(null)
        const chunkSize = 32
        for (let i = 0; i < ids.length; i += chunkSize) {
          const slice = ids.slice(i, i + chunkSize)
          const batch = await Promise.all(slice.map(id =>
            id > 0 ? command(tabId, 'DOM.getBoxModel', { backendNodeId: id }).catch(() => null) : Promise.resolve(null)
          ))
          for (let j = 0; j < batch.length; j++) results[i + j] = batch[j]
        }
        return results
      }
      case 'network': return await network(state, request, (method, params) => command(tabId, method, params))
      case 'frames': return await frameList(tabId, state)
      case 'frameCommand': return await frameCommand(tabId, state, request)
      case 'console': return await watchConsole(tabId, state, request)
      case 'dialog': {
        if (request.action === 'status') return { open: Boolean(state.dialog), ...(state.dialog ? { dialog: state.dialog } : {}) }
        if (!['accept', 'dismiss'].includes(request.action)) throw statusError('UNKNOWN_OPERATION', '不支持的弹窗操作')
        try {
          await command(tabId, 'Page.handleJavaScriptDialog', { accept: request.action === 'accept', promptText: request.promptText })
        } catch (error) {
          if (/dialog|prompt|modal/i.test(error?.message ?? '')) throw statusError('NO_DIALOG', '当前没有打开的网页弹窗')
          throw error
        }
        state.dialog = null
        return { handled: true, decision: request.action }
      }
      case 'downloads': {
        const rows = await chrome.downloads.search({ limit: request.limit ?? 50, orderBy: ['-startTime'] })
        return rows.filter(row => !row.incognito).map(({ id, filename, state, totalBytes, bytesReceived, error, startTime, endTime }) =>
          ({ id, filename, state, totalBytes, bytesReceived, error, startTime, endTime }))
      }
      case 'tab': {
        const tab = await chrome.tabs.get(tabId)
        return { url: tab.pendingUrl || tab.url || '', title: tab.title, status: tab.status }
      }
      case 'cookies': {
        const { cookies } = await command(tabId, 'Network.getCookies')
        return { cookies: cookies.map(({ name, domain, path, expires, secure, httpOnly, sameSite }) =>
          ({ name, domain, path, expires, secure, httpOnly, sameSite })) }
      }
      default: throw statusError('UNKNOWN_OPERATION', '不支持该命令')
    }
  } finally {
    state.busy--
    state.used = Date.now()
  }
}
