import { network } from './network.js'
import { frameEvent, frameList, frameCommand } from './frames.js'

// Each buffer belongs to a live debugging session. Never persist page contents.
const attached = new Map()
const MAX_ITEMS = 300
const clipped = (text, limit = 2048) => String(text ?? '').slice(0, limit)
const command = (tabId, method, params = {}, sessionId) => chrome.debugger.sendCommand(sessionId ? { tabId, sessionId } : { tabId }, method, params)

function statusError(code, message, details) {
  return Object.assign(new Error(message), { code, ...(details ? { details } : {}) })
}

function dialogOpenError(dialog) {
  const type = dialog?.type || 'dialog'
  const msg = dialog?.message ? `: ${dialog.message}` : ''
  return statusError('DIALOG_OPEN', `页面存在未处理的 ${type} 弹窗${msg}`, { dialog })
}

function waitForDialog(state) {
  if (state.dialog) return { promise: Promise.resolve(state.dialog), cancel: () => {} }
  let resolve
  const promise = new Promise(r => { resolve = r })
  state.dialogWaiters.add(resolve)
  return { promise, cancel: () => state.dialogWaiters.delete(resolve) }
}

function notifyDialog(state, dialog) {
  if (!state?.dialogWaiters?.size) return
  const waiters = [...state.dialogWaiters]
  state.dialogWaiters.clear()
  for (const fn of waiters) fn(dialog)
}

async function raceDialog(state, pending) {
  if (state.dialog) {
    pending.catch(() => {})
    return { dialog: state.dialog }
  }
  const waiter = waitForDialog(state)
  try {
    const res = await Promise.race([
      pending.then(value => ({ value })),
      waiter.promise.then(dialog => dialog ? { dialog } : pending.then(value => ({ value }))),
    ])
    if (res.dialog) pending.catch(() => {})
    return res
  } finally {
    waiter.cancel()
  }
}

function clearFocusEmulation(tabId, state) {
  if (!state?.focusEmulated || state.dialog) return
  state.focusEmulated = false
  void command(tabId, 'Emulation.setFocusEmulationEnabled', { enabled: false }).catch(() => {})
}

async function settleFocus(tabId, state) {
  if (state.dialog) return
  await raceDialog(state, command(tabId, 'Runtime.evaluate', { expression: '0' })).catch(() => {})
  if (state.dialog) return
  await new Promise(r => setTimeout(r, 25))
}

function dropState(tabId) {
  const state = attached.get(tabId)
  if (!state) return null
  attached.delete(tabId)
  notifyDialog(state, null)
  return state
}

async function connect(tabId) {
  let state = attached.get(tabId)
  if (!state) {
    state = {
      ready: chrome.debugger.attach({ tabId }, '1.3'),
      busy: 0,
      children: new Map(),
      dialog: null,
      dialogWaiters: new Set(),
      focusEmulated: false,
    }
    state.eventsReady = state.ready.then(() => command(tabId, 'Page.enable'))
    attached.set(tabId, state)
  }
  try { await (state.eventsReady ?? state.ready) }
  catch (e) {
    if (attached.get(tabId) === state) dropState(tabId)
    throw e
  }
  return state
}

export async function release(tabId) {
  const state = dropState(tabId)
  if (!state) return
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
    if (all || (!s.busy && !s.network && !s.console && !s.dialog && Date.now() - s.used > 30000)) tasks.push(release(id))
  }
  await Promise.all(tasks)
}

chrome.debugger.onDetach.addListener(({ tabId }) => dropState(tabId))
chrome.tabs.onRemoved.addListener(id => dropState(id))
chrome.debugger.onEvent.addListener((source, method, p) => {
  const { tabId } = source
  const state = attached.get(tabId)
  if (!state) return
  frameEvent(tabId, state, method, p)
  if (method === 'Page.javascriptDialogOpening') {
    state.dialog = { type: p.type, message: clipped(p.message, 400), defaultPrompt: clipped(p.defaultPrompt, 400), openedAt: Date.now() }
    notifyDialog(state, state.dialog)
  } else if (method === 'Page.javascriptDialogClosed') {
    state.dialog = null
    clearFocusEmulation(tabId, state)
  }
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
    if (state.dialog) throw dialogOpenError(state.dialog)
    state.console = []
    try { await command(tabId, 'Runtime.enable') }
    catch (e) { delete state.console; throw e }
  }
  if (action === 'stop' && state.console) {
    if (state.dialog) throw dialogOpenError(state.dialog)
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
      case 'cdp': {
        if (request.method === 'Page.handleJavaScriptDialog') {
          const prev = state.dialog
          const out = await command(tabId, request.method, request.params) ?? {}
          if (state.dialog === prev) state.dialog = null
          clearFocusEmulation(tabId, state)
          return out
        }
        if (state.dialog) throw dialogOpenError(state.dialog)
        if (request.method === 'Emulation.setFocusEmulationEnabled') state.focusEmulated = Boolean(request.params?.enabled)
        const res = await raceDialog(state, command(tabId, request.method, request.params))
        if (res.dialog) throw dialogOpenError(res.dialog)
        if (request.method === 'Emulation.setFocusEmulationEnabled' && request.params?.enabled) {
          await settleFocus(tabId, state)
          if (state.dialog) throw dialogOpenError(state.dialog)
        }
        return res.value ?? {}
      }
      case 'sequence': {
        if (state.dialog) throw dialogOpenError(state.dialog)
        const results = []
        for (const [method, params] of request.steps) {
          if (method === 'Emulation.setFocusEmulationEnabled') state.focusEmulated = Boolean(params?.enabled)
          const res = await raceDialog(state, command(tabId, method, params))
          if (res.dialog) return { dialog: res.dialog, results }
          results.push(res.value ?? {})
          if (method === 'Emulation.setFocusEmulationEnabled' && params?.enabled) {
            await settleFocus(tabId, state)
            if (state.dialog) return { dialog: state.dialog, results }
          }
        }
        return results
      }
      case 'boxModels': {
        if (state.dialog) throw dialogOpenError(state.dialog)
        const ids = Array.isArray(request.backendNodeIds) ? request.backendNodeIds : []
        const results = new Array(ids.length).fill(null)
        const chunkSize = 32
        for (let i = 0; i < ids.length; i += chunkSize) {
          if (state.dialog) throw dialogOpenError(state.dialog)
          const slice = ids.slice(i, i + chunkSize)
          const batch = await Promise.all(slice.map(id =>
            id > 0 ? command(tabId, 'DOM.getBoxModel', { backendNodeId: id }).catch(() => null) : Promise.resolve(null)
          ))
          for (let j = 0; j < batch.length; j++) results[i + j] = batch[j]
        }
        return results
      }
      case 'network': return await network(state, request, (method, params) => command(tabId, method, params))
      case 'frames': {
        if (state.dialog) throw dialogOpenError(state.dialog)
        const res = await raceDialog(state, frameList(tabId, state))
        if (res.dialog) throw dialogOpenError(res.dialog)
        return res.value
      }
      case 'frameCommand': {
        if (state.dialog) throw dialogOpenError(state.dialog)
        const res = await raceDialog(state, frameCommand(tabId, state, request))
        if (res.dialog) throw dialogOpenError(res.dialog)
        return res.value
      }
      case 'console': return await watchConsole(tabId, state, request)
      case 'dialog': {
        if (request.action === 'status') return { open: Boolean(state.dialog), ...(state.dialog ? { dialog: state.dialog } : {}) }
        if (!['accept', 'dismiss'].includes(request.action)) throw statusError('UNKNOWN_OPERATION', '不支持的弹窗操作')
        const prev = state.dialog
        try {
          await command(tabId, 'Page.handleJavaScriptDialog', { accept: request.action === 'accept', promptText: request.promptText })
        } catch (error) {
          if (/dialog|prompt|modal/i.test(error?.message ?? '')) throw statusError('NO_DIALOG', '当前没有打开的网页弹窗')
          throw error
        }
        if (state.dialog === prev) state.dialog = null
        clearFocusEmulation(tabId, state)
        return { handled: true, decision: request.action, ...(state.dialog ? { nextDialog: state.dialog } : {}) }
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
