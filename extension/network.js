import { safeURL, safeHeaders, safePost, safeMessage, safeText } from './privacy.js'
import { FetchStreams } from './sse.js'

const CAPACITY = 300
const MAX_TEXT = 8 * 1024 * 1024
const options = { maxTotalBufferSize: 32 * 1024 * 1024, maxResourceBufferSize: MAX_TEXT, maxPostDataSize: 32768 }
const failure = (code, message) => Object.assign(new Error(message), { code })

// This state is owned by a single debugger attachment. stop/clear/detach discard it.
export class NetworkLog {
  constructor(send) {
    this.send = send
    this.streams = new FetchStreams()
    this.clear()
  }

  clear() {
    this.streams.clear()
    this.rows = new Map()
    this.messages = []
    this.dropped = this.droppedMessages = 0
  }

  add(p, entry) {
    const id = p.requestId
    const prev = this.rows.get(id)
    if (prev) this.rows.delete(id) // Chrome reuses the id across redirects. Retain only the final hop.
    this.rows.set(id, { id, time: p.wallTime ?? Date.now() / 1000, started: p.timestamp,
      ...(p.redirectResponse ? { redirects: (prev?.redirects ?? 0) + 1 } : {}), ...entry })
    if (this.rows.size > CAPACITY) {
      this.rows.delete(this.rows.keys().next().value)
      this.dropped++
    }
  }

  push(message) {
    this.messages.push(message)
    if (this.messages.length > CAPACITY) { this.messages.shift(); this.droppedMessages++ }
  }

  record(method, p) {
    if (method === 'Network.dataReceived') return this.streams.receive(p.requestId, p.data)
    if (method === 'Network.loadingFinished' || method === 'Network.loadingFailed') this.streams.finish(p.requestId)
    if (method === 'Network.requestWillBeSent') {
      const r = p.request
      const requestHeaders = safeHeaders(r.headers)
      this.add(p, { url: safeURL(r.url).slice(0, 4096), method: r.method, type: p.type,
        requestHeaders, ...safePost(r, requestHeaders['content-type']) })
      return
    }
    if (method === 'Network.webSocketCreated') {
      this.add(p, { url: safeURL(p.url).slice(0, 4096), method: 'GET', type: 'WebSocket' })
      return
    }
    const row = this.rows.get(p.requestId)
    // A long-lived connection can outlive clear(), eviction or the start of observation.
    const streaming = ['Network.eventSourceMessageReceived', 'Network.webSocketFrameSent', 'Network.webSocketFrameReceived'].includes(method)
    if (!row && !streaming) return
    switch (method) {
      case 'Network.webSocketWillSendHandshakeRequest':
        row.started = p.timestamp
        row.time = p.wallTime
        row.requestHeaders = safeHeaders(p.request.headers)
        break
      case 'Network.webSocketHandshakeResponseReceived':
      case 'Network.responseReceived': {
        const r = p.response
        const responseHeaders = safeHeaders(r.headers)
        Object.assign(row, { status: r.status, mime: responseHeaders['content-type'] || safeHeaders({ 'content-type': r.mimeType })['content-type'],
          type: p.type ?? row.type, protocol: r.protocol, responseHeaders })
        if (row.mime === 'text/event-stream' && ['Fetch', 'XHR'].includes(row.type)) {
          const { id, type } = row
          void this.streams.start(id, this.send, (event, data) => this.push({ id, type: 'EventSource', transport: type,
            time: Date.now() / 1000, direction: 'received', event: safeText(event || 'message').slice(0, 100), ...safeMessage(data) }))
        }
        break
      }
      case 'Network.webSocketFrameError':
        row.error = 'failed'
        break
      case 'Network.loadingFailed':
      case 'Network.loadingFinished':
      case 'Network.webSocketClosed':
        if (p.errorText) row.error = /^net::ERR_\w+$/.test(p.errorText) ? p.errorText : 'failed'
        if (p.encodedDataLength != null) row.bytes = p.encodedDataLength
        if (row.started != null) row.durationMs = Math.max(0, Math.round((p.timestamp - row.started) * 1000))
        row.finished = true
        break
      case 'Network.eventSourceMessageReceived':
      case 'Network.webSocketFrameSent':
      case 'Network.webSocketFrameReceived': {
        const sse = method === 'Network.eventSourceMessageReceived'
        const message = { id: p.requestId, type: sse ? 'EventSource' : 'WebSocket',
          time: row?.started == null ? Date.now() / 1000 : row.time + p.timestamp - row.started,
          direction: method === 'Network.webSocketFrameSent' ? 'sent' : 'received' }
        if (sse) {
          message.transport = 'EventSource'
          message.event = safeText(p.eventName || 'message').slice(0, 100)
        }
        if (!sse && p.response.opcode !== 1) Object.assign(message, { binary: true, omitted: true })
        else Object.assign(message, safeMessage(sse ? p.data : p.response.payloadData))
        this.push(message)
        break
      }
    }
  }
}

export async function network(state, { action, id }, send) {
  const alreadyRecording = Boolean(state.network)
  if (action === 'start' && !state.network) {
    state.network = new NetworkLog(send)
    try { await send('Network.enable', options) } catch (e) { delete state.network; throw e }
  }
  if (action === 'stop' && state.network) {
    delete state.network
    await send('Network.disable')
  }
  const log = state.network
  if (action === 'start') return { recording: !!log, alreadyRecording, streams: true, requestDetails: true, since: Date.now() / 1000 }
  if (action === 'stop') return { recording: !!log, streams: true, requestDetails: true }
  if (!log) throw failure('NOT_RECORDING', '请先执行 network start')
  if (action === 'clear') { log.clear(); return { cleared: true } }
  if (action === 'messages') return { messages: log.messages, dropped: log.droppedMessages, streamsUnavailable: log.streams.unavailable, streamIssue: log.streams.issue }
  if (action === 'list') {
    const items = Array.from(log.rows.values(), ({ started, requestHeaders, responseHeaders, post, ...row }) => row)
    return { items, recording: true, streams: true, requestDetails: true, dropped: log.dropped, now: Date.now() / 1000 }
  }
  const row = log.rows.get(id)
  if (!row) throw failure('NOT_FOUND', '未找到网络请求，请重新 list')
  if (action === 'metadata') {
    const { started, ...info } = row
    return info
  }
  if (action === 'body') {
    if (!row.finished || row.error || row.mime === 'text/event-stream' || ['WebSocket', 'EventSource'].includes(row.type)) return { bodyUnavailable: true }
    try {
      const { body, base64Encoded } = await send('Network.getResponseBody', { requestId: id })
      if (row !== log.rows.get(id) || base64Encoded) return { bodyUnavailable: true }
      if (body.length > MAX_TEXT) return { tooLarge: true }
      return { body }
    } catch { return { bodyUnavailable: true } }
  }
  throw failure('UNKNOWN_OPERATION', '不支持该网络命令')
}
