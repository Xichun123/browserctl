// Embedded DOM helpers evaluated inside Chrome via Runtime.evaluate / Runtime.callFunctionOn.
// Only JSON-serialized arguments are passed in; selector/text inputs are strictly data.
const __BCTL_DOM = (function() {
  const internal = location.protocol === 'chrome:';
  function query(selector) {
    const hits = [];
    function visit(root) {
      for (const hit of root.querySelectorAll(selector)) hits.push(hit);
      for (const el of root.querySelectorAll('*')) if (el.shadowRoot) visit(el.shadowRoot);
    }
    visit(document);
    return hits;
  }
  function hasShadow(el) {
    if (el.shadowRoot) return true;
    for (const n of el.querySelectorAll('*')) if (n.shadowRoot) return true;
    return false;
  }
  function text(el) {
    if (!el) return '';
    if (!hasShadow(el)) return el.innerText ?? el.textContent ?? '';
    const lines = [];
    function visit(node) {
      if (node.nodeType === Node.TEXT_NODE) {
        const value = node.data.replace(/\s+/g, ' ').trim();
        if (!value) return;
        const parent = node.parentElement ?? node.getRootNode().host;
        if (parent?.checkVisibility({ visibilityProperty: true, opacityProperty: true })) lines.push(value);
        return;
      }
      if (!(node instanceof Element) || node.matches('style,script,template,noscript,textarea,input,option,svg')) return;
      if (node instanceof HTMLSlotElement) {
        for (const child of node.assignedNodes({ flatten: true })) visit(child);
      } else {
        for (const child of (node.shadowRoot ?? node).childNodes) visit(child);
      }
    }
    visit(el);
    return lines.join('\n');
  }
  function scroll(delta) {
    if (internal) {
      const vertical = Boolean(delta.top);
      let pane, best = 0;
      for (const n of query('*')) {
        const extent = vertical ? n.scrollHeight - n.clientHeight : n.scrollWidth - n.clientWidth;
        if (extent < 1 || !n.checkVisibility({ visibilityProperty: true, opacityProperty: true })) continue;
        const overflow = getComputedStyle(n)[vertical ? 'overflowY' : 'overflowX'];
        if (n !== document.scrollingElement && !['auto', 'scroll'].includes(overflow)) continue;
        const r = n.getBoundingClientRect();
        const area = Math.max(0, Math.min(r.right, innerWidth) - Math.max(r.left, 0)) *
          Math.max(0, Math.min(r.bottom, innerHeight) - Math.max(r.top, 0));
        if (area > best) { pane = n; best = area; }
      }
      if (pane) {
        pane.scrollBy({ ...delta, behavior: 'instant' });
        return { x: pane.scrollLeft, y: pane.scrollTop };
      }
    }
    window.scrollBy({ ...delta, behavior: 'instant' });
    return { x: scrollX, y: scrollY };
  }
  return { query, text, scroll };
})();
