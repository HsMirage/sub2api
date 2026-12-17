import 'fake-indexeddb/auto'
import Dexie from 'dexie'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PhoneCloud, type Row } from '../cloud'
import {
  attachPhonePhotoWorkspace,
  detachPhonePhotoWorkspace,
  getFailedPhotoSaves,
  getPendingPhotoChatIds,
  persistQueuedPhotoResults,
  resetPhonePhotoJobsForTests,
  retryFailedPhotoSaves,
  submitPhonePhotoJob,
  waitForPendingPhotoSaves,
  type PhonePhotoJobPayload,
  type PhonePhotoWorkspaceSink,
} from '../photoJobs'

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=='

function fakeServer() {
  let revision = 0
  const store = new Map<string, { name: string; revision: number; value: string }>()
  return {
    store,
    manifest: vi.fn(async (after: number) => [...store.values()]
      .filter(entry => entry.revision > after)
      .sort((a, b) => a.revision - b.revision)
      .map(({ name, revision: rev, value }) => ({ name, revision: rev, size: value.length }))),
    read: vi.fn(async (names: string[]) => names.flatMap(name => {
      const entry = store.get(name)
      return entry ? [entry] : []
    })),
    save: vi.fn(async (changes: Array<{ name: string; revision: number; value: string | null }>) => {
      const written: Record<string, number> = {}
      for (const change of changes) {
        revision += 1
        written[change.name] = revision
        if (change.value == null) store.delete(change.name)
        else store.set(change.name, { name: change.name, revision, value: change.value })
      }
      return {
        revision,
        written,
        used_bytes: 1024,
        plan_gb: 1,
        paid_until: null,
        plan_version: 1,
        plans: [],
        group_id: 1,
        model: 'gpt-4o',
        temperature: 0.7,
        image_group_id: 2,
        image_model: 'img-1',
        image_mode: 'request' as const,
        image_daily_limit: 10,
        image_used_today: 1,
      }
    }),
    state: vi.fn(),
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const usedUserIds: number[] = []
let nextUserId = 91001
function allocUserId() {
  const id = nextUserId++
  usedUserIds.push(id)
  return id
}

afterEach(async () => {
  resetPhonePhotoJobsForTests()
  while (usedUserIds.length) {
    const uid = usedUserIds.pop()!
    await Dexie.delete(`mirage-phone-${uid}`)
  }
})

describe('photoJobs 后台生图宿主托管', () => {
  it('退出幻境空间后生图完成，自动持久化到本地与云端，重进空间后可在原对话框看到图片', async () => {
    const userId = allocUserId()
    const server = fakeServer()
    const imageGate = deferred<{ image: string }>()
    const sink1: PhonePhotoWorkspaceSink = {
      onPendingChange: vi.fn(),
      onDetachedResult: vi.fn(),
      onSettled: vi.fn(),
    }
    attachPhonePhotoWorkspace(userId, sink1)

    const payload: PhonePhotoJobPayload = {
      chat_id: 'char-a',
      message_order: 3,
      request_id: 'req-detach-1',
      group_id: 2,
      model: 'img-1',
      prompt: '窗边暖光半身自拍',
      trigger: 'request',
    }
    const createAPI = vi.fn((_uid: number, _signal: AbortSignal) => ({
      ...server,
      image: vi.fn(() => imageGate.promise),
      chat: vi.fn(),
    }) as never)

    const jobPromise = submitPhonePhotoJob({
      userId,
      payload,
      callerSink: sink1,
      isSameAccount: () => true,
      createAPI,
    })
    expect(getPendingPhotoChatIds(userId)).toEqual(['char-a'])

    // 用户退出幻境空间（卸载 PhoneWorkspace）
    detachPhonePhotoWorkspace(userId, sink1)

    // 后端在用户退出后返回图片
    imageGate.resolve({ image: PNG })
    const result = await jobPromise
    expect(result).toEqual({ image: PNG, prompt: '窗边暖光半身自拍', handledByDetachedSink: true })
    expect(sink1.onDetachedResult).not.toHaveBeenCalled()
    await waitForPendingPhotoSaves(userId)

    // 用户重新进入幻境空间：新 PhoneCloud 打开并恢复记录，能读回原图
    const restored: Row[] = []
    const cloud = new PhoneCloud(userId, server as never, () => {}, () => {})
    await cloud.open(async rows => { restored.push(...rows) })
    const photoRow = restored.find(row => row[0] === 'chatMessages')
    expect(photoRow).toBeDefined()
    const record = photoRow![2] as {
      characterId: string
      messageOrder: number
      originalMessageId: string
      messageData: { type: string; photoRef: string; photoCaption: string; sender: string }
    }
    expect(record.characterId).toBe('char-a')
    expect(record.messageOrder).toBe(3)
    expect(record.originalMessageId).toBe('photo-req-detach-1')
    expect(record.messageData.type).toBe('mirage_photo')
    expect(record.messageData.sender).toBe('received')
    expect(record.messageData.photoCaption).toBe('窗边暖光半身自拍')
    expect(await cloud.photo(record.messageData.photoRef)).toBe(PNG)
    await cloud.close()
  })

  it('退出后在出图前重新进入幻境空间，立即恢复生图状态并在完成后实时送达新工作区', async () => {
    const userId = allocUserId()
    const imageGate = deferred<{ image: string }>()
    const sink1: PhonePhotoWorkspaceSink = { onPendingChange: vi.fn(), onDetachedResult: vi.fn() }
    const sink2: PhonePhotoWorkspaceSink = { onPendingChange: vi.fn(), onDetachedResult: vi.fn(), onSettled: vi.fn() }
    attachPhonePhotoWorkspace(userId, sink1)

    const payload: PhonePhotoJobPayload = {
      chat_id: 'char-a',
      request_id: 'req-reattach-1',
      group_id: 2,
      model: 'img-1',
      prompt: '雨后街角回眸',
      trigger: 'request',
    }
    const jobPromise = submitPhonePhotoJob({
      userId,
      payload,
      callerSink: sink1,
      isSameAccount: () => true,
      createAPI: () => ({ image: vi.fn(() => imageGate.promise) }) as never,
    })

    detachPhonePhotoWorkspace(userId, sink1)
    attachPhonePhotoWorkspace(userId, sink2)
    expect(sink2.onPendingChange).toHaveBeenCalledWith(['char-a'])

    imageGate.resolve({ image: PNG })
    const result = await jobPromise
    expect(result.handledByDetachedSink).toBe(true)
    expect(sink2.onDetachedResult).toHaveBeenCalledWith(payload, PNG)
    expect(sink2.onPendingChange).toHaveBeenLastCalledWith([])
    expect(sink2.onSettled).toHaveBeenCalledTimes(1)
  })

  it('在提示词补全（fallback）阶段退出幻境空间，宿主仍继续补全画面描述并完成生图落盘', async () => {
    const userId = allocUserId()
    const server = fakeServer()
    const chatGate = deferred<{ choices: Array<{ message: { content: string } }> }>()
    const imageMock = vi.fn(async () => ({ image: PNG }))
    const sink1: PhonePhotoWorkspaceSink = { onPendingChange: vi.fn(), onDetachedResult: vi.fn() }
    attachPhonePhotoWorkspace(userId, sink1)

    const jobPromise = submitPhonePhotoJob({
      userId,
      payload: {
        chat_id: 'char-b',
        message_order: 7,
        request_id: 'req-fallback-1',
        group_id: 2,
        model: 'img-1',
        prompt: '',
        trigger: 'request',
        chat_group_id: 1,
        chat_model: 'gpt-4o',
        fallback_messages: [{ role: 'user', content: '补全画面描述' }],
      },
      callerSink: sink1,
      isSameAccount: () => true,
      createAPI: () => ({
        ...server,
        chat: vi.fn(() => chatGate.promise),
        image: imageMock,
      }) as never,
    })

    // 仍在补全提示词阶段用户就退出幻境空间
    detachPhonePhotoWorkspace(userId, sink1)

    chatGate.resolve({ choices: [{ message: { content: '[[MIRAGE_PHOTO:晚霞海边的胶片半身自拍]]' } }] })
    const result = await jobPromise
    expect(imageMock).toHaveBeenCalledWith(expect.objectContaining({ prompt: '晚霞海边的胶片半身自拍' }))
    expect(result.prompt).toBe('晚霞海边的胶片半身自拍')
    await waitForPendingPhotoSaves(userId)

    const restored: Row[] = []
    const cloud = new PhoneCloud(userId, server as never, () => {}, () => {})
    await cloud.open(async rows => { restored.push(...rows) })
    const record = restored.find(row => row[0] === 'chatMessages')?.[2] as {
      characterId: string
      messageData: { photoCaption: string; photoRef: string }
    }
    expect(record.characterId).toBe('char-b')
    expect(record.messageData.photoCaption).toBe('晚霞海边的胶片半身自拍')
    expect(await cloud.photo(record.messageData.photoRef)).toBe(PNG)
    await cloud.close()
  })

  it('账号退出或切换时中止并丢弃旧账号后台任务，不会跨账号写入', async () => {
    const userA = allocUserId()
    const userB = allocUserId()
    let sameAccount = true
    let aborted = false
    const imageGate = deferred<{ image: string }>()
    const persistSpy = vi.fn()
    const sinkA: PhonePhotoWorkspaceSink = { onPendingChange: vi.fn(), onDetachedResult: vi.fn() }
    attachPhonePhotoWorkspace(userA, sinkA)

    const jobPromise = submitPhonePhotoJob({
      userId: userA,
      payload: {
        chat_id: 'char-a',
        request_id: 'req-cross-1',
        group_id: 2,
        model: 'img-1',
        prompt: '测试',
        trigger: 'request',
      },
      callerSink: sinkA,
      isSameAccount: () => sameAccount,
      createAPI: (_uid, signal) => {
        signal.addEventListener('abort', () => { aborted = true })
        return { image: vi.fn(() => imageGate.promise) } as never
      },
      createCloud: () => ({ persistRowIfAbsent: persistSpy, close: vi.fn() }),
    })

    sameAccount = false
    detachPhonePhotoWorkspace(userA, sinkA)
    attachPhonePhotoWorkspace(userB, { onPendingChange: vi.fn(), onDetachedResult: vi.fn() })
    expect(aborted).toBe(true)

    imageGate.resolve({ image: PNG })
    await jobPromise
    expect(persistSpy).not.toHaveBeenCalled()
  })

  it('工作区就绪前再次卸载时，已排队结果会转交离线持久化并在下次打开前完成', async () => {
    const userId = allocUserId()
    const server = fakeServer()
    persistQueuedPhotoResults(
      userId,
      [{
        job: {
          chat_id: 'char-q',
          request_id: 'req-queued-1',
          group_id: 2,
          model: 'img-1',
          prompt: '咖啡馆窗边',
          trigger: 'request',
        },
        image: PNG,
      }],
      () => server as never,
    )
    await waitForPendingPhotoSaves(userId)

    const restored: Row[] = []
    const cloud = new PhoneCloud(userId, server as never, () => {}, () => {})
    await cloud.open(async rows => { restored.push(...rows) })
    const record = restored.find(row => row[0] === 'chatMessages')?.[2] as {
      characterId: string
      messageData: { photoCaption: string }
    }
    expect(record.characterId).toBe('char-q')
    expect(record.messageData.photoCaption).toBe('咖啡馆窗边')
    await cloud.close()
  })

  it('本地分块写入失败时保留照片与错误状态，重连后重试可完整恢复', async () => {
    const userId = allocUserId()
    const server = fakeServer()
    const onSaveFailed = vi.fn()
    attachPhonePhotoWorkspace(userId, { onPendingChange: vi.fn(), onDetachedResult: vi.fn(), onSaveFailed })

    persistQueuedPhotoResults(
      userId,
      [{
        job: {
          chat_id: 'char-retry',
          request_id: 'req-retry-1',
          group_id: 2,
          model: 'img-1',
          prompt: '雨夜路灯',
          trigger: 'request',
        },
        image: PNG,
      }],
      () => server as never,
      () => ({
        persistRowIfAbsent: vi.fn(async () => { throw new Error('QuotaExceededError') }),
        close: vi.fn(async () => {}),
      }),
    )
    await waitForPendingPhotoSaves(userId)

    expect(onSaveFailed).toHaveBeenCalledWith('QuotaExceededError')
    expect(getFailedPhotoSaves(userId)).toHaveLength(1)

    // 切换到另一个账号时，保留原账号已完成图片的失败记录，不跨账号重试也不清空
    const otherUserId = allocUserId()
    attachPhonePhotoWorkspace(otherUserId, { onPendingChange: vi.fn(), onDetachedResult: vi.fn() })
    expect(getFailedPhotoSaves(otherUserId)).toEqual([])
    expect(getFailedPhotoSaves(userId)).toHaveLength(1)

    const remaining = await retryFailedPhotoSaves(userId, () => server as never)
    expect(remaining).toEqual([])
    expect(getFailedPhotoSaves(userId)).toEqual([])

    const restored: Row[] = []
    const cloud = new PhoneCloud(userId, server as never, () => {}, () => {})
    await cloud.open(async rows => { restored.push(...rows) })
    const record = restored.find(row => row[0] === 'chatMessages')?.[2] as {
      characterId: string
      messageData: { photoCaption: string; photoRef: string }
    }
    expect(record.characterId).toBe('char-retry')
    expect(record.messageData.photoCaption).toBe('雨夜路灯')
    expect(await cloud.photo(record.messageData.photoRef)).toBe(PNG)
    await cloud.close()
  })
})
