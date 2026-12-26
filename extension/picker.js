// Injected on demand into Chrome's isolated world for this document only.
(() => {
  if (globalThis.browserctlPicker?.isConnected) {
    globalThis.browserctlPicker.resumeSelection?.()
    return true
  }
  globalThis.browserctlNotice?.remove()
  if (!/^https?:$/.test(location.protocol) || !document.documentElement) return false

  const host = document.createElement('div')
  host.popover = 'manual'
  host.style.cssText = `all: initial !important; position: fixed !important; inset: 0 !important;
    display: block !important; margin: 0 !important; padding: 0 !important; border: 0 !important;
    background: transparent !important; pointer-events: none !important; overflow: visible !important`
  const root = host.attachShadow({ mode: 'closed' })
  const sheet = new CSSStyleSheet()
  sheet.replaceSync(`
    :host { color-scheme: light dark; }
    * { box-sizing: border-box; }
    .shield { position: fixed; inset: 0; pointer-events: auto; cursor: crosshair; user-select: none; }
    .box { position: fixed; outline: 2px solid #1464ff; outline-offset: -1px; border-radius: 3px;
      background: #1464ff18; box-shadow: 0 0 0 2px #ffffffba; pointer-events: none; }
    .hover { outline: 2px dashed #1266f5; }
    .number { position: absolute; bottom: 100%; left: -1px; min-width: 20px; padding: 0 4px; text-align: center;
      background: #134ecc; color: white; font: 600 13px/20px system-ui; border-radius: 4px 4px 0 0; }
    .below .number { top: 100%; bottom: auto; border-radius: 0 0 4px 4px; }
    .panel { position: fixed; bottom: 16px; left: 50%; transform: translateX(-50%); width: min(520px, 100vw - 20px);
      display: flex; flex-direction: column; max-height: calc(100dvh - 32px); overflow: auto; overscroll-behavior: contain;
      padding: 6px; pointer-events: auto; color-scheme: light dark; direction: ltr;
      --line: light-dark(#dde3eb, #515663); --accent: light-dark(#1754c7, #9ac4ff);
      border: 1px solid var(--line); border-radius: 15px; color: light-dark(#182033, #f4f6fa);
      background: light-dark(white, #21242b); box-shadow: 0 4px 18px #09152f25, 0 1px 4px #09152f1c;
      font: 500 14px/1.5 -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; }
    .top { bottom: auto; top: 16px; }
    .row, .tools, .actions, .heading { display: flex; align-items: center; gap: 4px; }
    .row, .tools { flex-wrap: wrap; }
    .tools, .summary { flex: 1; }
    .summary { display: grid; line-height: 18px; min-width: 80px; }
    .summary small { color: light-dark(#52627c, #b5c1da); font-size: 11px; margin: 0 6px; line-height: 15px; }
    .summary small:empty { display: none; }
    .tools[hidden], .actions[hidden] { display: none; }
    .panel.browse { width: min(472px, 100vw - 20px); }
    .panel.confirm { width: min(390px, 100vw - 20px); }
    .panel.done { width: fit-content; max-width: calc(100vw - 20px); }
    .panel.done .notice { font-size: 14px; }
    .separator { flex: none; height: 20px; width: 1px; background: var(--line); margin: 0 2px; }
    .tools, .actions { white-space: nowrap; }
    .actions { flex-wrap: wrap; }
    .tools .clear.warn { background: light-dark(#fde9e7, #5a282f); color: light-dark(#a02520, #ffcbc7); }
    .stash, .resume { color: var(--accent); font-weight: 600; }
    .resume { background: light-dark(#eff4ff, #303c53); }
    .tools .cancel.icon { min-width: 32px; height: 36px; padding: 0; display: inline-flex; align-items: center; justify-content: center; font-size: 20px; line-height: 1; font-weight: 400; }
    .actions .copy { padding-inline: 11px; }
    .tools button { padding-inline: 8px; }
    .row { justify-content: space-between; }
    .sources { font-size: 12px; color: light-dark(#52627c, #b5c1da); margin: 5px 6px; overflow-wrap: anywhere; }
    .sources:empty { display: none; }
    .count { margin: 0 6px; font-variant-numeric: tabular-nums; white-space: nowrap; }
    button { border: 0; border-radius: 9px; font: inherit; color: inherit; background: transparent;
      padding: 7px 10px; min-width: 36px; min-height: 36px; cursor: pointer; }
    button:enabled:hover { background: light-dark(#edf2fa, #3b4351); }
    button:disabled { opacity: .5; cursor: default; }
    button:focus-visible { outline: 2px solid light-dark(#1551b5, #8cc0ff); outline-offset: 1px; }
    .move { font: 18px/1 system-ui; }
    .copy, .retry { color: var(--accent); background: light-dark(#eff4ff, #303c53); padding-inline: 14px; }
    .copy:enabled:hover, .retry:enabled:hover, .resume:enabled:hover { background: light-dark(#dde8ff, #3c4d6b); }
    .roam, .back { min-width: 90px; font-weight: 600; }
    .back { color: var(--accent); }
    .roam { color: white; background: #195dde; }
    .roam:enabled:hover { background: #144cbf; }
    .drafts { order: -1; padding: 6px 4px 10px; margin-bottom: 6px; border-bottom: 1px solid var(--line); }
    .top .drafts { order: 1; padding-block: 10px 6px; margin-block: 6px 0; border: 0; border-top: 1px solid var(--line); }
    .heading { margin: 0 6px; justify-content: space-between; }
    .detail { margin: 3px 6px 0; overflow-wrap: anywhere; color: light-dark(#536279, #c2cce0); font-size: 13px; }
    .targets { margin-top: 6px; max-height: min(40dvh, 254px); overflow: auto; overscroll-behavior: contain; }
    .targets:empty { display: none; }
    .target { display: flex; align-items: center; gap: 10px; width: 100%; min-height: 42px;
      padding: 8px; text-align: left; overflow-wrap: anywhere; }
    .target:focus-visible { outline-offset: -2px; }
    .target::before { content: ''; flex: none; width: 14px; height: 11px; border: 1.5px solid var(--accent);
      border-radius: 5px 5px 5px 1px; }
    @media (max-width: 550px) {
      .row { flex-direction: column; align-items: stretch; gap: 6px; }
      .actions button { flex: 1; }
      .separator { display: none; }
      .tools { gap: 2px; }
      .actions { gap: 6px; }
      .panel:not(.confirm) .stash { flex-grow: 1; }
    }
    @media (max-width: 370px) {
      .tools button { padding-inline: 5px; }
      .tools .move { min-width: 28px; }
      .actions button, .actions .copy { padding-inline: 6px; min-width: 54px; }
      .summary { min-width: 73px; }
      .count, .summary small { margin: 0 3px; }
    }
    .notice { margin: 4px 10px; text-align: center; font-size: 13px; }
    .notice:empty, [hidden] { display: none; }
    textarea { display: block; width: 100%; font: 13px/1.5 system-ui; height: min(180px, 34vh);
      padding: 8px; border: 1px solid #8996ac; border-radius: 8px; resize: vertical; }
  `)
  root.adoptedStyleSheets = [sheet]

  function add(parent, tag, name, text = '') {
    const node = document.createElement(tag)
    if (tag === 'button') node.type = 'button'
    node.className = name
    node.textContent = text
    parent.append(node)
    return node
  }
  const shield = add(root, 'div', 'shield')
  const highlights = add(root, 'div', 'highlights')
  const hover = add(root, 'div', 'box hover')
  hover.hidden = true
  const panel = add(root, 'div', 'panel')
  panel.lang = 'zh-CN'
  const row = add(panel, 'div', 'row')
  row.setAttribute('role', 'toolbar')
  row.setAttribute('aria-label', '选择网页元素')
  const tools = add(row, 'div', 'tools')
  const move = add(tools, 'button', 'move')
  tools.setAttribute('role', 'group')
  tools.setAttribute('aria-label', '选择与暂存')
  const summary = add(tools, 'span', 'summary')
  summary.setAttribute('role', 'status')
  const count = add(summary, 'span', 'count')
  const subtotal = add(summary, 'small', 'subtotal')
  const resume = add(tools, 'button', 'resume', '继续选择')
  const clear = add(tools, 'button', 'clear', '清空')
  const undo = add(tools, 'button', 'undo', '撤销')
  const cancel = add(tools, 'button', 'cancel', '取消')
  const divider = add(row, 'span', 'separator')
  divider.setAttribute('role', 'separator')
  divider.setAttribute('aria-orientation', 'vertical')
  const actions = add(row, 'div', 'actions')
  actions.setAttribute('role', 'group')
  actions.setAttribute('aria-label', '浏览与引用')
  const stash = add(actions, 'button', 'stash', '暂存并浏览')
  const copy = add(actions, 'button', 'copy', '复制')
  const roam = add(actions, 'button', 'roam', '引用到 Pi')
  const back = add(actions, 'button', 'back', '返回选择')
  const drafts = add(panel, 'div', 'drafts')
  back.hidden = drafts.hidden = true
  const heading = add(drafts, 'div', 'heading')
  const title = add(heading, 'strong', '', '选择 Pi 会话')
  const retry = add(heading, 'button', 'retry', '重试')
  const detail = add(drafts, 'div', 'detail')
  detail.setAttribute('role', 'status')
  const sources = add(drafts, 'div', 'sources')
  const targets = add(drafts, 'div', 'targets')
  const notice = add(panel, 'div', 'notice')
  notice.setAttribute('role', 'status')
  const manual = add(panel, 'textarea', '')
  manual.hidden = manual.readOnly = true
  manual.setAttribute('aria-label', '待复制的元素信息')
  const listeners = new AbortController()
  const selected = new Map()
  const limit = 12
  let pointer, frame, menu, copying = false, sending = false
  let saved = { count: 0, pages: 0, revision: '' }
  let browsing = false, confirming = false, saving = false, ready = false, statusRequest = 0
  const total = () => saved.count + selected.size
  const busy = () => copying || sending || saving

  const fields = 'input,textarea,select,[contenteditable]:not([contenteditable="false" i]),[role=textbox],[role=searchbox]'
  const interactive = fields + ',a[href],button,label,summary,[role=button],[role=link],[role=tab]'
  const password = 'input[type=password i],[autocomplete~="current-password" i],[autocomplete~="new-password" i]'

  // The shield receives the click, including over iframes and submit buttons.
  // Hit-test beneath it without changing the page's styles or dispatching input.
  function hit(x, y) {
    const el = document.elementsFromPoint(x, y).find(node => node !== host)
    if (!el || el === document.body || el === document.documentElement) return null
    return el.closest(interactive) || el.closest('svg') || el
  }

  function locate(el) {
    const parts = []
    for (let node = el; node && node !== document.documentElement; node = node.parentElement) {
      if (/^[a-zA-Z][\w-]{0,47}$/.test(node.id) && document.querySelectorAll('#' + node.id).length === 1) {
        parts.unshift('#' + node.id)
        break
      }
      let index = 1
      for (let prev = node.previousElementSibling; prev; prev = prev.previousElementSibling) {
        if (prev.localName === node.localName) index++
      }
      parts.unshift(`${CSS.escape(node.localName)}:nth-of-type(${index})`)
    }
    return parts.join(' > ')
  }

  function selectionText(el, style) {
    if (el.closest(password) || (style.webkitTextSecurity && style.webkitTextSecurity !== 'none')) return ''
    if (el instanceof HTMLInputElement) {
      if (['hidden', 'file', 'password'].includes(el.type)) return ''
      if (['checkbox', 'radio'].includes(el.type)) return el.getAttribute('aria-label') || ''
      return el.value
    }
    if (el instanceof HTMLTextAreaElement) return el.value
    if (el instanceof HTMLSelectElement) return [...el.selectedOptions].map(option => option.label).join('\n')

    // Selecting a container includes its visible labels, not other fields' contents.
    if (!el.querySelector(fields)) return el.innerText || el.getAttribute('aria-label') || el.getAttribute('alt') || ''
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
    const parts = []
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const parent = node.parentElement
      if (node.data.trim() && !parent.closest(fields) && parent.checkVisibility({ visibilityProperty: true })) {
        parts.push(node.data.trim())
      }
    }
    return parts.join(' ')
  }

  // Only collect attributes useful for identifying the selected element. In
  // particular, never serialize the markup, default value or private app state.
  const identity = ['id', 'class', 'name', 'type', 'role', 'title', 'alt', 'placeholder', 'for', 'href',
    'src', 'aria-label', 'aria-labelledby', 'aria-describedby', 'aria-expanded', 'aria-checked',
    'aria-selected', 'aria-disabled', 'disabled', 'readonly', 'required', 'data-testid', 'data-test']
  function describe(el) {
    const style = getComputedStyle(el)
    const text = selectionText(el, style)
    const attributes = {}
    for (const name of identity) {
      const value = el.getAttribute(name)
      if (value !== null && !(name === 'src' && value.startsWith('data:'))) attributes[name] = value
    }
    if (el instanceof HTMLInputElement && ['checkbox', 'radio'].includes(el.type)) attributes.checked = el.checked
    const rect = el.getBoundingClientRect()
    const { color, backgroundColor, fontSize, fontWeight } = style
    return { tag: el.localName, text, selector: locate(el), attributes, width: Math.round(rect.width),
      height: Math.round(rect.height), color, backgroundColor, fontSize, fontWeight }
  }

  function position(box, el) {
    const rect = el?.getBoundingClientRect()
    box.hidden = !rect?.width || !rect.height
    if (box.hidden) return
    box.classList.toggle('below', rect.top < 22 && rect.bottom + 22 <= innerHeight)
    Object.assign(box.style, { left: rect.left + 'px', top: rect.top + 'px',
      width: rect.width + 'px', height: rect.height + 'px' })
  }
  function draw() {
    frame = 0
    let number = saved.count
    for (const [el, box] of selected) {
      if (!el.isConnected && !sending) {
        if (menu) closeMenu()
        box.remove()
        selected.delete(el)
        notice.textContent = '网页已更新，已移除失效的选择'
        continue
      }
      position(box, el)
      box.firstChild.textContent = String(++number)
    }
    const target = !browsing && !menu && pointer ? hit(pointer.clientX, pointer.clientY) : null
    position(hover, selected.has(target) ? null : target)
    const label = confirming ? '清空全部暂存？' : browsing ? `已暂存 ${number} 项` : number ? `已选 ${number} 项` : '点选网页元素'
    if (count.textContent !== label) count.textContent = label
    const detail = !saved.count ? '' : confirming ? `共 ${number} 项` :
      browsing ? (saved.pages > 1 ? `来自 ${saved.pages} 个页面` : '') : `含暂存 ${saved.count} 项`
    if (subtotal.textContent !== detail) subtotal.textContent = detail
    updateActions()
  }
  function updateActions() {
    const locked = busy() || !ready
    panel.classList.toggle('browse', browsing)
    panel.classList.toggle('confirm', confirming)
    actions.hidden = divider.hidden = confirming
    undo.hidden = !!menu || browsing
    undo.disabled = locked || !total()
    undo.title = selected.size ? '撤销本页最后一项' : '撤销最后一项暂存'
    stash.hidden = !!menu || browsing
    stash.disabled = locked || !total()
    stash.textContent = !selected.size && saved.count ? '返回浏览' : '暂存并浏览'
    resume.hidden = !browsing || !!menu || confirming
    clear.hidden = !browsing || !!menu
    clear.textContent = confirming ? '确认清空' : '清空'
    clear.classList.toggle('warn', confirming)
    clear.disabled = resume.disabled = locked
    copy.disabled = roam.disabled = locked || !total()
    back.disabled = retry.disabled = locked
    roam.hidden = !!menu
    back.hidden = drafts.hidden = !menu
    back.textContent = browsing ? '返回浏览' : '返回选择'
    cancel.disabled = busy()
    const icon = browsing && !confirming
    cancel.classList.toggle('icon', icon)
    cancel.textContent = icon ? '×' : '取消'
    cancel.title = confirming ? '取消清空' : saved.count ? '关闭并保留暂存' : '取消选择'
    cancel.setAttribute('aria-label', cancel.title)
    updateTabStops()
  }
  function updateTabStops(preferred) {
    const buttons = [...row.querySelectorAll('button')]
    const visible = buttons.filter(button => !button.disabled && !button.closest('[hidden]'))
    const first = visible.includes(preferred) ? preferred : visible.find(b => b === root.activeElement) || visible[0]
    for (const button of buttons) button.tabIndex = first === button ? 0 : -1
    return visible
  }
  row.onkeydown = event => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key) || event.altKey || event.metaKey) return
    const visible = updateTabStops()
    const index = visible.indexOf(event.target)
    if (index < 0) return
    event.preventDefault()
    event.stopPropagation()
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? visible.length - 1 :
      (index + (event.key === 'ArrowRight' ? 1 : -1) + visible.length) % visible.length
    updateTabStops(visible[next])
    visible[next].focus({ preventScroll: true })
  }
  function refresh() {
    if (!frame && !listeners.signal.aborted) frame = requestAnimationFrame(draw)
  }
  function resetFeedback() {
    manual.hidden = true
    manual.value = notice.textContent = ''
  }
  function toggle(el) {
    if (!el || menu || busy() || browsing) return
    resetFeedback()
    if (selected.has(el)) {
      selected.get(el).remove()
      selected.delete(el)
    } else if (total() < limit) {
      const box = add(highlights, 'div', 'box')
      add(box, 'span', 'number')
      selected.set(el, box)
    } else notice.textContent = `一次最多选择 ${limit} 项`
    cancelAnimationFrame(frame)
    draw()
  }
  function stop(message) {
    listeners.abort()
    menu = null
    cancelAnimationFrame(frame)
    resize.disconnect()
    dialogs.disconnect()
    selected.clear()
    delete globalThis.browserctlPicker
    delete host.resumeSelection
    if (!message) return host.remove()
    root.replaceChildren(panel)
    panel.replaceChildren(notice)
    panel.classList.add('done')
    panel.style.pointerEvents = 'none'
    notice.textContent = message
    globalThis.browserctlNotice = host
    setTimeout(() => {
      host.remove()
      if (globalThis.browserctlNotice === host) delete globalThis.browserctlNotice
    }, 1400)
  }
  function place(top) {
    panel.classList.toggle('top', top)
    move.textContent = top ? '↓' : '↑'
    move.title = top ? '移到底部' : '移到顶部'
    move.setAttribute('aria-label', move.title)
  }
  // A snapshot captures exactly what was picked before the user resumes browsing.
  function snapshot() {
    const elements = [...selected.keys()]
    if (elements.some(el => !el.isConnected)) {
      refresh()
      return null
    }
    return elements.length ? { url: location.href, elements: elements.map(describe) } : undefined
  }
  function mode(browse) {
    browsing = browse
    pointer = null
    confirming = false
    shield.hidden = highlights.hidden = browse
    resetFeedback()
    if (!mount()) return stop()
    draw()
  }
  async function request(message) {
    try {
      const result = await chrome.runtime.sendMessage(message)
      if (result) return result
    } catch { /* The extension may have been reloaded. */ }
    return { ok: false, error: '扩展连接已中断，请重新打开选择工具。' }
  }
  async function sync() {
    if (busy() || listeners.signal.aborted) return
    const seq = ++statusRequest
    const result = await request({ type: 'pick.status' })
    if (seq !== statusRequest || listeners.signal.aborted || busy()) return
    const changed = ready && result.ok && saved.revision !== result.revision
    ready = true
    if (result.ok) saved = result
    if (changed) {
      confirming = false
      if (menu) closeMenu()
      if (browsing && !saved.count) return stop()
      resetFeedback()
      notice.textContent = '暂存已更新，请核对后继续'
    }
    draw()
  }
  async function changeStore(type) {
    if (busy() || !ready) return
    const payload = type === 'pick.stash' ? snapshot() : undefined
    if (payload === null) return
    if (type === 'pick.stash' && !payload) return mode(true)
    saving = true
    statusRequest++
    resetFeedback()
    updateActions()
    const result = await request({ type, revision: saved.revision, payload })
    if (listeners.signal.aborted) return
    saving = false
    confirming = false
    if (!result.ok) {
      notice.textContent = result.error
      draw()
      return sync()
    }
    saved = result
    if (type === 'pick.clear') return stop('已清空暂存')
    if (type === 'pick.stash') {
      selected.clear()
      highlights.replaceChildren()
      return mode(true)
    }
    draw()
  }

  function closeMenu() {
    menu = null
    targets.replaceChildren()
    sources.textContent = ''
    updateActions()
    roam.focus({ preventScroll: true })
  }
  function showMenu(heading, message, canRetry = false) {
    targets.replaceChildren()
    sources.textContent = ''
    title.textContent = heading
    detail.textContent = message
    retry.hidden = !canRetry
  }
  async function openMenu(event) {
    if (!event.isTrusted || busy() || !total()) return
    resetFeedback()
    // A response may arrive after Back, Cancel or a second lookup.
    const current = menu = { url: location.href, revision: saved.revision }
    updateActions()
    showMenu('选择 Pi 会话', '正在查找可用会话…')
    back.focus({ preventScroll: true })
    refresh()
    const response = await request({ type: 'roam.targets' })
    if (menu !== current) return
    if (!Array.isArray(response?.targets) || !response.targets.length) {
      return showMenu('未连接到 Pi 会话', response?.error || '请在 Pi Roam 中打开一个会话，然后重试。', true)
    }
    showMenu('选择 Pi 会话', '点击会话写入草稿，不会自动发送消息。')
    if (saved.count) {
      const groups = await request({ type: 'pick.copy', revision: current.revision })
      if (menu !== current) return
      if (!groups.ok) {
        showMenu('暂存已变化', groups.error, true)
        return sync()
      }
      const pages = groups.groups.map(group => new URL(group.url).host + ' × ' + group.elements.length)
      if (selected.size) pages.push('当前选择 × ' + selected.size)
      sources.textContent = pages.join(' · ')
    }
    for (const { id, label } of response.targets) {
      const duplicate = response.targets.some(t => t.id !== id && t.label === label)
      const caption = duplicate ? label + ' · ' + id.slice(-4).toUpperCase() : label
      const target = add(targets, 'button', 'target', caption)
      target.onclick = event => send(event, current, id, caption)
    }
  }
  async function send(event, current, target, label) {
    if (!event.isTrusted || menu !== current || sending || copying) return
    if (current.url !== location.href && selected.size) {
      closeMenu()
      notice.textContent = '网址已变化，请核对选择后再引用'
      return
    }
    const payload = snapshot()
    if (payload === null || (!payload && !saved.count)) return
    const number = total()
    if (payload && new TextEncoder().encode(JSON.stringify(payload)).length > 96 * 1024) {
      return showMenu('引用超过 96 KiB', '请返回减少选择，或复制完整内容。')
    }
    sending = true
    showMenu('正在写入 Pi 草稿…', `${label} · 最多等待 15 秒`)
    updateActions()
    let timer, result
    try {
      // Only a positive acknowledgement means Pi actually inserted the draft.
      result = await Promise.race([
        chrome.runtime.sendMessage({ type: 'roam.send', target, payload,
          ...(saved.count ? { revision: current.revision } : {}) }),
        new Promise(resolve => { timer = setTimeout(resolve, 15000) }),
      ])
    } catch {
      // The channel can close after delivery. Never retry an ambiguous write.
    } finally {
      clearTimeout(timer)
      sending = false
    }
    if (menu !== current) return
    if (result?.ok === true) return stop(`已将 ${number} 项写入 Pi 草稿`)
    if (result?.ok === false && result.error) showMenu('未能确认写入', result.error)
    else showMenu('未收到 Pi 确认', '请先检查会话草稿，勿重复引用。')
    draw()
  }
  roam.onclick = retry.onclick = openMenu
  back.onclick = closeMenu
  move.onclick = () => place(!panel.classList.contains('top'))
  cancel.onclick = () => {
    if (confirming) {
      confirming = false
      return draw()
    }
    stop(saved.count ? '已保留暂存，可从扩展图标继续选择' : '')
  }
  undo.onclick = event => {
    if (!event.isTrusted || busy()) return
    if (selected.size) return toggle([...selected.keys()].at(-1))
    if (saved.count) void changeStore('pick.undo')
  }
  stash.onclick = event => {
    if (event.isTrusted) void changeStore('pick.stash')
  }
  resume.onclick = event => {
    if (event.isTrusted && !busy()) mode(false)
  }
  clear.onclick = event => {
    if (!event.isTrusted || busy()) return
    if (confirming) return changeStore('pick.clear')
    resetFeedback()
    confirming = true
    draw()
  }
  copy.onclick = async event => {
    if (!event.isTrusted || busy()) return
    if (menu) closeMenu()
    resetFeedback()
    const payload = snapshot()
    if (payload === null || (!payload && !saved.count)) return
    const number = total()
    copying = true
    updateActions()
    let groups = [payload]
    if (saved.count) {
      const result = await request({ type: 'pick.copy', revision: saved.revision, payload })
      if (!result.ok) {
        copying = false
        notice.textContent = result.error
        draw()
        return sync()
      }
      groups = result.groups
    }
    if (listeners.signal.aborted) return
    const text = groups.map(group => '网页元素引用\n' + JSON.stringify(group, null, 2)).join('\n\n')
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      if (listeners.signal.aborted) return
      copying = false
      notice.textContent = '无法自动复制，请右键复制下方内容'
      manual.value = text
      manual.hidden = false
      manual.focus({ preventScroll: true })
      manual.select()
      return draw()
    }
    if (saved.count) {
      const cleared = await request({ type: 'pick.clear', revision: saved.revision })
      if (!cleared.ok && !listeners.signal.aborted) return stop('已复制，暂存已变化，请重新核对')
    }
    if (!listeners.signal.aborted) stop(`已复制 ${number} 项，粘贴到对话即可`)
  }
  shield.onpointermove = event => { pointer = event; refresh() }
  shield.onpointerleave = () => { pointer = null; refresh() }
  shield.onmousedown = event => event.preventDefault()
  shield.onclick = event => {
    event.preventDefault()
    if (!event.isTrusted || sending) return
    if (menu) return closeMenu()
    toggle(hit(event.clientX, event.clientY))
  }
  // Scroll the container under the cursor if the page uses an inner scroll area.
  shield.addEventListener('wheel', event => {
    if (event.ctrlKey || event.deltaMode !== WheelEvent.DOM_DELTA_PIXEL) return
    const { deltaX, deltaY } = event
    for (let el = hit(event.clientX, event.clientY); el && el !== document.body; el = el.parentElement) {
      const style = getComputedStyle(el)
      if ((deltaY && el.scrollHeight > el.clientHeight && /auto|scroll/.test(style.overflowY)) ||
          (deltaX && el.scrollWidth > el.clientWidth && /auto|scroll/.test(style.overflowX))) {
        const { scrollTop, scrollLeft } = el
        el.scrollBy({ left: deltaX, top: deltaY, behavior: 'instant' })
        if (el.scrollTop !== scrollTop || el.scrollLeft !== scrollLeft) return event.preventDefault()
      }
    }
  }, { passive: false })
  for (const type of ['pointerdown', 'pointerup', 'mousedown', 'mouseup', 'click', 'dblclick', 'auxclick']) {
    root.addEventListener(type, event => event.stopPropagation())
  }
  const resize = new ResizeObserver(refresh)
  // Outside a native modal the toolbar is inert. Follow dialogs the user opens
  // while browsing, and verify the shield is on top before allowing selection.
  function mount() {
    if (host.matches(':popover-open')) host.hidePopover()
    const modal = document.elementFromPoint(innerWidth / 2, innerHeight / 2)?.closest('dialog:modal') ||
      [...document.querySelectorAll('dialog:modal')].at(-1)
    const parent = modal || document.documentElement
    if (!parent) return false
    if (host.parentElement !== parent) parent.append(host)
    try { host.showPopover() } catch { return false }
    dialogs.disconnect()
    if (modal) {
      dialogs.observe(document.documentElement, { childList: true, subtree: true })
      dialogs.observe(modal, { attributes: true, attributeFilter: ['open'] })
    }
    return browsing || document.elementFromPoint(2, 2) === host
  }
  const dialogs = new MutationObserver(() => {
    if (listeners.signal.aborted) return
    const closed = host.parentElement instanceof HTMLDialogElement && !host.parentElement.matches(':modal')
    if ((!host.isConnected || closed) && !mount()) stop()
  })
  function onDialog(event) {
    if (!(event.target instanceof HTMLDialogElement) || listeners.signal.aborted) return
    if (!mount()) return stop()
    refresh()
  }
  if (!mount()) {
    dialogs.disconnect()
    host.remove()
    return false
  }
  globalThis.browserctlPicker = host
  host.resumeSelection = () => {
    if (busy()) return
    if (menu) closeMenu()
    if (browsing) mode(false)
    void sync()
  }
  const { signal } = listeners
  document.addEventListener('toggle', onDialog, { capture: true, signal })
  document.addEventListener('close', onDialog, { capture: true, signal })
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) void sync()
  }, { signal })
  window.addEventListener('focus', () => void sync(), { signal })
  resize.observe(document.documentElement)
  window.addEventListener('scroll', () => { if (!browsing) refresh() }, { capture: true, passive: true, signal })
  window.addEventListener('resize', refresh, { signal })
  window.addEventListener('pagehide', () => stop(), { signal })
  window.addEventListener('keydown', event => {
    if (event.key !== 'Escape' || (browsing && !menu && !confirming)) return
    event.preventDefault()
    event.stopImmediatePropagation()
    if (busy() || event.repeat) return
    if (menu) return closeMenu()
    if (confirming) { confirming = false; return draw() }
    stop(saved.count ? '已保留暂存，可从扩展图标继续选择' : '')
  }, { capture: true, signal })
  place(false)
  draw()
  void sync()
  return true
})()
