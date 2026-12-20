// Chrome represents same-process frames as contexts, and remote frames as
// debugger sessions. Keep child session IDs private to this tab's attachment.
const params = { autoAttach: true, waitForDebuggerOnStart: false, flatten: true, filter: [{ type: 'iframe', exclude: false }] }
const command = (tabId, sessionId, method, data = {}) =>
  chrome.debugger.sendCommand(sessionId ? { tabId, sessionId } : { tabId }, method, data)

export function frameEvent(tabId, state, method, p) {
  if (!state.children) return
  if (method === 'Target.attachedToTarget' && p.targetInfo.type === 'iframe') {
    state.children.set(p.targetInfo.targetId, p.sessionId)
    void command(tabId, p.sessionId, 'Target.setAutoAttach', params).catch(() => {})
  } else if (method === 'Target.detachedFromTarget') {
    for (const [id, sid] of state.children) if (sid === p.sessionId) state.children.delete(id)
  }
}

export async function frameList(tabId, state) {
  if (!state.children) {
    state.children = new Map()
    try { await command(tabId, null, 'Target.setAutoAttach', params) }
    catch (e) { delete state.children; throw e }
  }
  const rows = new Map()
  const add = (tree, owner) => {
    const { id, parentId, name, url } = tree.frame
    if (!rows.has(id) || id === owner) rows.set(id, { id, parentId, name, url, owner })
    for (const child of tree.childFrames ?? []) add(child, owner)
  }
  add((await command(tabId, null, 'Page.getFrameTree')).frameTree, null)
  for (const [owner, sid] of state.children) {
    try { add((await command(tabId, sid, 'Page.getFrameTree')).frameTree, owner) }
    catch { /* A removed child will not be addressable. */ }
  }
  return [...rows.values()]
}

export async function frameCommand(tabId, state, { owner, method, params }) {
  const session = state.children?.get(owner)
  if (!session) throw Object.assign(new Error('框架连接已失效'), { code: 'STALE_FRAME' })
  return await command(tabId, session, method, params) ?? {}
}
