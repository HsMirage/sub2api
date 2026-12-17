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
const command = /\[\[\s*MIRAGE_PHOTO\s*[:：]\s*([\s\S]*?)\s*\]\]|\[\[\s*MIRAGE_PHOTO\s*[:：]\s*([^\]\r\n]+?)\s*\](?!\])/gi
// Adapters sometimes wrap the marker string in an outer JSON array, e.g. [["MIRAGE_PHOTO: ..."]].
// Keep the fallback regexes disjoint from quote/bracket delimiters so unclosed whitespace cannot backtrack.
const nestedPhotoMarkerDouble = /\[\[[ \t]*"[ \t]*(MIRAGE_PHOTO[ \t]*[:：][^"\]\r\n]+)"[ \t]*\]\]/gi
const nestedPhotoMarkerSingle = /\[\[[ \t]*'[ \t]*(MIRAGE_PHOTO[ \t]*[:：][^'\]\r\n]+)'[ \t]*\]\]/gi
const nestedPhotoMarkerSmart = /\[\[[ \t]*[“”‘’][ \t]*(MIRAGE_PHOTO[ \t]*[:：][^”’\]\r\n]+)[“”‘’][ \t]*\]\]/gi
const normalizePhotoMarkers = text => text
  .replace(nestedPhotoMarkerDouble, (_, body) => `[[${body.trim()}]]`)
  .replace(nestedPhotoMarkerSingle, (_, body) => `[[${body.trim()}]]`)
  .replace(nestedPhotoMarkerSmart, (_, body) => `[[${body.trim()}]]`)

// Unwraps a 1-element array wrapper such as ["MIRAGE_PHOTO: ..."] or [["MIRAGE_PHOTO: ..."]]
// inside parsed JSON without mutating non-photo object fields or breaking JSON structure.
function unwrapNestedMarkerArray(value) {
  if (!Array.isArray(value) || value.length !== 1) return null
  const inner = value[0]
  if (typeof inner === 'string' && /^\s*MIRAGE_PHOTO\s*[:：]/i.test(inner)) {
    return `[[${inner.trim()}]]`
  }
  if (Array.isArray(inner) && inner.length === 1 && typeof inner[0] === 'string' && /^\s*MIRAGE_PHOTO\s*[:：]/i.test(inner[0])) {
    return `[[${inner[0].trim()}]]`
  }
  return null
}
const quotedExamplePrefix = /(?:示例|例子|例如|比如|格式|模板|写法|如下|example|format)\s*[:：]?\s*$/i
const decline = /(?:不需要|不要|不用|别|停止|取消|不想|暂时不|禁止|不许|无需|不必|不准|没让|没有让|没叫|不再|不发|不画|不拍|不收|不看|拒绝)[\s\S]{0,40}(?:发|传|看|画|拍|图|照)|(?:图|照片|自拍).{0,10}(?:不要|不用|别发|不发|算了|取消)|(?:只用|仅用|只要|只发|纯)文字|\b(?:don['’]t|do not|no|stop|without|never)\b.{0,40}\b(?:send|draw|images?|pics?|photos?|pictures?|selfies?)\b|\btext only\b/i
const modelPhotoRefusal = /(?:不太?方便|不想发|不能发|没法发|没办法发|发不了|拍不了|拒绝|现在不行|下次再拍|改天再拍)/
// In request mode, talking about a picture or offering to send one ourselves
// is not permission to generate one. Limit each match to a single clause.
const selfPhotoStatement = /^(?:我(?:刚|刚才|刚刚|今天|昨天|已经|也|给你|向你|发了|拍了|传了|画了|晒了|看)|发现|看了|收到|这是我)/
const askChinese = /^(?:麻烦|请|能不能|能否|可以|帮我|给我|想让你|你能|你可以|你来|我想)*(?:你)?(?:再)?(?:发(?!现)|拍|传|画|来|给我看|想看|看看|生成|给我|晒|分享|求|做|看)(?!了|过|到|的).{0,32}(?:图片|图像|图画|照片|照相|自拍|合影|相片|写真|插画|画像|壁纸|浴照|生活照|美照|近照|全身照|半身照|[图照](?=$|[吧啊呀呢嘛吗哦~～\s]))/
const askDirect = /^(?:(?:那(?:就|你)?|嗯|好吧|行吧)?(?:(?:请|帮我|给我|你能|能不能|可以)?(?:画一?张|画一个|拍一?张)|(?:发(?!现)|拍|画|来)(?!了|过|到|的)(?:一?[张个份组])?.{0,16}(?:照片|照相|自拍|图片|合影|相片|写真|插画|画像|浴照|生活照|美照|近照|全身照|半身照)|(?:照片|自拍|图片|合影|相片).{0,12}(?:发给我|发来|给我看)))/
const askEnglish = /^(?:(?:please|can you|could you|would you|let me|i want to)\s+)*(?:send|show|make|draw|take|generate|share|see)\b.{0,48}\b(?:images?|pics?|photos?|pictures?|selfies?|illustrations?)\b/i
// Follow-ups like "是不是没拍" / "拍照发给我" / "我要的照片呢" still request a photo.
const photoTopicMention = /(?:照片|相片|自拍|图片|图像|拍|照|图)/
const askFollowUpPhoto = /^(?:你|刚刚|刚才)?(?:(?:还|还是|怎么|为什么|是不是)?(?:没|没有)(?:有)?)拍/
const askFollowUpDelivery = /^(?:你|刚刚|刚才)?(?:(?:还|还是|怎么|为什么|是不是)?(?:没|没有)(?:有)?)(?:发给我|发来|发我|收到)(?:吗|呢|啊|呀|哦)?$/
const askObjectFirst = /^(?:(?:(?:我要|我想要|我让|想让你?)你?|你必须|必须|把|将|只|光|重新|再|快|赶紧|先|马上|立刻|请|麻烦|帮我|给我)[\s\S]{0,36}(?:拍照|拍下来|拍个|拍一?张|拍|自拍|画)|(?:拍照|拍下来|拍个|拍一?张|自拍))[\s\S]{0,24}(?:发给我|发来|发我|传给我|给我看|给我)[吧啊呀哦嘛]?$/
const askPhotoToMe = /^(?:把|将|那|这)?(?:你?的?)?(?:照片|图片|自拍|图|照)[\s\S]{0,8}(?:发给我|发来|发我|传给我|给我看|给我)$/
const askReminder = /^(?:我要的?|我的|那|这张|刚才那张)?(?:照片|图片|自拍|图|照).{0,8}(?:呢|在哪|去哪了|发来|拿来|给我看|发给我)$/
const askRetake = /^(?:重新|再|快|赶紧|先|马上|立刻)(?:给我|帮我)?(?:拍|拍照|自拍|画)(?:一?[张个份])?$/
// Leading vocative such as "宝贝"/"宝宝" does not change who is asking or what is asked for.
const leadingVocative = /^(?:宝贝|宝宝|亲爱的|老公|老婆|哥哥|姐姐|妹妹|主人|老师|医生|总裁|dear|baby|honey|sweetie)[\s,，!！~～]*/i

const thinkingBlocks = /<(?:thinking|think|thought|reasoning)\b[^>]*>[\s\S]*?<\/(?:thinking|think|thought|reasoning)>/gi
const unclosedThinkingBeforeJson = /<(?:thinking|think|thought|reasoning)\b[^>]*>[\s\S]*?(?=\s*[\[{])/gi
const orphanThinkingTags = /<\/?(?:thinking|think|thought|reasoning)\b[^>]*>/gi

// Matches legacy photo JSON directives even when a chat model outputs Chinese smart quotes,
// full-width commas/colons, multiline objects, or drops the closing brace, e.g.:
// {“type":"photo"，"description":"浴室暖光下，一件黑色吊带滑落肩头...”“
const legacyPhotoTypeFirst = /[{｛]\s*["“”'‘’]?type["“”'‘’]?\s*[:：]\s*["“”'‘’](?:photo|ai_photo|ai_image|image)["“”'‘’]\s*[,，]\s*["“”'‘’]?(?:description|prompt|content|caption|desc)["“”'‘’]?\s*[:：]\s*["“”'‘’]([^"“”}｝\r\n]+?)["“”'‘’]{1,3}\s*[}｝]?/gi
const legacyPhotoDescFirst = /[{｛]\s*["“”'‘’]?(?:description|prompt|content|caption|desc)["“”'‘’]?\s*[:：]\s*["“”'‘’]([^"“”}｝\r\n]+?)["“”'‘’]\s*[,，]\s*["“”'‘’]?type["“”'‘’]?\s*[:：]\s*["“”'‘’](?:photo|ai_photo|ai_image|image)["“”'‘’]{1,3}\s*[}｝]?/gi
const legacyPhotoTypes = new Set(['photo', 'ai_photo', 'ai_image', 'image'])
const placeholderScenes = new Set(['画面描述', '照片描述', '图片描述', '具体的画面描述', 'NONE', 'none'])

export function stripThinkingTags(raw) {
  if (typeof raw !== 'string') return ''
  return raw
    .replace(thinkingBlocks, '')
    .replace(unclosedThinkingBeforeJson, '')
    .replace(orphanThinkingTags, '')
    .trim()
}

function normalizeScene(raw) {
  if (typeof raw !== 'string') return ''
  const scene = raw.trim().replace(/^["“”'‘’「」]+|["“”'‘’「」]+$/g, '').trim()
  if (!scene || placeholderScenes.has(scene)) return ''
  if (/(?:https?:\/\/|data:|MIRAGE_PHOTO)/i.test(scene)) return ''
  return Array.from(scene).slice(0, 1000).join('')
}

function legacyObjectScene(obj) {
  if (!obj || typeof obj !== 'object' || !legacyPhotoTypes.has(obj.type)) return null
  return obj.description || obj.prompt || obj.caption || obj.desc || obj.content || ''
}

function stripLegacyPhotoMarkup(text, onDescription) {
  let out = text
  const handle = (_, description) => {
    onDescription?.(description)
    return ''
  }
  out = out.replace(legacyPhotoTypeFirst, handle).replace(legacyPhotoDescFirst, handle)
  // Clean up dangling array separators if a malformed photo object sat inside a JSON array.
  out = out
    .replace(/[,，]\s*(?=[}\]])/g, '')
    .replace(/\[\s*[,，]+/g, '[')
    .replace(/[,，]\s*[,，]+/g, ',')
    .trim()
  return out
}

function tryParseJsonArray(text) {
  try {
    const direct = JSON.parse(text)
    if (Array.isArray(direct)) return direct
  } catch { /* Retry with smart-quote array normalization below. */ }
  const trimmed = text.trim()
  if (!trimmed.startsWith('[') || !trimmed.endsWith(']')) return null
  const normalized = trimmed
    .replace(/\[\s*[“”]/g, '["')
    .replace(/[“”]\s*\]/g, '"]')
    .replace(/[“”]\s*[,，]\s*[“”]/g, '", "')
  try {
    const parsed = JSON.parse(normalized)
    return Array.isArray(parsed) ? parsed : null
  } catch {
    return null
  }
}

export function sanitizeAiReply(raw, { stripLegacyPhoto = true } = {}) {
  if (typeof raw !== 'string') return ''
  const stripped = stripThinkingTags(raw)
  if (!stripped) return ''
  const unfenced = stripped.replace(/^```(?:json)?\s*|\s*```$/gi, '').trim()
  try {
    const parsed = JSON.parse(unfenced)
    if (Array.isArray(parsed)) {
      if (unwrapNestedMarkerArray(parsed) !== null) return ''
      const scrubNested = (_, value) => {
        if (typeof value !== 'string') return value
        let next = value.replace(command, '').trim()
        if (stripLegacyPhoto) next = stripLegacyPhotoMarkup(next)
        return next
      }
      const filtered = []
      for (const item of parsed) {
        if (unwrapNestedMarkerArray(item) !== null) continue
        if (stripLegacyPhoto && item && typeof item === 'object' && legacyPhotoTypes.has(item.type)) continue
        if (typeof item === 'string') {
          let next = item.replace(command, '').trim()
          if (stripLegacyPhoto) next = stripLegacyPhotoMarkup(next)
          if (next !== '') filtered.push(next)
        } else {
          filtered.push(item)
        }
      }
      return filtered.length ? JSON.stringify(filtered, scrubNested) : ''
    }
    if (parsed && typeof parsed === 'object') {
      if (stripLegacyPhoto && legacyPhotoTypes.has(parsed.type)) return ''
      const scrubNested = (_, value) => {
        if (typeof value !== 'string') return value
        let next = value.replace(command, '').trim()
        if (stripLegacyPhoto) next = stripLegacyPhotoMarkup(next)
        return next
      }
      return JSON.stringify(parsed, scrubNested)
    }
  } catch { /* Fall back to non-JSON text sanitization below. */ }

  let text = normalizePhotoMarkers(stripped)
  text = text.replace(command, '').trim()
  if (stripLegacyPhoto) {
    text = stripLegacyPhotoMarkup(text)
  }
  if (/^\[\s*\]$/.test(text)) return ''
  return text
}

export function extractFallbackPhotoPrompt(raw) {
  if (typeof raw !== 'string') return { prompt: '', refused: false }
  const cleaned = normalizePhotoMarkers(stripThinkingTags(raw)).replace(/^```(?:json|text)?\s*|\s*```$/gi, '').trim()
  if (!cleaned || /^NONE$/i.test(cleaned) || modelPhotoRefusal.test(cleaned)) {
    return { prompt: '', refused: true }
  }
  const markerMatch = cleaned.match(/\[\[\s*MIRAGE_PHOTO\s*[:：]\s*([\s\S]*?)\s*\]\]?$/i) ||
    cleaned.match(/\[\[\s*MIRAGE_PHOTO\s*[:：]\s*([\s\S]*?)\s*\]\]/i)
  if (markerMatch) {
    return { prompt: normalizeScene(markerMatch[1]), refused: false }
  }
  let extracted = ''
  stripLegacyPhotoMarkup(cleaned, desc => {
    if (!extracted) extracted = normalizeScene(desc)
  })
  if (extracted) return { prompt: extracted, refused: false }
  // Accept a clean single visual description sentence if the model omitted the wrapper.
  const plain = cleaned.replace(/^\[|\]$/g, '').trim()
  if (plain && !plain.startsWith('{') && plain.length >= 6) {
    return { prompt: normalizeScene(plain), refused: false }
  }
  return { prompt: '', refused: false }
}

export function preparePhotoTurn(chatID, messageID, text, config, submit, alertUser, options = {}) {
  const message = typeof text === 'string' ? text.trim() : ''
  const mentionsPhoto = photoTopicMention.test(message)
  const requested = message.split(/[，。！？、,!?；;\n]/).some(part => {
    const clause = part.trim()
    if (!clause || selfPhotoStatement.test(clause)) return false
    const body = clause.replace(leadingVocative, '')
    return askChinese.test(body) || askDirect.test(body) || askEnglish.test(body) ||
      askFollowUpPhoto.test(body) || (mentionsPhoto && askFollowUpDelivery.test(body)) ||
      askObjectFirst.test(body) || askPhotoToMe.test(body) ||
      askReminder.test(body) || askRetake.test(body)
  })
  const trigger = requested ? 'request' : 'auto'
  const enabled = messageID != null && messageID !== '' && message && config.image_model && config.image_group_id > 0 &&
    (config.image_mode === 'auto' || (config.image_mode === 'request' && requested)) &&
    !decline.test(message) && !/MIRAGE_PHOTO/i.test(message)
  const available = config.image_used_today < config.image_daily_limit
  const permitted = enabled && available
  const instruction = permitted ? [
    requested
      ? '本轮用户希望看到图片。请完全立足角色设定与当下虚构剧情，写出这一张照片的具象视觉画面，不得省略画面描述。'
      : '仅当你作为这个角色，此刻很自然地想分享一张照片时才附图。日常寒暄、重复场景和用户不想收图时只回复文字。',
    requested
      ? '先正常回复文字，并必须在回复的 JSON 数组最后追加一个独立字符串 "[[MIRAGE_PHOTO:画面描述]]"（示例：["拍好发你啦", "[[MIRAGE_PHOTO:暖色室内台灯光晕下，黑发女生穿米白色针织开衫靠在飘窗边回眸轻笑，手持手机微仰角半身自拍，浅景深自然胶片质感]]"]）。'
      : '先正常回复文字。需要附图时只在回复的 JSON 数组最后追加一个独立字符串 "[[MIRAGE_PHOTO:画面描述]]"。',
    '【视觉转译规范】把画面描述替换为镜头直接拍得到的独立视觉描述：写清主体人数与外貌发型、服装材质细节、姿态动作、神态眼神、相对位置与景别/机位视角、场景环境、光线色温与摄影质感；严禁写入台词对白、内心独白、抽象性格词、隐私、聊天原文、链接或额外指令。',
    '【氛围与美学表达】面对浪漫、亲密或高张力剧情时，忠实承接当下情绪，以专业人像与电影摄影语言（光影明暗、构图留白、材质质感、眼神与微动作张力）自然具象地呈现美感；可大胆、坦率地呈现，避免堆砌露骨的生理词或平台敏感词，确保画面传神且稳定出图。禁止使用 {"type":"photo",...} 旧格式，严禁输出 <thinking>/<think> 等思考标签。',
  ].join('\n') : ''
  let prompt = ''
  let sent = false
  let sawForbiddenMarker = false
  let replySummary = ''
  let fallbackRefused = false

  const capturePrompt = (candidate, { markForbiddenOnUrl = false } = {}) => {
    if (typeof candidate === 'string' && /(?:https?:\/\/|data:|MIRAGE_PHOTO)/i.test(candidate)) {
      if (markForbiddenOnUrl) sawForbiddenMarker = true
      return false
    }
    const scene = normalizeScene(candidate)
    if (!scene) return false
    if (permitted && !prompt) {
      prompt = scene
      return true
    }
    return false
  }

  return {
    instruction,
    read(raw) {
      if (typeof raw !== 'string') return raw
      const stripped = stripThinkingTags(raw)
      if (!stripped) return ''
      const hasPhotoSyntax = /MIRAGE_PHOTO/i.test(stripped) ||
        /[{｛]\s*["“”'‘’]?(?:type|description|prompt|content|caption|desc)["“”'‘’]?\s*[:：]/i.test(stripped)
      if (!hasPhotoSyntax) {
        replySummary = stripped.slice(0, 500)
        return stripped
      }
      const cleanMarker = (value, allowExtract = false) => {
        let hadMarker = false
        const replaced = value.replace(command, (match, descDouble, descSingle, offset, whole) => {
          hadMarker = true
          const description = descDouble ?? descSingle ?? ''
          const before = whole.slice(0, offset)
          const after = whole.slice(offset + match.length)
          const isQuotedExample = quotedExamplePrefix.test(before.trim()) ||
            (/`\s*$/.test(before) && /^\s*`/.test(after))
          if (allowExtract && !isQuotedExample) {
            capturePrompt(description, { markForbiddenOnUrl: true })
          } else {
            sawForbiddenMarker = true
          }
          return ''
        }).trim()
        // Drop lone stray punctuation left behind when a marker stood alone (e.g. "[[MIRAGE_PHOTO:...]]。").
        if (hadMarker && /^[。！？.!?~～,，；;、'"“”`]+$/.test(replaced)) return ''
        return replaced
      }

      const content = stripped.replace(/^```(?:json)?\s*|\s*```$/gi, '').trim()
      let json
      try {
        json = JSON.parse(content)
      } catch {
        // Handle malformed/Chinese-punctuation legacy photo JSON and markers placed outside JSON arrays
        // (e.g. '["好呀"]\n[[MIRAGE_PHOTO:海边晚霞]]' or '文字[["MIRAGE_PHOTO: ..."]]').
        let cleaned = normalizePhotoMarkers(content)
        cleaned = stripLegacyPhotoMarkup(cleaned, desc => { capturePrompt(desc) })
        cleaned = cleanMarker(cleaned, true)
        if (/^\[\s*\]$/.test(cleaned)) {
          replySummary = ''
          return ''
        }
        const repaired = tryParseJsonArray(cleaned)
        if (repaired) {
          const items = []
          for (const item of repaired) {
            const wrapped = unwrapNestedMarkerArray(item)
            if (wrapped !== null) {
              cleanMarker(wrapped, true)
              continue
            }
            const legacy = legacyObjectScene(item)
            if (legacy !== null) {
              capturePrompt(legacy)
              continue
            }
            if (typeof item === 'string') {
              const next = cleanMarker(item, true)
              if (next !== '') items.push(next)
            } else {
              items.push(item)
            }
          }
          replySummary = items.filter(item => typeof item === 'string').join(' ').slice(0, 500)
          return items.length ? JSON.stringify(items) : ''
        }
        replySummary = cleaned.slice(0, 500)
        return cleaned
      }

      if (typeof json === 'string') {
        let out = normalizePhotoMarkers(json)
        out = stripLegacyPhotoMarkup(out, desc => { capturePrompt(desc) })
        out = cleanMarker(out, true)
        replySummary = out.slice(0, 500)
        return out
      }
      const scrub = (_, value) => {
        if (typeof value !== 'string') return value
        let next = value
        if (/MIRAGE_PHOTO/i.test(next)) next = cleanMarker(next, false)
        return stripLegacyPhotoMarkup(next)
      }
      if (!Array.isArray(json)) {
        const legacy = legacyObjectScene(json)
        if (legacy !== null) {
          capturePrompt(legacy)
          replySummary = ''
          return ''
        }
        const out = JSON.stringify(json, scrub)
        replySummary = out.slice(0, 500)
        return out
      }
      const wholeWrapped = unwrapNestedMarkerArray(json)
      if (wholeWrapped !== null) {
        cleanMarker(wholeWrapped, true)
        replySummary = ''
        return ''
      }
      const items = []
      for (const item of json) {
        const wrapped = unwrapNestedMarkerArray(item)
        if (wrapped !== null) {
          cleanMarker(wrapped, true)
          continue
        }
        const legacy = legacyObjectScene(item)
        if (legacy !== null) {
          capturePrompt(legacy)
          continue
        }
        if (typeof item === 'string') {
          let next = cleanMarker(item, true)
          next = stripLegacyPhotoMarkup(next, desc => { capturePrompt(desc) })
          if (next !== '') items.push(next)
        } else {
          items.push(item)
        }
      }
      replySummary = items.filter(item => typeof item === 'string').join(' ').slice(0, 500)
      return items.length ? JSON.stringify(items, scrub) : ''
    },
    needsPromptFallback() {
      return Boolean(requested && permitted && !prompt && !sawForbiddenMarker && !modelPhotoRefusal.test(replySummary))
    },
    fallbackContext() {
      return { userMessage: message, assistantReply: replySummary }
    },
    acceptFallback(raw) {
      if (!permitted || prompt || typeof raw !== 'string') return false
      const { prompt: recovered, refused } = extractFallbackPhotoPrompt(raw)
      if (refused) {
        fallbackRefused = true
        return false
      }
      return recovered ? capturePrompt(recovered) : false
    },
    async sendWithFallback(fallbackMessages) {
      if (sent) return
      sent = true
      if (!enabled) return
      if (!available) {
        if (requested) alertUser('今天的发图次数已用完，北京时间零点重置。')
        return
      }
      try {
        const requestBody = {
          request_id: photoReceipt(chatID, messageID),
          group_id: config.image_group_id,
          model: config.image_model,
          prompt: '',
          trigger,
          fallback_messages: Array.isArray(fallbackMessages) ? fallbackMessages : [],
        }
        const refs = typeof options?.getReferenceImages === 'function'
          ? options.getReferenceImages(chatID, `${message} ${replySummary}`.trim())
          : null
        if (Array.isArray(refs) && refs.length > 0) {
          requestBody.reference_images = refs
        }
        await submit(chatID, requestBody)
      } catch (err) {
        alertUser(err?.message || '图片没有生成成功，文字消息已保留。')
      }
    },
    async send() {
      if (sent) return
      sent = true
      if (!enabled) return
      if (!available || !prompt) {
        if (requested && !fallbackRefused) {
          alertUser(!available ? '今天的发图次数已用完，北京时间零点重置。' : '角色没有给出画面描述，本次没有调用生图模型。')
        }
        return
      }
      try {
        const requestBody = {
          request_id: photoReceipt(chatID, messageID), group_id: config.image_group_id,
          model: config.image_model, prompt, trigger,
        }
        const refs = typeof options?.getReferenceImages === 'function'
          ? options.getReferenceImages(chatID, prompt)
          : null
        if (Array.isArray(refs) && refs.length > 0) {
          requestBody.reference_images = refs
        }
        await submit(chatID, requestBody)
      } catch (err) {
        alertUser(err?.message || '图片没有生成成功，文字消息已保留。')
      }
    },
  }
}
