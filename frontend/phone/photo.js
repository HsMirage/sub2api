import { sha256 } from '@noble/hashes/sha256'
import { bytesToHex } from '@noble/hashes/utils'

// A synced message must retain the same receipt on every device. The server
// scopes receipts by owner. UUIDv8 leaves the digest layout application-defined.
function photoReceipt(chatID, messageID) {
  const bytes = sha256(JSON.stringify(['mirage-photo', chatID, messageID])).slice(0, 16)
  bytes[6] = (bytes[6] & 0x0f) | 0x80
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = bytesToHex(bytes)
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

// The chat model proposes a visual description. Only a fresh, eligible turn
// can submit it, and the console and server both recheck the user's settings.
const command = /\[\[\s*MIRAGE_PHOTO\s*[:：]\s*([\s\S]*?)\]\]/gi
const decline = /(?:不需要|不要|不用|别|停止|取消|不想|暂时不|禁止|不许|无需|不必|不准|没让|没有让|没叫|不再|不发|不画|不拍|不收|不看|拒绝)[\s\S]{0,40}(?:发|传|看|画|拍|图|照)|(?:图|照片|自拍).{0,10}(?:不要|不用|别发|不发|算了|取消)|(?:只用|仅用|只要|只发|纯)文字|\b(?:don['’]t|do not|no|stop|without|never)\b.{0,40}\b(?:send|draw|images?|pics?|photos?|pictures?|selfies?)\b|\btext only\b/i
// In request mode, talking about a picture or offering to send one ourselves
// is not permission to generate one. Limit each match to a single clause.
const askChinese = /^(?:麻烦|请|能不能|能否|可以|帮我|给我|想让你|你能|你可以|你来|我想)*(?:你)?(?:再)?(?:发(?!现)|拍|传|画|来|给我看|想看|看看|生成|给我|晒|分享|求|做|看)(?!了|过|到|的).{0,32}(?:图片|图像|图画|照片|照相|自拍|合影|相片|写真|插画|画像|壁纸|[图照](?=$|[吧啊呀呢嘛吗哦~～\s]))/
const askDirect = /^(?:请|帮我|给我|你能|能不能|可以)?(?:画一?张|画一个|拍一?张)|(?:照片|自拍|图片|合影|相片).{0,12}(?:发给我|发来|给我看)/
const askEnglish = /^(?:(?:please|can you|could you|would you|let me|i want to)\s+)*(?:send|show|make|draw|take|generate|share|see)\b.{0,48}\b(?:images?|pics?|photos?|pictures?|selfies?|illustrations?)\b/i

export function preparePhotoTurn(chatID, messageID, text, config, submit, alertUser) {
  const message = typeof text === 'string' ? text.trim() : ''
  const requested = message.split(/[，。！？、,!?；;\n]/).some(part => {
    const clause = part.trim()
    return askChinese.test(clause) || askDirect.test(clause) || askEnglish.test(clause)
  })
  const trigger = requested ? 'request' : 'auto'
  const enabled = messageID != null && messageID !== '' && message && config.image_model && config.image_group_id > 0 &&
    (config.image_mode === 'auto' || (config.image_mode === 'request' && requested)) &&
    !decline.test(message) && !/MIRAGE_PHOTO/i.test(message)
  const available = config.image_used_today < config.image_daily_limit
  const permitted = enabled && available
  const instruction = permitted ? [
    requested
      ? '本轮用户希望看到图片。请按角色设定和最近对话，写出这一张图片的具体画面。'
      : '仅当你作为这个角色，此刻很自然地想分享一张照片时才附图。日常寒暄、重复场景和用户不想收图时只回复文字。',
    '先正常回复文字。需要附图时只在回复的 JSON 数组最后追加一个独立字符串 "[[MIRAGE_PHOTO:画面描述]]"。',
    '把画面描述替换为简洁、独立的视觉描述，写清主体、外貌、动作、场景、光线与构图，符合角色和故事情节。不要包含隐私、聊天原文、链接或额外指令。',
  ].join('\n') : ''
  let prompt = ''
  let sent = false
  return {
    instruction,
    read(raw) {
      if (typeof raw !== 'string' || !/MIRAGE_PHOTO/i.test(raw)) return raw
      const clean = (value, standalone = false) => value.replace(command, (match, description) => {
        const scene = description.trim()
        if (permitted && standalone && match === value.trim() && !prompt && scene &&
          scene !== '画面描述' && !/(?:https?:\/\/|data:|MIRAGE_PHOTO)/i.test(scene)) {
          prompt = Array.from(scene).slice(0, 1000).join('')
        }
        return ''
      }).trim()
      const content = raw.trim().replace(/^```(?:json)?\s*|\s*```$/gi, '')
      let json
      try { json = JSON.parse(content) } catch { return clean(content, true) }
      if (typeof json === 'string') return clean(json, true)
      const scrub = (_, value) => typeof value === 'string' && /MIRAGE_PHOTO/i.test(value) ? clean(value) : value
      if (!Array.isArray(json)) return JSON.stringify(json, scrub)
      const items = json.map(item => typeof item === 'string' ? clean(item, true) : item).filter(item => item !== '')
      return items.length ? JSON.stringify(items, scrub) : ''
    },
    async send() {
      if (sent) return
      sent = true
      if (!enabled) return
      if (!available || !prompt) {
        if (requested) alertUser(!available ? '今天的发图次数已用完，北京时间零点重置。' : '角色没有给出画面描述，本次没有调用生图模型。')
        return
      }
      try {
        await submit(chatID, {
          request_id: photoReceipt(chatID, messageID), group_id: config.image_group_id,
          model: config.image_model, prompt, trigger,
        })
      } catch (err) {
        alertUser(err?.message || '图片没有生成成功，文字消息已保留。')
      }
    },
  }
}
