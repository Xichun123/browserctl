// Shared by the live recorder and CLI. Never keep raw headers or unparsed POST data.
export const MASK = '[redacted]'
const sensitive = /password|passwd|passphrase|passcode|onetimecode|recoverycode|accesscode|loginname|paymentcard|ccnumber|idnumber|bankaccount|pwd|secret|token|apikey|accesskey|privatekey|session|cookie|auth(?!or(?!ization))|credential|bearer|signature|csrf|xsrf|verificationcode|securitycode|otp|creditcard|cardnumber|cvv|nationalid|idcard|identitynumber|ssn|email|phone|mobile|address|姓名|密码|密钥|令牌|验证码|身份证|手机号|邮箱|住址|银行卡/i
const exact = /^(?:key|sig|sid|jwt|pin|code|pass|tel|ticket|nonce|sso|pwd|state|realname|fullname|username|firstname|lastname|contact|dob|birthdate|clientid|cardno|setcookie|user|userid|account|accountid|ip|ipaddress|nameoncard|recipient|收件人|联系人|联系电话)$/i
export function privateKey(key) {
  const plain = String(key).replace(/[^\p{L}\d]/gu, '')
  return sensitive.test(plain) || exact.test(plain)
}

function opaque(text) {
  return /[\w-]{32,}/.test(text) || /[\w.+-]{1,100}@[\w.-]{1,160}\.[a-z]{2,}|(?:\d[ -]?){10,}|\beyJ[\w-]+\.[\w-]+\./i.test(text)
}

function segment(value) {
  try { return decodeURIComponent(value) } catch { return MASK }
}

export function safeURL(input, exporting = false) {
  let url
  if (typeof input !== 'string' || input.length > 32768) return 'about:blank'
  try { url = new URL(input) } catch { return 'about:blank' }
  if (!['http:', 'https:', 'ws:', 'wss:'].includes(url.protocol)) return 'about:blank'
  const parts = url.pathname.split('/').map(segment)
  const path = parts.map((part, i) => {
    if (!part) return ''
    if (opaque(part) || privateKey(parts[i - 1]) || /[;=:@?#%/\s]/u.test(part) ||
      (exporting && (!/^[\p{L}_-][\p{L}\d._-]{0,39}$/u.test(part) || /\d{4}/.test(part)))) return MASK
    return encodeURIComponent(part)
  }).join('/')
  const query = new URLSearchParams()
  if (!exporting) {
    for (const [key, val] of url.searchParams) {
      const safeKey = key.length < 100 && !opaque(key) && /^[\p{L}\d_.\[\]-]+$/u.test(key)
      const visible = /^(?:p|page|pageSize|pageNo|pageIndex|size|limit|offset|skip|take|per_page|sort|order|direction|lang|locale|category|status|type|filter|from|to|date|start|end)$/i.test(key)
      query.append(safeKey ? key : MASK, safeKey && visible && !privateKey(key) && !opaque(val) && /^[\p{L}\d ._:-]{0,100}$/u.test(val) ? val : MASK)
    }
  }
  return `${url.origin}${path}${query.size ? '?' + query : ''}`
}

// Free text is best-effort only. Drop suspicious strings as a unit, never slice before checking.
export function safeText(value) {
  if (/^(https?|wss?):\/\/\S+$/i.test(value)) return safeURL(value)
  if (opaque(value) || /\b(?:bearer|basic)\s+\S+|-----BEGIN [^\r\n]{0,80}KEY-----|(?:https?|wss?):\/\/\S{0,4096}[?#]/i.test(value)) return MASK
  if (/<input\b[^>]{0,1024}\b(?:hidden|password)\b/i.test(value)) return MASK
  if (/[:=：]/.test(value)) {
    for (const match of value.matchAll(/([\p{L}\d_.-]{1,80})["'\s]{0,16}[:=：]/gu)) {
      if (privateKey(match[1])) return MASK
    }
  }
  return value
}

export function parseJSON(text) {
  // Keep large integer identifiers exact across JSON parsing and native messaging.
  return JSON.parse(text, (key, value, context) => {
    if (typeof value === 'number' && (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))) {
      if (!context?.source) throw new RangeError('lossy number')
      return context.source
    }
    return value
  })
}

// Bound nesting and expansion even for untrusted, deeply nested or very wide data.
export function scrub(value, budget = 250000) {
  function visit(node, depth, key) {
    if (--budget < 0 || depth > 64) throw new RangeError('structure limit')
    if (typeof node === 'string') {
      if (/^(?:order|product|record|item|row|invoice)?_?id$/i.test(key) && /^\d{16,30}$/.test(node)) return node
      return safeText(node)
    }
    if (!node || typeof node !== 'object') return node
    if (Array.isArray(node)) return node.map(item => visit(item, depth + 1))
    const result = Object.create(null)
    const hiddenValue = [node.name, node.key].some(label => typeof label === 'string' && privateKey(label))
    if (Object.keys(node).length > budget) throw new RangeError('structure limit')
    for (const [key, item] of Object.entries(node)) {
      const name = opaque(key) || key.length > 256 ? MASK : key
      const publicCode = key.toLowerCase() === 'code' && typeof item === 'number' && item >= 0 && item <= 599
      if ((privateKey(key) && !publicCode) || name === MASK || (hiddenValue && key === 'value')) {
        if (--budget < 0) throw new RangeError('structure limit')
        result[name] = MASK
      } else result[name] = visit(item, depth + 1, key)
    }
    return result
  }
  return visit(value, 0)
}

export function safeHeaders(headers = {}) {
  const result = {}
  for (const [k, raw] of Object.entries(headers)) {
    const name = k.toLowerCase()
    const value = String(raw).trim()
    if (name === 'content-type' || name === 'accept') {
      const mime = value.split(';')[0].toLowerCase()
      if (/^[a-z*+-]+\/[a-z0-9*.+-]{1,80}$/.test(mime)) result[name] = mime
    } else if (name === 'content-length' && /^\d{1,16}$/.test(value)) result[name] = value
    else if (name === 'content-encoding' && /^(gzip|deflate|br|zstd|identity)$/i.test(value)) result[name] = value
  }
  return result
}

export function parameters(entries) {
  const result = Object.create(null)
  for (const [key, value] of entries) {
    if (!Object.hasOwn(result, key)) result[key] = value
    else if (Array.isArray(result[key])) result[key].push(value)
    else result[key] = [result[key], value]
  }
  return result
}

export function safePost(request, mime = '') {
  if (!request.hasPostData && request.postData == null && !request.postDataEntries?.length) return {}
  const form = mime === 'application/x-www-form-urlencoded'
  if (!form && !/[/+]json$/.test(mime)) return { postUnavailable: true }
  try {
    let text = request.postData
    if (text == null && request.postDataEntries?.length === 1) {
      const bytes = request.postDataEntries[0].bytes
      if (bytes && bytes.length <= 44000) text = new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(atob(bytes), c => c.charCodeAt(0)))
    }
    if (typeof text !== 'string' || text.length > 32768) return { postUnavailable: true }
    const parsed = form ? parameters(new URLSearchParams(text)) : parseJSON(text)
    if (!parsed || typeof parsed !== 'object') return { postUnavailable: true }
    const post = scrub(parsed, 2000)
    return JSON.stringify(post).length <= 32768 ? { post } : { postUnavailable: true }
  } catch { return { postUnavailable: true } }
}

export function safeMessage(text) {
  if (typeof text !== 'string' || text.length > 16384) return { omitted: true }
  try {
    const data = scrub(parseJSON(text), 2000)
    return JSON.stringify(data).length <= 16384 ? { data } : { omitted: true }
  } catch {
    if (/^\s*[\[{"]/.test(text)) return { omitted: true }
    return { data: safeText(text) }
  }
}
