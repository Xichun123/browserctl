package dom

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed js/dom.js
var BaseDOMJS string

//go:embed js/mac_extensions.js
var MacExtensionsJS string

// Call builds a self-invoking JS expression passing base DOM helper + JSON-serialized args.
func Call(fnBody string, args ...any) string {
	if args == nil {
		args = []any{}
	}
	b, _ := json.Marshal(args)
	return fmt.Sprintf("(function(){ %s return (%s)(__BCTL_DOM, ...%s); })()", BaseDOMJS, fnBody, string(b))
}

// Method builds a functionDeclaration for Runtime.callFunctionOn where `this` is the target element.
func Method(fnBody string) string {
	return fmt.Sprintf("function(...args){ %s return (%s).call(this, __BCTL_DOM, ...args); }", BaseDOMJS, fnBody)
}

// MacExtensionsScript wraps the embedded JXA helper for osascript -l JavaScript.
func MacExtensionsScript() string {
	return MacExtensionsJS + "\nfunction run(argv) { return JSON.stringify(extensionPage(macAccessibility(), JSON.parse(argv[0]))); }\n"
}

// InspectPageFn inspects document readiness, challenge detection, visibility/text conditions (case-insensitive by default unless exact=true), and viewport.
const InspectPageFn = `function(dom, condition, value, offset, limit, monitor, exact) {
  const title = document.title;
  const url = location.href;
  const heading = document.querySelector('h1, [role="heading"]')?.innerText?.trim() || '';
  const challenge = /^(?:just a moment[. …]*|attention required!.*cloudflare|verify (?:that )?you(?: are|'re) (?:a )?human\b.*|are you a robot\??|human verification|安全验证|人机验证|请完成人机验证|请验证您是人类.*)$/i;
  const blocked = challenge.test(title.trim()) || challenge.test(heading) ||
    Boolean(document.querySelector('#challenge-running, #challenge-stage, form#challenge-form [name="cf-turnstile-response"]'));
  let matched = false;
  let text, total, excerpt;
  const all = limit || condition === 'text' ? dom.text(document.body) : '';
  if (condition === 'ready') matched = location.protocol === 'chrome:' ? document.readyState === 'complete' : document.readyState !== 'loading';
  if (condition === 'url') matched = url.includes(value);
  if (condition === 'text') {
    const hay = exact ? all : all.toLowerCase();
    const needle = exact ? String(value || '') : String(value || '').toLowerCase();
    const pos = needle ? hay.indexOf(needle) : -1;
    matched = pos >= 0;
    if (matched) {
      const s = Math.max(0, pos - 40);
      const e = Math.min(all.length, pos + needle.length + 180);
      excerpt = all.slice(s, e).replace(/\s+/g, ' ').trim();
    }
  }
  if (condition === 'visible' || condition === 'hidden') {
    const visible = [...dom.query(value)].some(el =>
      el.getClientRects().length && el.checkVisibility({ visibilityProperty: true, opacityProperty: true }));
    matched = condition === 'visible' ? visible : !visible;
  }
  if (limit) {
    text = all.slice(offset, offset + limit);
    total = all.length;
  }
  const isHTML = !document.contentType || /html/i.test(document.contentType);
  const mainEl = isHTML ? document.querySelector('main, [role="main"]') : null;
  const mainLen = mainEl ? (mainEl.innerText || '').trim().length : (all ? all.trim().length : (document.body?.innerText?.trim().length || 0));
  const hasArticle = Boolean(mainEl && mainEl.querySelector('article'));
  const hasSpinner = isHTML && Boolean((mainEl || document.body)?.querySelector('[role="progressbar"], [aria-busy="true"], [data-testid="empty_state_spinner"]'));
  const settled = !isHTML || (
    document.readyState === 'complete' && (
      (title.trim().length > 0 && hasArticle && mainLen > 200) ||
      (!hasSpinner && (title.trim().length > 0 || mainLen > 120) && (!mainEl || mainLen > 120 || Boolean(mainEl.querySelector('article, table, form, h1, h2, pre'))))
    )
  );
  const viewport = { width: innerWidth, height: innerHeight, scale: devicePixelRatio, scrollX, scrollY };
  const controls = monitor ? JSON.stringify(Array.from(dom.query(
    'input[type=checkbox],input[type=radio],select,details,[aria-checked],[aria-expanded],[aria-selected]'),
    el => [el.id, el.checked, el.open, el.getAttribute('aria-checked'), el.getAttribute('aria-expanded'),
      el.getAttribute('aria-selected'), el.options ? Array.from(el.options, o => o.selected) : undefined])) : undefined;
  return { url, title, controls, viewport, origin: performance.timeOrigin, focused: !document.hidden && document.hasFocus(),
    ready: document.readyState, blocked, matched, text, total, excerpt, settled, hasSpinner, mainLen };
}`

// SnapshotExtrasFn collects visible <select> option values AND compact table/list structure hints
// (with ready-to-pass extract selectors & pagination next selector) in a single Runtime.evaluate!
const SnapshotExtrasFn = `function(dom) {
  const clean = s => String(s || '').replace(/\s+/g, ' ').trim();
  const vis = el => Boolean(el && el.checkVisibility?.({ visibilityProperty: true, opacityProperty: true }));
  const selects = [];
  for (const sel of dom.query('select')) {
    if (!vis(sel)) continue;
    let label = '';
    if (sel.id) {
      const lbl = document.querySelector('label[for="' + CSS.escape(sel.id) + '"]');
      if (lbl) label = clean(lbl.innerText || lbl.textContent);
    }
    if (!label) {
      const p = sel.closest('label');
      if (p) label = clean(p.innerText || p.textContent);
    }
    if (!label) label = sel.getAttribute('aria-label') || sel.name || sel.id || '';
    const opts = Array.from(sel.options).slice(0, 30).map(o => ({
      value: o.value,
      label: clean(o.textContent).slice(0, 80),
      ...(o.selected ? { selected: true } : {}),
      ...(o.disabled ? { disabled: true } : {}),
    }));
    selects.push({ label: clean(label), name: sel.name || '', id: sel.id || '', options: opts });
  }

  let nextSelector = '';
  const nextCand = document.querySelector('a[rel="next"], #next-page, #next, a.next, button.next') ||
    Array.from(document.querySelectorAll('a[href], button')).find(el =>
      vis(el) && /^(next|next page|下一页|下页|›|»)$/i.test(clean(el.innerText || el.textContent)));
  if (nextCand && vis(nextCand) && !nextCand.matches(':disabled,[aria-disabled=true]')) {
    if (nextCand.id) nextSelector = '#' + CSS.escape(nextCand.id);
    else if (nextCand.getAttribute('rel') === 'next') nextSelector = 'a[rel="next"]';
    else if (nextCand.classList?.length) nextSelector = nextCand.tagName.toLowerCase() + '.' + CSS.escape(nextCand.classList[0]);
  }

  const structures = [];
  const tables = dom.query('table').filter(vis).slice(0, 3);
  for (const tbl of tables) {
    const bodyRows = Array.from(tbl.querySelectorAll('tbody tr')).filter(vis);
    const allRows = bodyRows.length >= 2 ? bodyRows : Array.from(tbl.rows).slice(1).filter(vis);
    if (allRows.length < 2) continue;
    const first = allRows[0];
    let rowSel = bodyRows.length >= 2 ? 'tbody tr' : 'table tr';
    if (first.classList?.length) {
      const cls = first.classList[0];
      const clsSel = 'tr.' + CSS.escape(cls);
      if (tbl.querySelectorAll(clsSel).length >= allRows.length) rowSel = clsSel;
    }
    const headers = Array.from(tbl.querySelectorAll('thead th, tr:first-child th')).map(h => clean(h.innerText || h.textContent));
    const fields = {};
    const sample = {};
    const cells = Array.from(first.cells);
    for (let i = 0; i < cells.length && i < 12; i++) {
      const cell = cells[i];
      if (cell.querySelector('button') && !cell.classList?.length) continue;
      let key = '';
      let sel = '';
      if (cell.classList?.length) {
        key = cell.classList[0];
        sel = '.' + CSS.escape(cell.classList[0]);
      } else {
        key = (headers[i] || ('col' + (i + 1))).toLowerCase().replace(/[^a-z0-9_\u4e00-\u9fa5]+/g, '_').replace(/^_|_$/g, '') || ('col' + (i + 1));
        sel = 'td:nth-child(' + (i + 1) + ')';
      }
      if (!fields[key]) {
        fields[key] = sel;
        sample[key] = clean(cell.innerText || cell.textContent).slice(0, 60);
      }
    }
    if (Object.keys(fields).length > 0) {
      const entry = { kind: 'table', rows: allRows.length, rowSelector: rowSel, fields, sample };
      if (nextSelector) entry.nextSelector = nextSelector;
      structures.push(entry);
    }
  }
  return { selects, structures };
}`

// LocateFn finds a single element matching CSS selector (returning element or match count).
const LocateFn = `function(dom, selector) {
  const hits = dom.query(selector);
  return hits.length === 1 ? hits[0] : hits.length;
}`

// ExactTextFn finds the innermost visible element with exact normalized text.
const ExactTextFn = `function(dom, text) {
  const clean = s => s?.trim().replace(/\s+/gu, ' ');
  const value = clean(text);
  const matches = [...dom.query('*')].filter(el => el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) && clean(dom.text(el)) === value);
  const hits = matches.filter(el => !matches.some(other => other !== el && el.contains(other)));
  return hits.length === 1 ? hits[0] : hits.length;
}`

// PrepareFn runs with the target Element as `this` to validate visibility, hit-testing, focus, clear, select, read, clip, scroll.
const PrepareFn = `function(dom, kind, data, origin, url, frame) {
  const el = this;
  if (window !== top && !frame) return { error: 'FRAME_UNSUPPORTED' };
  if (!el.isConnected || !(el instanceof Element) || performance.timeOrigin !== origin || location.href !== url)
    return { error: 'STALE_REF' };
  if (kind === 'read') {
    const text = dom.text(el);
    return { text: text.slice(data.offset, data.offset + data.limit), total: text.length };
  }
  if (kind === 'clip') {
    const { x, y, width, height } = el.getBoundingClientRect();
    if (!el.checkVisibility() || !width || !height) return { error: 'NOT_VISIBLE' };
    return { x: x + scrollX, y: y + scrollY, width, height, scale: 1 };
  }
  if (el.matches(':disabled, [aria-disabled=true]') || el.closest('[inert]')) return { error: 'DISABLED' };
  if (kind === 'upload') return el.matches('input[type=file]') && !!el.webkitdirectory === data.directory &&
    (data.count === 1 || el.multiple) ? {} : { error: 'WRONG_CONTROL' };
  if (kind === 'uploaded') return { files: el.files.length };
  if (kind === 'clear') {
    const init = { bubbles: true, composed: true, inputType: 'deleteContentBackward' };
    if (!el.dispatchEvent(new InputEvent('beforeinput', { ...init, cancelable: true }))) return { error: 'DISABLED' };
    if (el.isContentEditable) el.replaceChildren();
    else {
      const prototype = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(prototype, 'value').set.call(el, '');
    }
    el.dispatchEvent(new InputEvent('input', init));
    return {};
  }
  if (kind === 'filled') {
    const actual = el.isContentEditable ? el.innerText : el.value;
    return { matched: data.append ? actual.endsWith(data.text) : actual === data.text, value: String(actual ?? '').slice(0, 200) };
  }
  if (!el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) return { error: 'NOT_VISIBLE' };
  if (kind !== 'drag') el.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' });
  if (kind === 'scroll') {
    el.scrollBy({ ...data, behavior: 'instant' });
    return { x: el.scrollLeft, y: el.scrollTop };
  }
  if (kind === 'select' || kind === 'option') {
    if (!(el instanceof HTMLSelectElement)) return { error: 'WRONG_CONTROL' };
    const option = [...el.options].find(o => o.value === data && !o.matches(':disabled'));
    if (!option) return { error: 'OPTION_NOT_FOUND' };
    if (kind === 'option') return {};
    el.value = data;
    el.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return { selected: el.value === data, value: el.value, label: (option.textContent || '').trim().slice(0, 80) };
  }
  if (kind === 'press' || kind === 'fill') {
    if (kind === 'fill' && (el.readOnly || !(el.isContentEditable || el.matches('textarea, input:not([type]), input:is([type=text],[type=email],[type=tel],[type=search],[type=password],[type=url],[type=number])'))))
      return { error: 'WRONG_CONTROL' };
    el.focus({ preventScroll: true });
    if (el.getRootNode().activeElement !== el) return { error: 'FOCUS_FAILED' };
    if (kind === 'fill') {
      if (el.isContentEditable) {
        const selection = getSelection();
        selection.selectAllChildren(el);
        if (data) selection.collapseToEnd();
        return { prior: Boolean(el.textContent) };
      }
      if (data) {
        try { el.setSelectionRange(el.value.length, el.value.length); }
        catch { return { error: 'WRONG_CONTROL' }; }
      } else el.select();
      return { prior: Boolean(el.value) };
    }
    return {};
  }
  const checkHit = () => {
    const r = el.getBoundingClientRect();
    const x = (Math.max(0, r.left) + Math.min(innerWidth, r.right)) / 2;
    const y = (Math.max(0, r.top) + Math.min(innerHeight, r.bottom)) / 2;
    if (!r.width || !r.height || x < 0 || y < 0 || x >= innerWidth || y >= innerHeight) return { error: 'NOT_VISIBLE' };
    const hit = document.elementFromPoint(x, y);
    const hosts = [];
    for (let root = el.getRootNode(); root?.host; root = root.host.getRootNode()) hosts.push(root.host);
    if (!hit || !(hit === el || el.contains(hit) || hosts.includes(hit))) {
      const blocker = hit && { tag: hit.tagName?.toLowerCase(), id: hit.id || undefined,
        role: hit.getAttribute?.('role') || undefined, text: (hit.innerText || hit.textContent || '').trim().slice(0, 160) };
      return { error: 'OBSCURED', blocker };
    }
    return { x, y };
  };
  let pt = checkHit();
  if (pt.error === 'OBSCURED' && kind !== 'drag') {
    el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
    pt = checkHit();
  }
  return pt;
}`

const ExtractDOMFn = `function(dom, kind, target, fields) {
  const visible = el => el?.checkVisibility?.({ visibilityProperty: true, opacityProperty: true }) && el.getClientRects().length;
  const clean = value => String(value ?? '').replace(/\s+/gu, ' ').trim();
  const safeQueryAll = (selector, label) => {
    try { return [...dom.query(selector)]; }
    catch { throw new Error('INVALID_SELECTOR: ' + label + ' 选择器 "' + selector + '" 无效'); }
  };
  const all = selector => safeQueryAll(selector, '--target').filter(visible);
  const attr = (el, value) => value === 'text' ? clean(el.innerText || el.textContent) : el.getAttribute(value) ?? '';
  if (kind === 'links') return all(target || 'a[href]').map(el => ({ text: clean(el.innerText), href: new URL(el.href, location.href).href, title: el.title || null }));
  if (kind === 'images') return all(target || 'img[src]').map(el => ({ src: new URL(el.currentSrc || el.src, location.href).href, alt: el.alt || '', title: el.title || null, width: el.naturalWidth || null, height: el.naturalHeight || null }));
  if (kind === 'list') return all(target || 'ul,ol').map(el => ({ ordered: el.matches('ol'), items: [...el.querySelectorAll(':scope > li')].map(item => clean(item.innerText)) }));
  if (kind === 'article') {
    const cleanLines = value => String(value ?? '')
      .replace(/\r\n?/g, '\n')
      .split('\n')
      .map(line => line.replace(/[^\S\n]+/gu, ' ').trim())
      .join('\n')
      .replace(/\n{3,}/g, '\n\n')
      .trim();
    const pickBest = sel => all(sel).map(el => ({ el, text: cleanLines(el.innerText) })).sort((a, b) => b.text.length - a.text.length);
    let selected = null;
    if (target) {
      selected = pickBest(target)[0] || null;
    } else {
      const articles = pickBest('article');
      const mains = pickBest('main,[role="main"]');
      const mainBest = mains[0] || null;
      if (articles.length === 1 && articles[0].text.length >= 120 && (!mainBest || articles[0].text.length >= mainBest.text.length * 0.4)) {
        selected = articles[0];
      } else if (mainBest && mainBest.text.length >= 80) {
        selected = mainBest;
      } else {
        selected = pickBest('body')[0] || mainBest || articles[0] || null;
      }
    }
    if (!selected) return { text: '', markdown: '' };
    const BT = String.fromCharCode(96);
    const SKIP = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'SVG', 'IFRAME', 'CANVAS', 'AUDIO', 'VIDEO']);
    const BLOCK = new Set(['ADDRESS', 'ARTICLE', 'ASIDE', 'BLOCKQUOTE', 'DD', 'DETAILS', 'DIALOG', 'DIV', 'DL', 'DT', 'FIELDSET', 'FIGCAPTION', 'FIGURE', 'FOOTER', 'FORM', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'HEADER', 'HGROUP', 'HR', 'LI', 'MAIN', 'NAV', 'OL', 'P', 'PRE', 'SECTION', 'SUMMARY', 'TABLE', 'UL']);
    const inlineClean = s => String(s ?? '').replace(/\s+/gu, ' ');
    const renderChildren = (node, ctx) => {
      let out = '';
      for (const child of node.childNodes) out += renderNode(child, ctx);
      return out;
    };
    const renderNode = (node, ctx) => {
      if (node.nodeType === 3) return inlineClean(node.nodeValue);
      if (node.nodeType !== 1) return '';
      const tag = node.tagName;
      if (SKIP.has(tag) || node.getAttribute('aria-hidden') === 'true' || !visible(node)) return '';
      if (tag === 'BR') return '\n';
      if (tag === 'HR') return '\n\n---\n\n';
      if (tag === 'PRE') {
        const raw = String(node.textContent ?? '').replace(/\r\n?/g, '\n').replace(/^\n+|\n+$/g, '');
        if (!raw.trim()) return '';
        const codeEl = node.querySelector('code') || node;
        const m = String(codeEl.className || '').match(/(?:lang|language)-([a-zA-Z0-9_+-]+)/);
        const lang = m ? m[1] : '';
        const fence = raw.includes(BT + BT + BT) ? BT + BT + BT + BT : BT + BT + BT;
        return '\n\n' + fence + lang + '\n' + raw + '\n' + fence + '\n\n';
      }
      if (tag === 'CODE') {
        const txt = clean(node.textContent);
        if (!txt) return '';
        const tick = txt.includes(BT) ? BT + BT + ' ' : BT;
        const endTick = txt.includes(BT) ? ' ' + BT + BT : BT;
        return tick + txt + endTick;
      }
      if (/^H[1-6]$/.test(tag)) {
        const lvl = Number(tag[1]);
        const txt = clean(renderChildren(node, ctx)).replace(/\s*[¶#]+$/, '').trim();
        return txt ? '\n\n' + '#'.repeat(lvl) + ' ' + txt + '\n\n' : '';
      }
      if (tag === 'A') {
        const rawText = clean(renderChildren(node, ctx));
        if (!rawText || rawText === '¶' || rawText === '#') return '';
        const rawHref = (node.getAttribute('href') || '').trim();
        if (!rawHref || rawHref.startsWith('#') || /^javascript:/i.test(rawHref)) return rawText;
        let href = rawHref;
        try { href = new URL(rawHref, location.href).href; } catch {}
        return href === rawText ? rawText : '[' + rawText + '](' + href + ')';
      }
      if (tag === 'STRONG' || tag === 'B') {
        const txt = clean(renderChildren(node, ctx));
        return txt ? '**' + txt + '**' : '';
      }
      if (tag === 'EM' || tag === 'I') {
        const txt = clean(renderChildren(node, ctx));
        return txt ? '*' + txt + '*' : '';
      }
      if (tag === 'BLOCKQUOTE') {
        const inner = renderChildren(node, ctx).trim();
        if (!inner) return '';
        return '\n\n' + inner.split('\n').map(l => '> ' + l.trim()).join('\n') + '\n\n';
      }
      if (tag === 'UL' || tag === 'OL') {
        const ordered = tag === 'OL';
        const indent = '  '.repeat(ctx.listDepth);
        let idx = 1;
        const items = [];
        for (const ch of node.children) {
          if (ch.tagName !== 'LI' || !visible(ch)) continue;
          const body = renderChildren(ch, { listDepth: ctx.listDepth + 1 }).replace(/^\n+|\n+$/g, '');
          if (!body.trim()) continue;
          const lines = body.split('\n');
          if (/^\s*(?:- |\d+\.\s)/.test(lines[0])) {
            items.push(lines.join('\n'));
          } else {
            const prefix = ordered ? (idx++ + '. ') : '- ';
            items.push(indent + prefix + lines[0].trim() + (lines.length > 1 ? '\n' + lines.slice(1).map(l => l.trim() ? (l.startsWith('  ') ? l : indent + '  ' + l.trim()) : '').join('\n') : ''));
          }
        }
        return items.length ? '\n\n' + items.join('\n') + '\n\n' : '';
      }
      if (tag === 'TABLE') {
        const rows = [...node.rows].map(r => [...r.cells].map(c => clean(c.innerText).replace(/\|/g, '\\|'))).filter(r => r.some(Boolean));
        if (!rows.length) return '';
        const cols = Math.max(...rows.map(r => r.length));
        const pad = r => Array.from({ length: cols }, (_, i) => r[i] || '');
        const hdr = '| ' + pad(rows[0]).join(' | ') + ' |';
        const sep = '| ' + Array.from({ length: cols }, () => '---').join(' | ') + ' |';
        const body = rows.slice(1).map(r => '| ' + pad(r).join(' | ') + ' |');
        return '\n\n' + [hdr, sep, ...body].join('\n') + '\n\n';
      }
      const inner = renderChildren(node, ctx);
      if (BLOCK.has(tag)) {
        const trimmed = inner.trim();
        return trimmed ? '\n\n' + trimmed + '\n\n' : '';
      }
      return inner;
    };
    const normalizeMd = raw => {
      const lines = raw.replace(/\r\n?/g, '\n').split('\n');
      const out = [];
      let inCode = false;
      for (const line of lines) {
        if (line.trim().startsWith(BT + BT + BT)) {
          inCode = !inCode;
          out.push(line.trim());
          continue;
        }
        out.push(inCode ? line : line.replace(/[ \t]+$/g, ''));
      }
      return out.join('\n').replace(/\n{3,}/g, '\n\n').trim();
    };
    let md = '';
    try { md = normalizeMd(renderNode(selected.el, { listDepth: 0 })); } catch {}
    if (!md) md = selected.text;
    return { title: clean(document.title), text: selected.text, markdown: md };
  }
  const tables = all(target || 'table');
  if (kind === 'table') return tables.map(table => {
    const rows = [...table.rows].map(row => [...row.cells].map(cell => clean(cell.innerText)));
    const header = rows[0] ?? [];
    return { columns: header, rows: rows.slice(1), values: rows };
  });
  if (kind === 'rows') {
    const parseField = spec => {
      if (Array.isArray(spec)) return [String(spec[0] ?? '').trim(), spec[1] || 'text'];
      const s = String(spec ?? '').trim();
      const m = s.match(/^(.*?)@([a-zA-Z_][\w:-]*)$/);
      if (m && (!m[1].includes('[') || m[1].lastIndexOf('[') < m[1].lastIndexOf(']'))) {
        return [m[1].trim(), m[2]];
      }
      return [s, 'text'];
    };
    const isSelf = css => !css || css === '.' || css === ':scope';
    const rows = all(target);
    const specs = Object.entries(fields).map(([key, selector]) => {
      const [css, attribute] = parseField(selector);
      if (!isSelf(css)) {
        try { document.querySelector(css); }
        catch { throw new Error('INVALID_SELECTOR: 字段 "' + key + '" 的选择器 "' + css + '" 无效'); }
      }
      return [key, css, attribute];
    });
    return rows.map(row => Object.fromEntries(specs.map(([key, css, attribute]) => {
      const el = isSelf(css) ? row : (row.matches(css) ? row : row.querySelector(css));
      return [key, el ? attr(el, attribute) : null];
    })));
  }
  throw new Error('unknown extraction kind');
}`

const ViewportTextFn = `function() {
  const nodes = [...document.body.querySelectorAll('*')].filter(el => {
    const r = el.getBoundingClientRect();
    return r.width && r.height && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth &&
      el.checkVisibility({ visibilityProperty: true, opacityProperty: true });
  });
  const seen = new Set(), lines = [];
  for (const el of nodes) {
    const text = (el.innerText || '').replace(/\s+/gu, ' ').trim();
    if (text && !seen.has(text) && ![...el.children].some(child => (child.innerText || '').replace(/\s+/gu, ' ').trim() === text)) {
      seen.add(text); lines.push(text);
    }
  }
  return lines.join('\n');
}`

const ScrollStateFn = `function(dom, selector) {
  const el = selector ? dom.query(selector)[0] : document.scrollingElement;
  if (!el) return { end: true, top: 0, height: 0, viewport: 0 };
  const top = el === document.scrollingElement ? scrollY : el.scrollTop;
  const viewport = el === document.scrollingElement ? innerHeight : el.clientHeight;
  return { end: top + viewport >= el.scrollHeight - 4, top, height: el.scrollHeight, viewport };
}`

const TargetStateFn = `function(dom, selector) {
  const el = dom.query(selector)[0];
  if (!el) return null;
  return { text: (el.innerText || el.textContent || '').slice(0, 20000), html: el.outerHTML.slice(0, 20000), visible: el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) };
}`

const LoginStateFn = `function(dom, marker) {
  const shown = css => [...dom.query(css)].some(el => el.getClientRects().length && el.checkVisibility({ visibilityProperty: true, opacityProperty: true }));
  if (marker && shown(marker)) return { status: 'signed_in', evidence: 'marker' };
  if (shown('input[type=password]:not([autocomplete=new-password]), input[autocomplete=current-password]'))
    return { status: 'login_required', evidence: 'password_field', heuristic: true };
  if (/\/(login|signin|sign-in)(\/|$)/i.test(location.pathname) && shown('input[autocomplete=username],input[type=email]'))
    return { status: 'login_required', evidence: 'login_form', heuristic: true };
  return { status: 'unknown', evidence: marker ? 'marker_missing' : 'none' };
}`
