// Runs in an opaque, network-disabled iframe. Only the console can open a port.
import 'fake-indexeddb/auto'
import Dexie from 'dexie'
import schema from './schema.json'
import { preparePhotoTurn, sanitizeAiReply, stripThinkingTags } from './photo'
import { attachPhoto, exportPhotos } from './history'

// Opaque-origin sandboxed iframes are not secure contexts, so crypto.randomUUID
// may be undefined even when crypto.getRandomValues is available.
function phoneRandomUUID() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    try { return crypto.randomUUID() } catch { /* Fall back when opaque context restricts randomUUID. */ }
  }
  const bytes = new Uint8Array(16)
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes)
  } else {
    for (let i = 0; i < 16; i++) bytes[i] = Math.floor(Math.random() * 256)
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = [...bytes].map(b => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}
if (typeof crypto !== 'undefined' && typeof crypto.randomUUID !== 'function') {
  try { Object.defineProperty(crypto, 'randomUUID', { value: phoneRandomUUID, configurable: true }) } catch { /* Ignore non-configurable Crypto prototype. */ }
}

const db = new Dexie('MiragePhone')
db.version(1).stores(schema)
const calls = new Map()
let port
let sequence = 0
let account = {}
let live = false

function notify(type, payload) { port.postMessage({ type, payload }) }
function request(type, payload, timeoutMs) {
  const id = ++sequence
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => {
      calls.delete(id)
      reject(new Error(type === 'image' ? '图片等待超时，请先检查用量。' :
        type === 'read-photo' ? '图片读取超时，请重新加载。' :
        type === 'video-create' || type === 'video-status' || type === 'video-content' ? '视频请求等待超时，请稍后重试。' :
        '回复等待超时，请稍后重试'))
    }, timeoutMs)
    calls.set(id, { resolve, reject, timeout })
    notify(type, { id, ...payload })
  })
}

const pendingPhotos = new Map()
const pendingPhotoFallbacks = new Map()
let hostPendingPhotoChats = new Set()
function updatePhotoStatus(chatID) {
  const status = document.getElementById('photo-progress')
  if (!status) return
  const active = Boolean(chatID) && (
    [...pendingPhotos.values()].includes(chatID) ||
    (pendingPhotoFallbacks.get(chatID) || 0) > 0 ||
    hostPendingPhotoChats.has(chatID)
  )
  status.hidden = !active
}
function setPhotoFallbackPending(chatID, active) {
  if (!chatID) return
  const count = pendingPhotoFallbacks.get(chatID) || 0
  if (active) pendingPhotoFallbacks.set(chatID, count + 1)
  else if (count <= 1) pendingPhotoFallbacks.delete(chatID)
  else pendingPhotoFallbacks.set(chatID, count - 1)
  window.refreshPhotoStatus?.()
}
async function sendPhoto(chatID, payload) {
  if (account.image_model !== payload.model || account.image_group_id !== payload.group_id ||
    (account.image_mode !== 'auto' && !(account.image_mode === 'request' && payload.trigger === 'request'))) {
    throw new Error('发图设置已更改，本次已取消。')
  }
  if (pendingPhotos.has(payload.request_id)) return
  pendingPhotos.set(payload.request_id, chatID)
  window.refreshPhotoStatus?.()
  try {
    const messageOrder = Array.isArray(window.chatMessages?.[chatID])
      ? window.chatMessages[chatID].length
      : Date.now()
    const hasFallback = Array.isArray(payload.fallback_messages) && payload.fallback_messages.length > 0
    const timeoutMs = hasFallback ? 560000 : 375000
    const res = await request('image', {
      ...payload,
      chat_id: chatID,
      message_order: messageOrder,
    }, timeoutMs)
    if (res?.skipped || !res?.image) return
    await window.receiveMiragePhoto(chatID, res.image, payload.request_id, res.prompt || payload.prompt)
    window.publishMirageInbox?.()
  } finally {
    pendingPhotos.delete(payload.request_id)
    window.refreshPhotoStatus?.()
  }
}

function phoneConfiguration() {
  return Object.freeze({
    base: '/v1', configured: Boolean(account.group_id && account.model),
    model: account.model || '', temperature: account.temperature ?? 0.7, type: 'openai',
    videoGroupId: account.video_group_id || 0,
    videoModel: account.video_model || '',
    videoConfigured: Boolean(account.video_group_id && account.video_model),
  })
}

async function requestPhoneCompletion(body) {
  const { messages } = JSON.parse(body)
  if (!account.group_id || !account.model) {
    notify('settings')
    throw new Error('请先选择分组和模型')
  }
  if (!Array.isArray(messages)) throw new Error('消息格式不正确')
  const data = await request('chat', { messages, group_id: account.group_id, model: account.model }, 185000)
  return new Response(JSON.stringify(data), { headers: { 'Content-Type': 'application/json' } })
}

// All local and session preferences belong to the same account as the records.
// Native browser storage and the parent page are inaccessible from this frame.
function preferences(bucket) {
  const values = Object.create(null)
  const methods = {
    key: index => Object.keys(values)[index] ?? null,
    getItem: key => values[key] ?? null,
    setItem(key, value) {
      key = String(key)
      if (blockedPreference(key) || values[key] === String(value)) return
      values[key] = String(value)
      if (live) notify('changes', [[bucket, key, values[key]]])
    },
    removeItem(key) {
      if (!(key in values)) return
      delete values[key]
      if (live) notify('changes', [[bucket, key, null]])
    },
    clear() { for (const key of Object.keys(values)) methods.removeItem(key) },
    hasOwnProperty: key => Object.hasOwn(values, key),
  }
  return new Proxy(values, {
    get: (obj, key) => key === 'length' ? Object.keys(obj).length : methods[key] ?? obj[key],
    set(_, key, value) { methods.setItem(key, value); return true },
    deleteProperty(_, key) { methods.removeItem(key); return true },
  })
}
function blockedPreference(key) {
  return /api(settings|key|base|configs|presets)|token|password|^windowId$/i.test(key)
}
const local = preferences('preferences')
const session = preferences('session')
Object.defineProperties(window, { localStorage: { value: local }, sessionStorage: { value: session } })

const pending = new Map()
const writing = new Set()
let publishing
async function publish() {
  while (pending.size) {
    const [name, ids] = pending.entries().next().value
    pending.delete(name)
    const keys = [...ids.values()]
    for (let i = 0; i < keys.length; i += 100) {
      const slice = keys.slice(i, i + 100)
      try {
        const rows = await db.table(name).bulkGet(slice)
        notify('changes', slice.map((id, pos) => [name, id, rows[pos] ?? null]))
      } catch (error) {
        // Retry the unsent keys against the latest values, including concurrent edits.
        const retry = pending.get(name) ?? new Map()
        for (const key of keys.slice(i)) retry.set(JSON.stringify(key), key)
        pending.set(name, retry)
        throw error
      }
      if (['characters', 'groupChats', 'chatMessages'].includes(name)) window.publishMirageInbox?.()
    }
  }
}
function schedulePublish() {
  if (!publishing) {
    publishing = Promise.resolve().then(publish).finally(() => { publishing = undefined })
    publishing.catch(() => notify('error', '数据写入失败，请保留页面并重试。'))
  }
  return publishing
}
async function flush(id) {
  try {
    while (writing.size || pending.size || publishing) {
      if (writing.size) await Promise.all(writing)
      if (pending.size || publishing) await schedulePublish()
    }
    if (pendingPhotos.size || pendingPhotoFallbacks.size || hostPendingPhotoChats.size) {
      notify('flushed', { id, error: '图片仍在生成或保存中，请等待完成后再同步。' })
      return
    }
    // The host receives every preceding changes message before this acknowledgement.
    notify('flushed', { id })
  } catch {
    notify('flushed', { id, error: '本机修改尚未发送，请保留页面并重试。' })
  }
}
function watchWrites() {
  for (const table of db.tables) {
    const byTransaction = new WeakMap()
    const touched = tx => {
      let keys = byTransaction.get(tx)
      if (keys) return keys
      keys = new Map()
      byTransaction.set(tx, keys)
      const done = new Promise(resolve => {
        tx.on('complete', resolve)
        tx.on('abort', resolve)
      })
      writing.add(done)
      done.then(() => writing.delete(done))
      tx.on('complete', () => {
        const ids = pending.get(table.name) ?? new Map()
        for (const [id, key] of keys) ids.set(id, key)
        pending.set(table.name, ids)
        schedulePublish()
      })
      return keys
    }
    table.hook('creating', function (key, row, tx) {
      const keys = touched(tx)
      this.onsuccess = id => keys.set(JSON.stringify(id), id)
      // Independent devices must not assign the same sequential key to unrelated new rows.
      if (table.schema.primKey.auto && key == null) {
        const [high, low] = crypto.getRandomValues(new Uint32Array(2))
        return (high & 0xfffff) * 0x100000000 + low + 1
      }
    })
    table.hook('updating', (_, key, row, tx) => { touched(tx).set(JSON.stringify(key), key) })
    table.hook('deleting', (key, row, tx) => { touched(tx).set(JSON.stringify(key), key) })
  }
}
async function restore(records) {
  const byTable = new Map()
  for (const [name, id, value] of records) {
    if (name === 'preferences' || name === 'session') {
      const storage = name === 'preferences' ? local : session
      storage.setItem(id, value)
    } else if (Object.hasOwn(schema, name)) {
      if (!byTable.has(name)) byTable.set(name, [])
      byTable.get(name).push(value)
    }
  }
  await Promise.all([...byTable].map(([name, rows]) => db.table(name).bulkPut(rows)))
}

// Use only voices installed on the device. No speech vendor or credential form.
const DeviceSpeech = {
  characterVoices: Object.create(null),
  get settings() { return { enabled: Boolean(this.voice()), volume: 1 } },
  voice() {
    const voices = window.speechSynthesis?.getVoices().filter(v => v.localService) || []
    return voices.find(v => v.lang.startsWith('zh')) ?? voices[0]
  },
  init() { this.voice() },
  generateSpeech(text) { return this.voice() ? String(text) : null },
  reader(text) {
    const player = {
      volume: 1,
      play() {
        const voice = DeviceSpeech.voice()
        if (!voice) return
        const utterance = new SpeechSynthesisUtterance(text)
        utterance.voice = voice
        utterance.volume = player.volume
        utterance.onend = () => player.onended?.()
        utterance.onerror = () => player.onerror?.()
        window.speechSynthesis.speak(utterance)
      },
      pause() { DeviceSpeech.stop() },
    }
    return player
  },
  play(text) { this.stop(); this.reader(text).play() },
  stop() { window.speechSynthesis?.cancel() },
}
const readPhoto = name => request('read-photo', { name }, 135000)
Object.assign(window, {
  db, DeviceSpeech, phoneConfiguration, requestPhoneCompletion, updatePhotoStatus, setPhotoFallbackPending, phoneRandomUUID,
  sanitizeMirageReply: sanitizeAiReply,
  stripMirageThinking: stripThinkingTags,
  attachMiragePhoto: (bubble, message) => attachPhoto(bubble, message, readPhoto),
  exportMiragePhotos: rows => exportPhotos(rows, readPhoto),
  prepareMiragePhotoTurn: (chatID, text, messageID) => preparePhotoTurn(chatID, messageID, text, account, sendPhoto,
    message => window.showToast(message, 'warning'), {
      getReferenceImages: (id, prompt) => typeof window.getMirageReferenceImages === 'function'
        ? window.getMirageReferenceImages(id, prompt) : [],
    }),
  phoneMessageKey(chatID, message) {
    message.id ??= phoneRandomUUID()
    return JSON.stringify([chatID, message.id])
  },
  openMirageSettings: tab => notify('settings', tab ? { tab } : undefined),
  openMirageStorage: () => notify('storage'),
  requestPhoneReload: () => notify('reload'),
  fetchMirageVideoModels: () => request('video-models', {}, 45000).then(res => Array.isArray(res?.models) ? res.models : []),
  createMirageVideoTask: payload => request('video-create', payload, 185000),
  pollMirageVideoTask: task_id => request('video-status', { task_id }, 65000),
  downloadMirageVideoBlob: async task_id => {
    const res = await request('video-content', { task_id }, 365000)
    return new Blob([res.buffer], { type: res.type || 'video/mp4' })
  },
})

async function receive({ type, payload }) {
  if (type === 'restore' && !live) {
    await restore(payload)
    notify('restored')
  } else if (type === 'start' && !live) {
    account = payload
    await db.open()
    watchWrites()
    live = true
    const appNode = document.getElementById('application')
    const script = document.createElement('script')
    script.textContent = appNode.textContent
    appNode.remove()
    document.body.append(script)
    script.remove()
    document.dispatchEvent(new Event('mirage-ready'))
    if (!window.phoneReady) throw new Error('无法初始化幻境空间')
    await window.phoneReady()
    window.mountMirageNavigation(notify)
    notify('ready')
  } else if (type === 'config') {
    account = payload
    await window.loadApiSettings?.()
    document.getElementById('model-name').textContent = account.model || '选择聊天模型'
  } else if (type === 'answer') {
    const call = calls.get(payload.id)
    if (!call) return
    calls.delete(payload.id)
    clearTimeout(call.timeout)
    if (payload.error) call.reject(new Error(payload.error))
    else call.resolve(payload.data)
  } else if (type === 'pending-photos') {
    hostPendingPhotoChats = new Set(Array.isArray(payload) ? payload : [])
    window.refreshPhotoStatus?.()
  } else if (type === 'photo-result' && live) {
    if (payload?.chat_id && payload?.image && payload?.request_id) {
      await window.receiveMiragePhoto(payload.chat_id, payload.image, payload.request_id, payload.prompt || '')
      window.publishMirageInbox?.()
      window.refreshPhotoStatus?.()
    }
  } else if (type === 'navigate' && live) {
    await window.mirageNavigate(payload)
  }
}
window.addEventListener('message', event => {
  if (port || window.parent === window || event.source !== window.parent || event.origin !== window.location.origin || event.data !== 'mirage-phone' || !event.ports[0]) return
  port = event.ports[0]
  let task = Promise.resolve()
  port.onmessage = event => {
    // A navigation may wait indefinitely for a greeting selection.
    if (event.data.type === 'answer' || event.data.type === 'pending-photos') return receive(event.data)
    if (event.data.type === 'photo-result' && live) return void receive(event.data).catch(() => {})
    if (event.data.type === 'flush' && live) return flush(event.data.payload.id)
    task = task.then(() => receive(event.data)).catch(() => notify('error', '读取失败，请重新打开幻境空间。已有云端数据不会被清空。'))
  }
  notify('connected')
})
document.addEventListener('click', event => {
  const anchor = event.target.closest?.('a')
  if (anchor && !anchor.download) event.preventDefault()
}, true)
