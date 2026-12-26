// Chrome keeps session storage in this profile's memory and restricts it to
// trusted extension contexts by default. Only this worker writes the selection.
const KEY = 'pickerStash'
const LIMIT = 12
const encoder = new TextEncoder()
const bytes = value => encoder.encode(JSON.stringify(value)).length
const nonempty = value => typeof value === 'string' && value.trim().length > 0
const busy = '正在写入 Pi 草稿，请等待确认后再操作。'
const changed = '暂存内容已变化，请核对选择后再操作。'

export class PickError extends Error {}

function batch(sender, payload) {
  if (!payload || payload.url !== sender.url) throw new PickError('网址已变化，请核对选择后再操作。')
  const { url, elements } = payload
  if (!Array.isArray(elements) || !elements.length || elements.length > LIMIT ||
      !elements.every(el => nonempty(el?.tag) && typeof el.text === 'string' && nonempty(el.selector))) {
    throw new PickError('引用格式无效，请选择 1 到 12 个网页元素。')
  }
  return { tab: String(sender.tab.id), documentId: sender.documentId, payload: { url, elements } }
}

// Keep batches in pick order for undo, even when revisiting an earlier source.
// Group only for display, copy or delivery. Never expose the routing metadata to a page.
function grouped(batches) {
  const groups = []
  for (const { tab, documentId, payload: { url, elements } } of batches) {
    const source = groups.find(g => g.tab === tab && g.documentId === documentId && g.payload.url === url)
    if (source) source.payload.elements.push(...elements)
    else groups.push({ tab, documentId, payload: { url, elements: [...elements] } })
  }
  return groups
}

function status({ revision, batches }) {
  const count = batches.reduce((n, b) => n + b.payload.elements.length, 0)
  return { ok: true, revision, count, pages: grouped(batches).length }
}

async function read() {
  const data = await chrome.storage.session.get(KEY)
  return data[KEY] ?? { revision: '', batches: [] }
}

async function save(batches) {
  const state = { revision: batches.length ? crypto.randomUUID() : '', batches }
  if (bytes(state) > 1024 * 1024) throw new PickError('暂存内容超过 1 MiB，请减少选择或复制完整内容。')
  if (batches.length) await chrome.storage.session.set({ [KEY]: state })
  else await chrome.storage.session.remove(KEY)
  return status(state)
}

export class Stash {
  tail = Promise.resolve()
  sending = false

  async handle({ type, revision, payload }, sender, send) {
    // Serialize the entire read/check/write, not just the write. A failing
    // operation must still release the next request from another tab.
    const previous = this.tail
    const gate = Promise.withResolvers()
    this.tail = gate.promise
    await previous
    try {
      if (this.sending && type !== 'pick.status') throw new PickError(busy)
      const state = await read()
      if (type === 'pick.status') return status(state)
      if (type === 'roam.send' && revision === undefined) revision = ''
      if (state.revision !== revision) throw new PickError(changed)
      const { batches } = state
      if (type === 'pick.clear') return await save([])
      if (type === 'pick.undo') {
        const last = batches.at(-1)?.payload.elements
        if (!last) return status(state)
        last.pop()
        if (!last.length) batches.pop()
        return await save(batches)
      }
      if (type === 'pick.stash' || payload !== undefined) batches.push(batch(sender, payload))
      const { count } = status(state)
      if (!count || count > LIMIT) throw new PickError('暂存和本页合计可选择 1 到 12 个网页元素。')
      if (type === 'pick.stash') return await save(batches)
      const groups = grouped(batches)
      if (type === 'pick.copy') return { ok: true, groups: groups.map(g => g.payload) }
      if (type !== 'roam.send') throw new PickError('不支持此选择操作。')
      if (groups.reduce((total, g) => total + bytes(g.payload), 0) > 96 * 1024) {
        throw new PickError('引用超过 96 KiB，请减少选择或复制完整内容。')
      }
      // Release the queue immediately so status stays available and other
      // actions fail promptly instead of executing after an ambiguous timeout.
      return this.deliver(revision, groups, send)
    } finally { gate.resolve() }
  }

  async deliver(revision, groups, send) {
    if (!revision) return send(groups)
    this.sending = true
    try {
      const result = await send(groups)
      if (result.ok) {
        try {
          if ((await read()).revision === revision) await chrome.storage.session.remove(KEY)
        } catch {
          throw new PickError('已写入 Pi 草稿，但无法确认暂存已清空。请检查暂存，勿重复发送。')
        }
      }
      return result
    } finally { this.sending = false }
  }
}
