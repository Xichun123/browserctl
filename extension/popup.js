const pick = document.querySelector('#pick')
const control = document.querySelector('#control')
const error = document.querySelector('#error')
let paused, tabId

function showControl(value) {
  paused = !!value
  document.body.dataset.paused = String(paused)
  document.querySelector('#state').textContent = paused ? '控制已暂停' : '控制已开启'
  control.querySelector('span').textContent = paused ? '恢复本地控制' : '暂停本地控制'
}

async function init() {
  showControl((await chrome.storage.local.get('paused')).paused)
  control.disabled = false
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true })
  if (!tab?.id || tab.incognito || !/^https?:\/\//.test(tab.url) ||
      /^https:\/\/(chromewebstore\.google\.com\/|chrome\.google\.com\/webstore)/.test(tab.url)) {
    document.querySelector('#tip').textContent = '请在普通网页中选择元素'
    return
  }
  tabId = tab.id
  const status = await chrome.runtime.sendMessage({ type: 'pick.status' }).catch(() => null)
  if (status?.ok && status.count) {
    pick.querySelector('span').textContent = '继续选择'
    document.querySelector('#tip').textContent = `已暂存 ${status.count} 项 · 从这里继续或引用`
  }
  pick.disabled = false
}

pick.onclick = async () => {
  pick.disabled = true
  error.textContent = ''
  try {
    const [frame] = await chrome.scripting.executeScript({ target: { tabId }, files: ['picker.js'] })
    if (frame?.result !== true) throw new Error('Picker unavailable')
    window.close()
  } catch {
    error.textContent = '此页暂时无法选择元素，请刷新网页后重试。'
    pick.disabled = false
  }
}

chrome.storage.onChanged.addListener((changes, area) => {
  if (area === 'local' && changes.paused) showControl(changes.paused.newValue)
})
control.onclick = async () => {
  control.disabled = true
  error.textContent = ''
  try {
    const ok = await chrome.runtime.sendMessage({ type: 'setPaused', paused: !paused })
    if (!ok) throw new Error('Control unavailable')
  } catch {
    error.textContent = '无法确认控制状态，请重新打开菜单查看。'
  } finally { control.disabled = false }
}
init().catch(() => { error.textContent = '无法读取扩展状态，请重新打开菜单。' })
