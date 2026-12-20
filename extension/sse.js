// Incremental UTF-8 parser for text/event-stream sent through fetch or XHR.
// CDP can split multibyte characters, line endings and individual events across packets.
export class EventReader {
  constructor(emit) {
    this.emit = emit
    this.reset()
  }

  reset(discard = false) {
    this.decoder = new TextDecoder()
    this.line = ''
    this.cr = false
    this.discard = discard
    this.overflow = false
    this.event = ''
    this.data = ''
  }

  feed(encoded) {
    if (!encoded) return
    if (encoded.length > 1400000) throw new RangeError('stream chunk limit')
    const bytes = Uint8Array.from(atob(encoded), c => c.charCodeAt(0))
    this.feedText(this.decoder.decode(bytes, { stream: true }))
  }

  feedText(text) {
    for (const char of text) {
      const paired = this.cr && char === '\n'
      this.cr = char === '\r'
      if (paired) continue
      if (this.cr || char === '\n') {
        this.finishLine()
        this.line = ''
      } else if (this.line.length < 16400) this.line += char
      else this.overflow = true
    }
  }

  finishLine() {
    if (!this.line) {
      if (!this.discard && (this.data || this.overflow)) this.emit(this.event, this.overflow ? undefined : this.data.slice(0, -1))
      this.discard = this.overflow = false
      this.event = this.data = ''
      return
    }
    if (this.discard || this.overflow || this.line.startsWith(':')) return
    const colon = this.line.indexOf(':')
    const field = colon < 0 ? this.line : this.line.slice(0, colon)
    const value = colon < 0 ? '' : this.line.slice(colon + 1).replace(/^ /, '')
    if (field === 'event') this.event = value
    if (field === 'data') {
      if (this.data.length + value.length > 16384) this.overflow = true
      else this.data += value + '\n'
    }
  }
}

// Buffered data precedes any notifications that arrived while the command was in flight.
export class FetchStreams {
  active = new Map()
  unavailable = 0

  clear() {
    this.unavailable = 0
    this.issue = undefined
    for (const stream of this.active.values()) {
      if (stream.pending) { stream.skipBuffer = true; stream.pending = []; stream.size = 0 }
      const reader = stream.reader
      reader.reset(!!(stream.pending || reader.line || reader.data || reader.event || reader.overflow || reader.discard))
    }
  }

  async start(requestId, send, emit) {
    if (this.active.size >= 16) { this.issue = 'capacity'; this.unavailable++; return }
    const stream = { reader: new EventReader(emit), pending: [], size: 0 }
    this.active.set(requestId, stream)
    try {
      let bufferedData
      try { ({ bufferedData } = await send('Network.streamResourceContent', { requestId })) }
      catch (error) {
        // Chrome rejects starting a stream after a fast response has already completed.
        if (!/already finished loading/i.test(error.message)) throw error
        const { body, base64Encoded } = await send('Network.getResponseBody', { requestId })
        if (this.active.get(requestId) !== stream || stream.skipBuffer) return
        if (base64Encoded || body.length > 1024 * 1024) throw new RangeError('stream fallback limit')
        stream.reader.feedText(body)
        return
      }
      if (this.active.get(requestId) !== stream) return
      if (!stream.skipBuffer) stream.reader.feed(bufferedData)
      for (const packet of stream.pending) stream.reader.feed(packet)
      stream.pending = null
      if (stream.finished) this.active.delete(requestId)
    } catch (error) {
      if (this.active.get(requestId) === stream) {
        this.issue = error instanceof RangeError ? 'capacity' : 'unavailable'
        this.unavailable++
      }
    } finally {
      if (stream.pending && this.active.get(requestId) === stream) this.active.delete(requestId)
    }
  }

  receive(id, chunk) {
    const stream = this.active.get(id)
    if (!stream || !chunk) return
    try {
      if (!stream.pending) stream.reader.feed(chunk)
      else {
        stream.size += chunk.length
        if (stream.size > 1400000 || stream.pending.length >= 256) throw new RangeError('stream backlog')
        stream.pending.push(chunk)
      }
    } catch { this.active.delete(id); this.issue = 'capacity'; this.unavailable++ }
  }

  finish(id) {
    const stream = this.active.get(id)
    if (stream?.pending) stream.finished = true
    else this.active.delete(id)
  }
}
