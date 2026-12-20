// Shared by the service worker and the local client for unpacked extensions.
function fail(code, message) {
  throw Object.assign(new Error(message), { code })
}

export function selectExtension(items, target) {
  const key = target.toLowerCase()
  const byId = /^[a-p]{32}$/.test(key)
  const matches = items.filter(item => byId ? item.id === key : item.name.toLowerCase() === key)
  if (!matches.length) fail('NOT_FOUND', '没有匹配的扩展，请核对完整名称或 ID')
  if (matches.length > 1) fail('AMBIGUOUS_TARGET', '同名扩展不止一个，请指定唯一 ID')
  return matches[0]
}

export function filterExtensions(items, filter = '') {
  const key = filter.toLowerCase()
  return items.filter(item => item.name.toLowerCase().includes(key) || item.id.includes(key))
}

export async function manageExtensions({ operation, value, filter, dryRun }, api = chrome) {
  const { management, runtime } = api
  function describe(ext) {
    const { id, name, version, enabled, installType, mayDisable, mayEnable, disabledReason } = ext
    return { id, name, version, enabled, installType, mayDisable, mayEnable, disabledReason,
      self: id === runtime.id, reloadable: id === runtime.id || installType === 'development' }
  }
  async function open(id) {
    const url = 'chrome://extensions/' + (id ? '?id=' + id : '')
    if (dryRun) return { url, dispatched: false, outcome: 'preview' }
    const win = await api.windows.create({ url, focused: false, incognito: false })
    return { url, window: win.id, dispatched: true, outcome: 'dispatched' }
  }
  if (operation === 'open' && !value) return open()
  const entries = (await management.getAll()).filter(e => e.type === 'extension')
  if (operation === 'list') return { items: filterExtensions(entries, filter).map(describe) }
  const ext = selectExtension(entries, value)
  const item = describe(ext)
  if (operation === 'info') return { item: { ...item, description: ext.description, hasOptions: !!ext.optionsUrl } }
  if (operation === 'permissions') {
    const warnings = await management.getPermissionWarningsById(ext.id)
    return { item, permissions: ext.permissions, hostPermissions: ext.hostPermissions, warnings }
  }
  if (operation === 'open') return { item, ...await open(ext.id) }
  if (operation === 'reload') {
    if (!item.self) fail('UNSUPPORTED_OPERATION', 'Chrome 原生接口仅能重载 Browserctl 自身')
    // The caller must send the response before unloading this worker.
    return { item, dispatched: !dryRun, outcome: dryRun ? 'preview' : 'dispatched' }
  }
  if (!['enable', 'disable'].includes(operation)) fail('UNKNOWN_OPERATION', '不支持此扩展管理操作')
  const desired = operation === 'enable'
  const before = ext.enabled
  if (before === desired) return { item, before, desired, dispatched: false, outcome: 'unchanged' }
  if (item.self) fail('UNSUPPORTED_OPERATION', '停用 Browserctl 会断开连接，请在扩展管理页操作')
  if ((desired ? ext.mayEnable : ext.mayDisable) === false) fail('PERMISSION_DENIED', 'Chrome 不允许更改此扩展的状态')
  if (dryRun) return { item, before, desired, dispatched: false, outcome: 'preview' }
  try { await management.setEnabled(ext.id, desired) }
  catch (e) {
    if (/user gesture|user interaction|confirmation/i.test(e.message)) fail('NEEDS_HUMAN', 'Chrome 要求本人确认扩展权限')
    throw e
  }
  const current = await management.get(ext.id).catch(() => null)
  if (current?.enabled !== desired) fail('RESULT_UNKNOWN', '操作已发出，但未能核对扩展开关状态')
  return { item: describe(current), before, desired, dispatched: true, outcome: 'observed' }
}
