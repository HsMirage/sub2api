import { phoneAPI, type PhoneImageRequest } from '@/api/phone'
import { extractFallbackPhotoPrompt } from '../../phone/photo.js'
import { PhoneCloud, type Row } from './cloud'

export interface PhonePhotoJobPayload extends PhoneImageRequest {
  chat_id: string
  message_order?: number
  fallback_messages?: unknown[]
  chat_group_id?: number
  chat_model?: string
}

export interface PhonePhotoWorkspaceSink {
  onPendingChange: (chatIds: string[]) => void
  onDetachedResult: (job: PhonePhotoJobPayload, image: string) => void
  onSettled?: () => void
  onSaveFailed?: (message: string) => void
}

export interface PhonePhotoJobResult {
  image: string
  prompt: string
  skipped?: boolean
  handledByDetachedSink: boolean
}

export interface FailedPhotoSave {
  job: PhonePhotoJobPayload
  image: string
  error: string
}

interface ActivePhotoJob {
  userId: number
  payload: PhonePhotoJobPayload
  controller: AbortController
  promise: Promise<PhonePhotoJobResult>
}

const activeJobs = new Map<string, ActivePhotoJob>()
const activeSinks = new Map<number, PhonePhotoWorkspaceSink>()
const pendingSaves = new Map<number, Set<Promise<void>>>()
const failedSaves = new Map<number, Map<string, FailedPhotoSave>>()

const jobKey = (userId: number, requestId: string) => `${userId}:${requestId}`

export function getPendingPhotoChatIds(userId: number): string[] {
  const chats = new Set<string>()
  for (const job of activeJobs.values()) {
    if (job.userId === userId && job.payload.chat_id) {
      chats.add(job.payload.chat_id)
    }
  }
  return [...chats]
}

export function getFailedPhotoSaves(userId: number): FailedPhotoSave[] {
  const map = failedSaves.get(userId)
  return map ? [...map.values()] : []
}

function recordFailedSave(userId: number, payload: PhonePhotoJobPayload, image: string, err: unknown) {
  let map = failedSaves.get(userId)
  if (!map) {
    map = new Map()
    failedSaves.set(userId, map)
  }
  const error = err instanceof Error && err.message ? err.message : '后台生成的图片本地保存失败，请检查存储空间后重试。'
  map.set(payload.request_id, { job: payload, image, error })
  activeSinks.get(userId)?.onSaveFailed?.(error)
}

function clearFailedSave(userId: number, requestId: string) {
  const map = failedSaves.get(userId)
  if (!map) return
  map.delete(requestId)
  if (map.size === 0) failedSaves.delete(userId)
}

function notifyPending(userId: number) {
  const sink = activeSinks.get(userId)
  if (sink) sink.onPendingChange(getPendingPhotoChatIds(userId))
}

export function attachPhonePhotoWorkspace(userId: number, sink: PhonePhotoWorkspaceSink) {
  // Cross-account hygiene: abort any active jobs and discard failed saves for another user.
  for (const [key, job] of activeJobs.entries()) {
    if (job.userId === userId) continue
    job.controller.abort()
    activeJobs.delete(key)
  }
  for (const uid of [...failedSaves.keys()]) {
    if (uid !== userId) failedSaves.delete(uid)
  }
  activeSinks.set(userId, sink)
  sink.onPendingChange(getPendingPhotoChatIds(userId))
}

export function detachPhonePhotoWorkspace(userId: number, sink: PhonePhotoWorkspaceSink) {
  if (activeSinks.get(userId) === sink) {
    activeSinks.delete(userId)
  }
}

export function abortUserPhotoJobs(userId: number) {
  for (const [key, job] of activeJobs.entries()) {
    if (job.userId !== userId) continue
    job.controller.abort()
    activeJobs.delete(key)
  }
  failedSaves.delete(userId)
  notifyPending(userId)
}

export async function waitForPendingPhotoSaves(userId: number): Promise<void> {
  while (true) {
    const saves = pendingSaves.get(userId)
    if (!saves || saves.size === 0) return
    await Promise.allSettled([...saves])
  }
}

function trackPendingSave(userId: number, task: Promise<void>) {
  let set = pendingSaves.get(userId)
  if (!set) {
    set = new Set()
    pendingSaves.set(userId, set)
  }
  set.add(task)
  void task.finally(() => {
    set?.delete(task)
    if (set && set.size === 0) pendingSaves.delete(userId)
  })
}

export function buildDetachedPhotoRow(payload: PhonePhotoJobPayload, image: string, timestamp = Date.now()): Row {
  const messageId = `photo-${payload.request_id}`
  const rowId = JSON.stringify([payload.chat_id, messageId])
  const order = typeof payload.message_order === 'number' && Number.isFinite(payload.message_order) && payload.message_order >= 0
    ? payload.message_order
    : timestamp
  return ['chatMessages', rowId, {
    id: rowId,
    characterId: payload.chat_id,
    timestamp,
    messageOrder: order,
    originalMessageId: messageId,
    messageData: {
      id: messageId,
      sender: 'received',
      type: 'mirage_photo',
      timestamp,
      content: '[图片]',
      photoData: image,
      photoCaption: payload.prompt || '',
    },
  }]
}

async function persistDetachedPhoto(
  userId: number,
  payload: PhonePhotoJobPayload,
  image: string,
  createAPI: (uid: number, signal: AbortSignal) => ReturnType<typeof phoneAPI>,
  createCloud: (uid: number, api: ReturnType<typeof phoneAPI>) => Pick<PhoneCloud, 'persistRowIfAbsent' | 'close'>,
) {
  if (!payload.chat_id || !payload.request_id) return
  if (!/^data:image\/(?:png|jpeg|webp);base64,/.test(image)) return
  const saveController = new AbortController()
  const api = createAPI(userId, saveController.signal)
  const cloud = createCloud(userId, api)
  try {
    await cloud.persistRowIfAbsent(buildDetachedPhotoRow(payload, image))
    clearFailedSave(userId, payload.request_id)
  } catch (err) {
    // Network upload failures are caught inside PhoneCloud.upload() and kept locally;
    // throwing here means the initial local IndexedDB write failed, so keep the item for retry.
    recordFailedSave(userId, payload, image, err)
  } finally {
    await cloud.close()
  }
}

export function persistQueuedPhotoResults(
  userId: number,
  items: Array<{ job: PhonePhotoJobPayload; image: string }>,
  createAPI: (uid: number, signal: AbortSignal) => ReturnType<typeof phoneAPI> = phoneAPI,
  createCloud: (uid: number, api: ReturnType<typeof phoneAPI>) => Pick<PhoneCloud, 'persistRowIfAbsent' | 'close'> = (uid, api) => new PhoneCloud(uid, api, () => {}, () => {}),
) {
  for (const item of items) {
    const task = persistDetachedPhoto(userId, item.job, item.image, createAPI, createCloud)
    trackPendingSave(userId, task)
  }
}

export async function retryFailedPhotoSaves(
  userId: number,
  createAPI: (uid: number, signal: AbortSignal) => ReturnType<typeof phoneAPI> = phoneAPI,
  createCloud: (uid: number, api: ReturnType<typeof phoneAPI>) => Pick<PhoneCloud, 'persistRowIfAbsent' | 'close'> = (uid, api) => new PhoneCloud(uid, api, () => {}, () => {}),
): Promise<FailedPhotoSave[]> {
  const pending = getFailedPhotoSaves(userId)
  if (!pending.length) return []
  const tasks = pending.map(item => {
    const task = persistDetachedPhoto(userId, item.job, item.image, createAPI, createCloud)
    trackPendingSave(userId, task)
    return task
  })
  await Promise.allSettled(tasks)
  return getFailedPhotoSaves(userId)
}

export interface SubmitPhotoJobOptions {
  userId: number
  payload: PhonePhotoJobPayload
  callerSink: PhonePhotoWorkspaceSink
  isSameAccount: () => boolean
  createAPI?: (uid: number, signal: AbortSignal) => ReturnType<typeof phoneAPI>
  createCloud?: (uid: number, api: ReturnType<typeof phoneAPI>) => Pick<PhoneCloud, 'persistRowIfAbsent' | 'close'>
}

export function submitPhonePhotoJob({
  userId,
  payload,
  callerSink,
  isSameAccount,
  createAPI = phoneAPI,
  createCloud = (uid, api) => new PhoneCloud(uid, api, () => {}, () => {}),
}: SubmitPhotoJobOptions): Promise<PhonePhotoJobResult> {
  const key = jobKey(userId, payload.request_id)
  const existing = activeJobs.get(key)
  if (existing) return existing.promise

  const jobController = new AbortController()
  const detachedAPI = createAPI(userId, jobController.signal)

  const promise = (async (): Promise<PhonePhotoJobResult> => {
    try {
      let resolvedPayload = payload
      if (!resolvedPayload.prompt && Array.isArray(resolvedPayload.fallback_messages) && resolvedPayload.fallback_messages.length > 0) {
        if (!resolvedPayload.chat_group_id || !resolvedPayload.chat_model) {
          throw new Error('角色没有给出画面描述，本次没有调用生图模型。')
        }
        const fallbackData = await detachedAPI.chat({
          group_id: resolvedPayload.chat_group_id,
          model: resolvedPayload.chat_model,
          messages: resolvedPayload.fallback_messages,
        }) as { choices?: Array<{ message?: { content?: string } }> }
        if (!isSameAccount()) {
          return { image: '', prompt: '', skipped: true, handledByDetachedSink: true }
        }
        const content = fallbackData?.choices?.[0]?.message?.content
        const { prompt: recovered, refused } = extractFallbackPhotoPrompt(content)
        if (!recovered) {
          if (refused) {
            return { image: '', prompt: '', skipped: true, handledByDetachedSink: activeSinks.get(userId) !== callerSink }
          }
          throw new Error('角色没有给出画面描述，本次没有调用生图模型。')
        }
        resolvedPayload = { ...resolvedPayload, prompt: recovered }
      }

      const { image } = await detachedAPI.image(resolvedPayload)
      if (!isSameAccount()) {
        return { image, prompt: resolvedPayload.prompt, handledByDetachedSink: true }
      }
      const currentSink = activeSinks.get(userId)
      if (currentSink === callerSink) {
        return { image, prompt: resolvedPayload.prompt, handledByDetachedSink: false }
      }
      if (currentSink) {
        currentSink.onDetachedResult(resolvedPayload, image)
        return { image, prompt: resolvedPayload.prompt, handledByDetachedSink: true }
      }
      const saveTask = persistDetachedPhoto(userId, resolvedPayload, image, createAPI, createCloud)
      trackPendingSave(userId, saveTask)
      await saveTask
      return { image, prompt: resolvedPayload.prompt, handledByDetachedSink: true }
    } finally {
      activeJobs.delete(key)
      notifyPending(userId)
      activeSinks.get(userId)?.onSettled?.()
    }
  })()

  activeJobs.set(key, { userId, payload, controller: jobController, promise })
  notifyPending(userId)
  return promise
}

export function resetPhonePhotoJobsForTests() {
  for (const job of activeJobs.values()) job.controller.abort()
  activeJobs.clear()
  activeSinks.clear()
  pendingSaves.clear()
  failedSaves.clear()
}
