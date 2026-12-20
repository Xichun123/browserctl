// Shared by the CLI, the browser debugger and the extension. Chrome's command
// URLs trigger actions without loading a page. See chrome://chrome-urls/.
const commands = new Set((
  'quit restart relaunch kill hang shorthang uithreadhang badcastcrash crash crashdump ' +
  'inducebrowsercrashforrealz inducebrowserdcheckforrealz gpuclean gpucrash gpuhang ' +
  'memory-exhaust memory-pressure-critical memory-pressure-moderate blink-oom v8-oom ' +
  'webuijserror browsercrash browserkill deliberate-crash'
).split(' '))

export function internalUrl(input) {
  if (typeof input !== 'string' || /[\x00-\x1f\x7f\\]/.test(input)) return
  const parts = /^chrome:\/\/([a-z0-9-]+(?:\.[a-z0-9-]+)*)(?=[/?#]|$)/i.exec(input)
  if (!parts) return
  const host = parts[1].toLowerCase()
  if (commands.has(host)) return
  const url = new URL('chrome://' + host + input.slice(parts[0].length))
  if (!url.pathname) url.pathname = '/'
  return url.href
}
