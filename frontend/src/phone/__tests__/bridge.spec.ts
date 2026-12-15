import 'fake-indexeddb/auto'
import type Dexie from 'dexie'
import { afterEach, describe, expect, it, vi } from 'vitest'

let database: Dexie
async function phone() {
  vi.resetModules()
  const parent = {}
  const receiveMiragePhoto = vi.fn()
  const mirageNavigate = vi.fn()
  const frame = Object.assign(new EventTarget(), {
    parent, location, receiveMiragePhoto, mirageNavigate,
    phoneReady: vi.fn(), mountMirageNavigation: vi.fn(),
    refreshPhotoStatus: vi.fn(), publishMirageInbox: vi.fn(), showToast: vi.fn(),
  })
  vi.stubGlobal('window', frame)
  document.body.innerHTML = '<script id="application" type="text/plain"></script>'
  await import('../../../phone/bridge.js')
  database = frame.db
  const port = { postMessage: vi.fn(), onmessage: vi.fn() }
  frame.dispatchEvent(Object.assign(new Event('message'), {
    source: parent, origin: location.origin, data: 'mirage-phone', ports: [port],
  }))
  const send = (type: string, payload: unknown) => port.onmessage({ data: { type, payload } })
  send('restore', [['characters', 'original', { id: 'original' }]])
  send('start', { image_model: 'test', image_group_id: 1, image_mode: 'auto', image_daily_limit: 2, image_used_today: 0 })
  await vi.waitFor(() => expect(port.postMessage).toHaveBeenCalledWith({ type: 'ready', payload: undefined }))
  expect(port.postMessage.mock.calls.map(([message]) => message.type)).toEqual(['connected', 'restored', 'ready'])
  port.postMessage.mockClear()
  return { frame, send, post: port.postMessage, table: database.table('characters') }
}
afterEach(async () => {
  vi.unstubAllGlobals()
  document.body.replaceChildren()
  await database?.delete()
})

describe('小手机页面通信', () => {
  it('切换角色等待选择开场白时，原聊天仍可收到图片', async () => {
    const { frame, send, post } = await phone()
    const turn = frame.prepareMiragePhotoTurn('original', '发一张照片', 'message-1')
    turn.read('["好的","[[MIRAGE_PHOTO:云朵]]"]')
    const completed = turn.send()
    const { id, request_id } = post.mock.calls[0][0].payload
    let resume!: () => void
    frame.mirageNavigate.mockImplementation(() => new Promise<void>(resolve => { resume = resolve }))
    send('navigate', { type: 'chat', id: 'next' })
    await vi.waitFor(() => expect(frame.mirageNavigate).toHaveBeenCalledOnce())
    await send('flush', { id: 10 })
    expect(post).toHaveBeenLastCalledWith({ type: 'flushed', payload: { id: 10, error: expect.stringContaining('图片') } })
    send('answer', { id, data: { image: 'photo' } })
    await completed
    expect(frame.receiveMiragePhoto).toHaveBeenCalledWith('original', 'photo', request_id, '云朵')
    resume()
  })

  it('重启前等待读取中的批次和随后提交的修改，最后才确认已送达', async () => {
    const { send, post, table } = await phone()
    let resume!: () => void
    vi.spyOn(table, 'bulkGet').mockImplementationOnce(() => new Promise(resolve => {
      resume = () => resolve([{ id: 'one' }])
    }))
    await table.add({ id: 'one' })
    await vi.waitFor(() => expect(table.bulkGet).toHaveBeenCalledOnce())
    const flushed = send('flush', { id: 1 })
    await table.add({ id: 'two' })
    expect(post).not.toHaveBeenCalled()
    resume()
    await flushed
    expect(post.mock.calls.map(([message]) => message)).toEqual([
      { type: 'changes', payload: [['characters', 'one', { id: 'one' }]] },
      { type: 'changes', payload: [['characters', 'two', { id: 'two' }]] },
      { type: 'flushed', payload: { id: 1 } },
    ])
  })

  it('读取失败时拒绝重启，重试可重新发送未送达的记录', async () => {
    const { send, post, table } = await phone()
    const read = vi.spyOn(table, 'bulkGet').mockRejectedValue(new Error('读取失败'))
    await table.delete('original')
    await vi.waitFor(() => expect(post).toHaveBeenCalledWith({ type: 'error', payload: expect.any(String) }))
    await send('flush', { id: 2 })
    expect(post).toHaveBeenLastCalledWith({ type: 'flushed', payload: { id: 2, error: expect.any(String) } })
    read.mockRestore()
    await send('flush', { id: 3 })
    expect(post).toHaveBeenCalledWith({ type: 'changes', payload: [['characters', 'original', null]] })
    expect(post).toHaveBeenLastCalledWith({ type: 'flushed', payload: { id: 3 } })
  })

  it('不透明沙盒 iframe 缺少 crypto.randomUUID 时仍可安全生成 UUID 和消息主键', async () => {
    const originalCrypto = globalThis.crypto
    vi.stubGlobal('crypto', { getRandomValues: originalCrypto.getRandomValues.bind(originalCrypto) })
    try {
      const { frame } = await phone()
      const uuid = frame.phoneRandomUUID()
      expect(uuid).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
      const msg: { id?: string; content: string } = { content: '你好' }
      const key = frame.phoneMessageKey('chat-1', msg)
      expect(msg.id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
      expect(key).toBe(JSON.stringify(['chat-1', msg.id]))
    } finally {
      vi.stubGlobal('crypto', originalCrypto)
    }
  })
})
