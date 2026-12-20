// Embedded macOS JavaScript for Automation (JXA) helper for chrome://extensions/.
function macAccessibility() {
  const se = Application('System Events');
  const chrome = se.processes.byName('Google Chrome');
  const read = (fn, fallback = null) => { try { return fn(); } catch { return fallback; } };
  const role = el => read(() => el.role(), '');
  const subrole = el => read(() => el.subrole(), '');
  const title = el => read(() => el.title(), '') || '';
  const desc = el => read(() => el.description(), '') || '';
  const value = el => read(() => el.value(), null);
  const url = el => read(() => el.attributes.byName('AXURL').value(), '') || '';
  const domId = el => read(() => el.attributes.byName('AXDOMIdentifier').value(), '') || '';
  const domClasses = el => read(() => el.attributes.byName('AXDOMClassList').value(), []) || [];
  const enabled = el => read(() => el.enabled(), true);
  const children = el => read(() => el.uiElements(), []) || [];
  const press = el => el.actions.byName('AXPress').perform();
  const focus = el => { try { el.focused = true; } catch {} };
  const label = el => (title(el) || desc(el) || String(value(el) ?? '')).trim();
  function walk(root, visit, limit = 8000) {
    const stack = [root]; let count = 0;
    while (stack.length && count < limit) {
      const node = stack.pop(); count++;
      if (visit(node) === false) return;
      const list = children(node);
      for (let i = list.length - 1; i >= 0; i--) stack.push(list[i]);
    }
  }
  function first(root, test) { let hit = null; walk(root, n => { if (test(n)) { hit = n; return false; } }); return hit; }
  function all(root, test) { const hits = []; walk(root, n => { if (test(n)) hits.push(n); }); return hits; }
  return { chrome, read, role, subrole, title, desc, value, url, domId, domClasses, enabled, children, press, focus, label, walk, first, all, delay };
}

function extensionPage(ax, req) {
  const op = req.operation, val = req.value, filter = req.filter, dryRun = req.dryRun;
  const fail = (code, message, hint, details = {}) => ({ error: { code, message, hint, ...details } });
  if (!ax.read(() => ax.chrome.exists(), false))
    return fail('BRIDGE_UNAVAILABLE', 'Google Chrome 未运行', '请先打开 Chrome', { dispatched: false });
  const windows = ax.read(() => ax.chrome.windows(), []) || [];
  const pages = [];
  for (const w of windows) {
    const web = ax.first(w, n => ax.role(n) === 'AXWebArea' && /^chrome:\/\/extensions\/?/i.test(ax.url(n)));
    if (web) pages.push({ window: w, web, url: ax.url(web) });
  }
  if (!pages.length)
    return fail('NOT_FOUND', '没有窗口当前停留在 chrome://extensions/', '先运行 browserctl extensions open', { dispatched: false });
  if (pages.length > 1)
    return fail('AMBIGUOUS_TARGET', '多个 Chrome 窗口同时选中了扩展管理页', '仅保留一个窗口停留在 chrome://extensions/', { dispatched: false });
  const { web, url } = pages[0];
  const findButton = nameRe => ax.first(web, n => ax.role(n) === 'AXButton' && nameRe.test(ax.label(n)));
  const findToggle = nameRe => ax.first(web, n => (ax.role(n) === 'AXCheckBox' || ax.subrole(n) === 'AXSwitch') && nameRe.test(ax.label(n)));

  const devToggle = findToggle(/developer mode|开发者模式/i);
  const pinToggle = findToggle(/pin new|固定新扩展/i);
  const developer = devToggle ? Boolean(ax.value(devToggle)) : null;
  const pinNew = pinToggle ? Boolean(ax.value(pinToggle)) : null;

  if (op === 'settings') return { url, developer, pinNew };
  if (op === 'developer' || op === 'pin-new') {
    const toggle = op === 'developer' ? devToggle : pinToggle;
    if (!toggle) return fail('NOT_FOUND', '未找到对应开关', '确认扩展管理页已加载完成', { dispatched: false });
    const desired = val === 'on';
    const before = Boolean(ax.value(toggle));
    if (before === desired) return { url, before, desired, dispatched: false, outcome: 'unchanged' };
    if (dryRun) return { url, before, desired, dispatched: false, outcome: 'preview' };
    ax.press(toggle);
    ax.delay(0.25);
    const after = Boolean(ax.value(toggle));
    return { url, before, desired, after, dispatched: true, outcome: after === desired ? 'observed' : 'dispatched' };
  }
  if (op === 'back') {
    const btn = findButton(/^back$|返回/i);
    if (!btn) return fail('NOT_FOUND', '未找到返回按钮', '确认当前位于扩展详情页', { dispatched: false });
    if (dryRun) return { url, dispatched: false, outcome: 'preview' };
    ax.press(btn);
    return { url, dispatched: true, outcome: 'dispatched' };
  }
  if (op === 'update' || op === 'pack' || op === 'load-unpacked') {
    const map = { update: /update|更新/i, pack: /pack extension|打包扩展/i, 'load-unpacked': /load unpacked|加载已解压/i };
    const btn = findButton(map[op]);
    if (!btn) return fail('NOT_FOUND', '未找到操作按钮（可能需先开启开发者模式）', '检查 chrome://extensions/ 开发者模式', { dispatched: false });
    if (dryRun) return { url, button: ax.label(btn), dispatched: false, outcome: 'preview' };
    ax.press(btn);
    return { url, button: ax.label(btn), dispatched: true, outcome: 'dispatched', needsHuman: op !== 'update' };
  }
  if (op === 'search') {
    const field = ax.first(web, n => ax.role(n) === 'AXTextField' || ax.subrole(n) === 'AXSearchField');
    if (!field) return fail('NOT_FOUND', '未找到搜索框', '确认当前在扩展列表页', { dispatched: false });
    if (dryRun) return { url, query: val, dispatched: false, outcome: 'preview' };
    ax.focus(field);
    field.value = String(val ?? '');
    return { url, query: val, dispatched: true, outcome: 'dispatched' };
  }
  const cards = ax.all(web, n => ax.domClasses(n).includes('card') || ax.domId(n).length === 32);
  const items = cards.map(card => {
    const id = ax.domId(card);
    const heading = ax.first(card, n => ax.role(n) === 'AXHeading' || ax.domId(n) === 'name');
    const name = heading ? ax.label(heading) : '';
    const toggle = ax.first(card, n => ax.role(n) === 'AXCheckBox' || ax.subrole(n) === 'AXSwitch');
    return { card, id, name, enabled: toggle ? Boolean(ax.value(toggle)) : null };
  }).filter(x => x.name || x.id);
  if (op === 'list') {
    const q = String(filter || '').toLowerCase();
    return { url, developer, pinNew, items: items.filter(x => !q || x.name.toLowerCase().includes(q) || x.id.includes(q)).map(({ card, ...rest }) => rest) };
  }
  const key = String(val || '').toLowerCase();
  const hits = items.filter(x => x.id === key || x.name.toLowerCase() === key);
  if (!hits.length) return fail('NOT_FOUND', '未在当前页面找到匹配的扩展卡片', '先用 extensions list --via ui 检查', { dispatched: false });
  if (hits.length > 1) return fail('AMBIGUOUS_TARGET', '找到多个同名扩展卡片，请指定完整 ID', '', { dispatched: false });
  const target = hits[0];
  if (op === 'enable' || op === 'disable') {
    const toggle = ax.first(target.card, n => ax.role(n) === 'AXCheckBox' || ax.subrole(n) === 'AXSwitch');
    if (!toggle) return fail('NOT_FOUND', '未找到该扩展的开关', '', { dispatched: false });
    const desired = op === 'enable';
    const before = Boolean(ax.value(toggle));
    if (before === desired) return { item: { id: target.id, name: target.name, enabled: before }, before, desired, dispatched: false, outcome: 'unchanged' };
    if (dryRun) return { item: { id: target.id, name: target.name, enabled: before }, before, desired, dispatched: false, outcome: 'preview' };
    ax.press(toggle);
    ax.delay(0.25);
    const after = Boolean(ax.value(toggle));
    return { item: { id: target.id, name: target.name, enabled: after }, before, desired, after, dispatched: true, outcome: after === desired ? 'observed' : 'dispatched' };
  }
  const btnMap = { reload: /reload|重新加载/i, details: /details|详情/i, remove: /remove|移除/i };
  const btn = ax.first(target.card, n => ax.role(n) === 'AXButton' && btnMap[op]?.test(ax.label(n)));
  if (!btn) return fail('NOT_FOUND', '未找到对应操作按钮', '', { dispatched: false });
  if (dryRun) return { item: { id: target.id, name: target.name }, button: ax.label(btn), dispatched: false, outcome: 'preview' };
  ax.press(btn);
  return { item: { id: target.id, name: target.name }, button: ax.label(btn), dispatched: true, outcome: 'dispatched', needsHuman: op === 'remove' };
}
