import 'fake-indexeddb/auto'
import { webcrypto } from 'node:crypto'
import Dexie from 'dexie'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PhoneState, RecordChange } from '@/api/phone'
import { encodeRow, PhoneCloud, type Row } from '../cloud'

const bytes = (value: string) => new TextEncoder().encode(value).length
const message = (text: string | null, id = 1): Row => ['chatMessages', id, text === null ? null : { id, text }]
const image = 'data:image/png;base64,' + 'A'.repeat(1024)
const photo = (photoData: string, id = 1): Row => ['chatMessages', id, {
  id, messageData: { type: 'mirage_photo', content: '[图片]', photoData },
}]
function restoredPhoto(rows: Row[]) {
  return (rows[0][2] as { messageData: { photoRef: string; photoBytes: number } }).messageData
}
const sessions: PhoneCloud[] = []
let device = 0

// Model the account transaction, including idempotent retries and the rule
// permitting a net reduction when an expired plan is already over its limit.
function account() {
  let records = new Map<string, RecordChange>()
  let revision = 0
  let used = 0
  const state = async (): Promise<PhoneState> => ({
    revision, used_bytes: used, plan_gb: 1, paid_until: null, plan_version: 0,
    group_id: 0, plans: [], model: '', temperature: 0.7,
    image_group_id: 0, image_model: '', image_mode: 'off', image_daily_limit: 3, image_used_today: 0,
  })
  const api = {
    state,
    limit: 1e9,
    manifest: vi.fn(async (after: number) => [...records.values()]
      .filter(record => record.revision > after)
      .sort((a, b) => a.revision - b.revision).slice(0, 1000)
      .map(({ name, revision, value }) => ({ name, revision, size: value == null ? 0 : bytes(value) }))),
    read: vi.fn(async (names: string[]) => names.map(name => {
      const item = records.get(name)
      if (!item?.value) throw { reason: 'PHONE_CONFLICT' }
      return item
    })),
    save: vi.fn(async (changes: RecordChange[]) => {
      const next = new Map(records)
      let rev = revision
      const written: Record<string, number> = {}
      for (const { name, revision: expected, value } of changes) {
        const old = next.get(name)
        if ((old?.value ?? null) === value) {
          written[name] = old?.revision ?? 0
          continue
        }
        if ((old?.revision ?? 0) !== expected) throw { reason: 'PHONE_CONFLICT' }
        rev++
        next.set(name, { name, value, revision: rev })
        written[name] = rev
      }
      const size = [...next.values()].reduce((n, entry) => n + (entry.value ? bytes(entry.value) + 64 : 0), 0)
      if (size > api.limit && size > used) throw { reason: 'PHONE_QUOTA' }
      used = size
      records = next
      revision = rev
      return { ...await state(), written }
    }),
  }
  return api
}

// Separate IndexedDB names simulate separate browsers using the same server.
async function open(api: ReturnType<typeof account>, browser = ++device) {
  const status = vi.fn()
  const rows: Row[] = []
  const cloud = new PhoneCloud(browser, api, status, vi.fn())
  sessions.push(cloud)
  await cloud.open(async batch => { rows.push(...batch) })
  const write = async (...changes: Row[]) => {
    cloud.enqueue(changes)
    await cloud.flush()
  }
  return { cloud, browser, rows, status, write }
}

beforeEach(() => { vi.stubGlobal('crypto', webcrypto) })
afterEach(async () => {
  await Promise.all(sessions.splice(0).map(cloud => cloud.close()))
  vi.unstubAllGlobals()
})

describe('小手机云端同步', () => {
  it.each(['PHONE_INVALID', 'PHONE_CONFLICT'])('读取期间清单失效会重新分批，保留本机待上传记录 %s', async reason => {
    const api = account()
    const a = await open(api)
    const b = await open(api)
    api.save.mockRejectedValueOnce(new Error('离线'))
    await a.write(message('离线内容'))
    await a.cloud.close()
    await b.write(message('云端原文', 2))
    api.read.mockImplementationOnce(async () => {
      await b.write(message('云端更新', 2))
      throw { reason }
    })
    const recovered = await open(api, a.browser)
    expect(recovered.rows).toHaveLength(2)
    expect(recovered.rows).toEqual(expect.arrayContaining([message('云端更新', 2), message('离线内容')]))
    expect(recovered.status).toHaveBeenLastCalledWith('synced')
  })

  it('删除后旧设备不能重建，读到删除版本后允许显式重建', async () => {
    const api = account()
    const a = await open(api)
    const stale = await open(api)
    await a.write(message('原文'))
    await a.write(message(null))
    await stale.write(message('过期重建'))
    expect(stale.status).toHaveBeenLastCalledWith('conflict')
    const next = await open(api)
    expect(next.rows).toEqual([])
    expect(api.read).not.toHaveBeenCalled()
    await next.write(message('重新创建'))
    expect(api.save.mock.lastCall![0][0].revision).toBe(2)
    expect((await open(api)).rows).toEqual([message('重新创建')])
  })

  it('两台设备独立新增论坛和帖子，各自的主键及关联关系在恢复后保留', async () => {
    const api = account()
    const first = await open(api)
    const second = await open(api)
    const forum = (id: number, name: string): Row[] => [
      ['forums', id, { id, name }], ['forumPosts', id, { id, forumId: id, title: name }],
    ]
    const a = forum(231055802334001, '甲')
    const b = forum(323953123304002, '乙')
    await first.write(...a)
    await second.write(...b)
    expect((await open(api)).rows).toEqual(expect.arrayContaining([...a, ...b]))
  })

  it('清理两批之间另一台设备恢复同一张原图，后续删除旧分块不会破坏新图', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image), ...Array.from({ length: 199 }, (_, i) => message('待删', i + 2)))
    const commit = api.save.getMockImplementation()!
    api.save.mockImplementationOnce(async changes => {
      const receipt = await commit(changes)
      expect(changes).toHaveLength(200)
      expect(changes.every(item => item.name.startsWith('0') && item.value === null)).toBe(true)
      const other = await open(api)
      await other.write(photo(image))
      return receipt
    })
    await first.write(...Array.from({ length: 200 }, (_, i) => message(null, i + 1)))
    expect(first.status).toHaveBeenLastCalledWith('synced')
    const restored = await open(api)
    expect(restored.rows).toHaveLength(1)
    expect(await restored.cloud.photo(restoredPhoto(restored.rows).photoRef)).toBe(image)
    expect((await api.manifest(0)).filter(record => record.size)).toHaveLength(2)
  })

  it('冲突备份可恢复文字、偏好、大附件与原图，保留无关记录，拒绝跨账号或损坏的文件', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('初稿'), message('无关记录', 2))
    const other = await open(api)
    await first.write(message('云端修改'))
    const changes: Row[] = [message('本机草稿'), photo(image, 3), message('a'.repeat(4_200_000), 4), ['preferences', 'theme', 'sky']]
    await other.write(...changes)
    expect(other.status).toHaveBeenLastCalledWith('conflict')
    const data = JSON.parse(JSON.stringify(await other.cloud.backupPending()))
    expect(data.rows).toEqual(expect.arrayContaining(changes))
    await other.cloud.discardPending()
    await expect(first.cloud.restorePending(data)).rejects.toThrow('当前账号')
    const next = await open(api, other.browser)
    await expect(next.cloud.restorePending({ ...data, rows: [message('不能写入'), photo('')] })).rejects.toThrow('原图')
    await expect(next.cloud.restorePending({ ...data, rows: [['characters', 1, { id: 2 }]] })).rejects.toThrow('编号')
    await next.cloud.restorePending(data)
    expect(next.status).toHaveBeenLastCalledWith('synced')
    const restored = await open(api)
    expect(restored.rows).toEqual(expect.arrayContaining([changes[0], changes[2], changes[3], message('无关记录', 2)]))
    const picture = restored.rows.find(row => row[1] === 3)!
    expect(await restored.cloud.photo(restoredPhoto([picture]).photoRef)).toBe(image)
  })

  it('恢复冲突删除仍校验云端版本，旧页面不能删除新数据', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('初稿'))
    const other = await open(api)
    await first.write(message('云端新版'))
    await other.write(message(null))
    const backup = await other.cloud.backupPending()
    expect(backup.rows).toEqual([message(null)])
    await other.cloud.discardPending()
    const next = await open(api, other.browser)
    await first.write(message('再次编辑'))
    await next.cloud.restorePending(backup)
    expect(next.status).toHaveBeenLastCalledWith('conflict')
    expect((await open(api)).rows).toEqual([message('再次编辑')])
  })

  it('只修改图片说明的冲突备份需要下载完整原图，下载失败禁止丢弃', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image))
    const other = await open(api)
    const metadata = restoredPhoto(other.rows)
    const caption = (text: string): Row => ['chatMessages', 1, { id: 1, messageData: { ...metadata, photoCaption: text } }]
    await first.write(caption('云端'))
    await other.write(caption('本机'))
    api.read.mockRejectedValueOnce(new Error('下载失败'))
    await expect(other.cloud.backupPending()).rejects.toThrow('下载失败')
    await expect(other.cloud.discardPending()).rejects.toThrow('先备份')
    const backup = await other.cloud.backupPending()
    expect(backup.rows[0][2]).toMatchObject({ messageData: { photoCaption: '本机', photoData: image } })
    expect(restoredPhoto(backup.rows)).not.toHaveProperty('photoRef')
  })

  it('删除批次中某张图片版本冲突时保留整图，其他删除和下一次清理照常完成', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image), message('可删', 2), message('下次清理', 3))
    const second = await open(api)
    const row = second.rows.find(row => row[1] === 1)!
    const metadata = restoredPhoto([row])
    await first.write(['chatMessages', 1, { id: 1, messageData: { ...metadata, photoCaption: '新版' } }])
    await second.write(message(null), message(null, 2))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    expect((await open(api)).rows.map(row => row[1]).sort()).toEqual([1, 3])
    await second.write(message(null, 3))
    const latest = await open(api)
    expect(latest.rows).toHaveLength(1)
    expect(await latest.cloud.photo(metadata.photoRef)).toBe(image)
    expect(second.status).toHaveBeenLastCalledWith('conflict')
  })

  it('大图分批提交后索引冲突，放弃替换只回收新分块，并完整保留云端原图', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image))
    const second = await open(api)
    const newer = image + 'XXXX'
    await first.write(photo(newer))
    const before = await api.state()
    const replacement = image + 'X'.repeat(8 << 20)
    await second.write(photo(replacement))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    expect((await api.state()).used_bytes).toBeGreaterThan(before.used_bytes)
    const backup = await second.cloud.backupPending()
    expect(backup.rows).toEqual([photo(replacement)])
    await second.cloud.discardPending()
    expect((await api.state()).used_bytes).toBe(before.used_bytes)
    const restored = await open(api, second.browser)
    expect(await restored.cloud.photo(restoredPhoto(restored.rows).photoRef)).toBe(newer)
  })
  it('服务器空间紧张时保留本机修改，允许删除和重试，不提示购买个人套餐', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('旧消息'))
    api.save.mockRejectedValueOnce({ reason: 'PHONE_CAPACITY' })
    await first.write(message('本机待上传', 2))
    expect(first.status).toHaveBeenLastCalledWith('capacity')
    expect(JSON.stringify(await first.cloud.backupPending())).toContain('本机待上传')
    await first.write(message(null))
    expect(api.save.mock.calls[2][0][0].value).toBeNull()
    expect((await open(api)).rows).toEqual([message('本机待上传', 2)])
  })
  it('打开聊天只下载角色图片索引，按需分块读取，重复保存引用不重复上传原图', async () => {
    const api = account()
    const first = await open(api)
    const large = image + 'B'.repeat(4 << 20)
    await first.write(photo(large))
    const other = await open(api)
    const metadata = restoredPhoto(other.rows)
    expect(metadata.photoRef).toMatch(/^0[a-f0-9]{63}$/)
    expect(metadata.photoBytes).toBe(large.length)
    expect(metadata).not.toHaveProperty('photoData')
    expect(api.read.mock.calls).toEqual([[[metadata.photoRef]]])
    const uploads = api.save.mock.calls.length
    await other.write(other.rows[0])
    expect(api.save).toHaveBeenCalledTimes(uploads)
    await other.write(['chatMessages', 1, { id: 1, messageData: { ...metadata, photoCaption: '新描述' } }])
    expect(api.save.mock.lastCall?.[0].map(item => item.name)).toEqual([metadata.photoRef])
    expect(await other.cloud.photo(metadata.photoRef) === large).toBe(true)
    expect(api.read.mock.calls.slice(1).every(([names]) => names.every(name => name.startsWith('2')))).toBe(true)
    await expect(other.cloud.photo(api.read.mock.lastCall![0][0])).rejects.toThrow()
  })

  it('按读取上限合并三块图片，按索引顺序组装并拒绝损坏的分块', async () => {
    const api = account()
    const first = await open(api)
    const data = image + 'X'.repeat(8 << 20)
    await first.write(photo(data))
    const other = await open(api)
    const ref = restoredPhoto(other.rows).photoRef
    const read = api.read.getMockImplementation()!
    api.read.mockClear().mockImplementationOnce(async names => (await read(names)).reverse())
    expect(await other.cloud.photo(ref) === data).toBe(true)
    expect(api.read.mock.calls.map(([names]) => names.length)).toEqual([2, 1])
    api.read.mockImplementationOnce(async names => (await read(names)).map(item => ({ ...item, value: '损坏' })))
    await expect(other.cloud.photo(ref)).rejects.toThrow('尚未同步完成')
  })

  it('先读到的清单与后续返回的版本不同，重新扫描后才交给页面', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('原文'))
    const read = api.read.getMockImplementation()!
    api.read.mockImplementationOnce(async names => {
      await first.write(message('新版本'))
      return read(names)
    })
    expect((await open(api)).rows).toEqual([message('新版本')])
    expect(api.read).toHaveBeenCalledTimes(2)
  })

  it('新设备无需下载原图即可替换并在超额时彻底删除角色图片', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image))
    const other = await open(api)
    const ref = restoredPhoto(other.rows).photoRef
    await other.write(photo(image + 'AAAA'))
    expect((await api.manifest(0)).filter(item => item.size > 0)).toHaveLength(2)
    api.limit = 0
    await other.write(message(null))
    expect((await api.state()).used_bytes).toBe(0)
    expect(api.read.mock.calls).toEqual([[[ref]]])
    await expect(other.cloud.photo(ref)).rejects.toThrow()
  })

  it('不允许把别的消息的图片引用写入当前消息', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image))
    const other = await open(api)
    await other.write(['chatMessages', 2, other.rows[0][2]])
    expect(other.status).toHaveBeenLastCalledWith('conflict')
    expect(await api.manifest(0)).toHaveLength(2)
  })

  it('断网重开仍能查看本机待上传的角色图片，恢复连接后可在其他设备读取', async () => {
    const api = account()
    const first = await open(api)
    const save = api.save.getMockImplementation()!
    api.save.mockRejectedValue(new Error('离线'))
    await first.write(photo(image))
    await first.cloud.close()
    const again = await open(api, first.browser)
    const ref = restoredPhoto(again.rows).photoRef
    expect(await again.cloud.photo(ref)).toBe(image)
    expect(api.read).not.toHaveBeenCalled()
    expect(again.status).toHaveBeenLastCalledWith('pending')
    api.save.mockImplementation(save)
    await again.cloud.retry()
    expect(again.status).toHaveBeenLastCalledWith('synced')
    const remote = await open(api)
    expect(await remote.cloud.photo(ref)).toBe(image)
  })

  it('跨批次上传后超限仍可离线查看和备份整图，删除时回收部分上传的空间', async () => {
    const api = account()
    api.limit = (8 << 20) + 128
    const first = await open(api)
    const large = image + 'B'.repeat(8 << 20)
    await first.write(photo(large))
    expect(first.status).toHaveBeenLastCalledWith('quota')
    const firstBatch = api.save.mock.calls[0][0]
    expect(firstBatch.length).toBe(2)
    expect((await api.state()).used_bytes).toBe(firstBatch.reduce((total, part) => total + part.name.length + bytes(part.value!), 0))
    const reopened = await open(api, first.browser)
    const ref = restoredPhoto(reopened.rows).photoRef
    expect(await reopened.cloud.photo(ref) === large).toBe(true)
    expect(api.read).not.toHaveBeenCalled()
    const backup = await reopened.cloud.backupPending()
    expect(backup.rows).toEqual([photo(large)])
    await reopened.write(message(null))
    expect((await api.state()).used_bytes).toBe(0)
    expect((await api.manifest(0)).filter(item => item.size > 0)).toHaveLength(0)
  })

  it('按需读取失败可重试，同一时刻只加载一张，成功后不长期保存图片副本', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image))
    const remote = await open(api)
    const ref = restoredPhoto(remote.rows).photoRef
    api.read.mockClear().mockRejectedValueOnce(new Error('连接中断'))
    await expect(remote.cloud.photo(ref)).rejects.toThrow('连接中断')
    expect(await remote.cloud.photo(ref)).toBe(image)
    expect(await remote.cloud.photo(ref)).toBe(image)
    expect(api.read).toHaveBeenCalledTimes(3)
  })

  it('多设备冲突时本地备份保留新图，原图仍在云端', async () => {
    const api = account()
    const first = await open(api)
    const second = await open(api)
    await first.write(photo(image))
    const replacement = image + 'BBBB'
    await second.write(photo(replacement))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    expect((await second.cloud.backupPending()).rows).toEqual([photo(replacement)])
    await second.cloud.discardPending()
    const other = await open(api)
    expect(await other.cloud.photo(restoredPhoto(other.rows).photoRef)).toBe(image)
  })

  it('两张大图开头分块相同时，替换冲突仍能离线备份完整新图', async () => {
    const api = account()
    const first = await open(api)
    const common = image + 'C'.repeat(4 << 20)
    await first.write(photo(common + 'AAAA'))
    const second = await open(api)
    await first.write(photo(common + 'BBBB'))
    await second.write(photo(common + 'CCCC'))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    const backup = await second.cloud.backupPending()
    expect(backup.rows).toEqual([photo(common + 'CCCC')])
    expect(await second.cloud.photo(restoredPhoto(second.rows).photoRef) === common + 'CCCC').toBe(true)
  })

  it('另一设备删除图片后不能用旧引用重建，重新打开时清除本地索引', async () => {
    const api = account()
    const first = await open(api)
    await first.write(photo(image))
    const second = await open(api)
    const ref = restoredPhoto(second.rows).photoRef
    await first.write(message(null))
    await expect(second.cloud.photo(ref)).rejects.toThrow()
    const reopened = await open(api, second.browser)
    expect(reopened.rows).toEqual([])
    await expect(reopened.cloud.photo(ref)).rejects.toThrow()
    await reopened.write(second.rows[0])
    expect(reopened.status).toHaveBeenLastCalledWith('conflict')
    expect((await api.state()).used_bytes).toBe(0)
  })

  it('用户图片保留原有存储方式', async () => {
    const api = account()
    const first = await open(api)
    const row: Row = ['chatMessages', 1, { messageData: { type: 'user_photo', photoData: image } }]
    await first.write(row)
    expect((await open(api)).rows).toEqual([row])
    expect(await api.manifest(0)).toHaveLength(1)
  })
  it('换设备可恢复、更新和删除聊天，同设备重新打开只读取变更', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('第一条'), message('第二条', 2))
    const second = await open(api)
    expect(second.rows).toEqual(expect.arrayContaining([message('第一条'), message('第二条', 2)]))
    await second.write(message('更新'), message(null, 2))
    const again = await open(api, first.browser)
    expect(again.rows).toEqual([message('更新')])
    expect(api.read.mock.lastCall?.[0]).toHaveLength(1)
    await open(api, first.browser)
    expect(api.read).toHaveBeenCalledTimes(2)
  })

  it('切换账号不会读取或上传其他账号的离线消息', async () => {
    const alice = account()
    const bob = account()
    const first = await open(alice)
    alice.save.mockRejectedValueOnce(new Error('断网'))
    await first.write(message('仅自己可见'))
    expect(first.status).toHaveBeenLastCalledWith('pending')
    await first.cloud.close()
    const second = await open(bob)
    expect(second.rows).toEqual([])
    expect(bob.save).not.toHaveBeenCalled()
    const reopened = await open(alice, first.browser)
    expect(reopened.rows).toEqual([message('仅自己可见')])
    expect(reopened.status).toHaveBeenLastCalledWith('synced')
  })

  it('丢回执后继续编辑并刷新，先确认原请求，再提交新版本', async () => {
    const api = account()
    const first = await open(api)
    const commit = api.save.getMockImplementation()!
    api.save.mockImplementationOnce(async changes => {
      await commit(changes)
      throw new Error('响应丢失')
    })
    await first.write(message('已提交'))
    await first.write(message('继续编辑'))
    await first.cloud.close()
    const second = await open(api, first.browser)
    expect(second.status).toHaveBeenLastCalledWith('synced')
    expect(api.save.mock.calls[1]).toEqual(api.save.mock.calls[0])
    expect((await api.state()).revision).toBe(2)
    expect((await open(api)).rows).toEqual([message('继续编辑')])
  })

  it('多设备并发编辑同一条消息保留云端版本，备份后可重新读取', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('初稿'))
    const second = await open(api)
    await first.write(message('云端版本'))
    await second.write(message('本机草稿'))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    expect(JSON.stringify(await second.cloud.backupPending())).toContain('本机草稿')
    await second.cloud.discardPending()
    expect((await open(api, second.browser)).rows).toEqual([message('云端版本')])
  })

  it('两个标签页分别写消息可共存，同一条消息的早期快照不能覆盖另一个标签页', async () => {
    const api = account()
    const first = await open(api)
    const second = await open(api, first.browser)
    await Promise.all([first.write(message('甲')), second.write(message('乙', 2))])
    await second.write(message('过期标签页'))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    expect(JSON.stringify(await second.cloud.backupPending())).toContain('过期标签页')
    await second.cloud.discardPending()
    expect((await open(api)).rows).toEqual(expect.arrayContaining([message('甲'), message('乙', 2)]))
  })

  it('另一个标签页尚未上传时保留两份修改，处理冲突不删除先写入的消息', async () => {
    const api = account()
    const first = await open(api)
    const second = await open(api, first.browser)
    api.save.mockRejectedValueOnce(new Error('离线'))
    await first.write(message('待发送'))
    await second.write(message('冲突副本'))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    expect(JSON.stringify(await second.cloud.backupPending())).toContain('冲突副本')
    await expect(second.cloud.discardPending()).rejects.toThrow('未确认的上传')
    await first.cloud.retry()
    await second.cloud.discardPending()
    expect((await open(api)).rows).toEqual([message('待发送')])
  })

  it('套餐过期后即使仍超限也允许清理，新增内容继续留在本地直到空间足够', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('a'.repeat(500)), message('b'.repeat(500), 2))
    api.limit = 120
    await first.write(message('待上传', 3))
    expect(first.status).toHaveBeenLastCalledWith('quota')
    await first.write(message(null))
    expect((await open(api)).rows).toEqual([message('b'.repeat(500), 2)])
    expect(first.status).toHaveBeenLastCalledWith('quota')
    await first.write(message(null, 2))
    expect(first.status).toHaveBeenLastCalledWith('synced')
    expect((await open(api)).rows).toEqual([message('待上传', 3)])
  })

  it('其他记录的修改发生冲突，仍可清理无冲突的附件', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('原文'), message('x'.repeat(4_200_000), 2))
    const second = await open(api)
    await first.write(message('云端修改'))
    api.limit = 10
    await second.write(message('本机修改'))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    await second.write(message(null, 2))
    expect(second.status).toHaveBeenLastCalledWith('conflict')
    expect((await open(api)).rows).toEqual([message('云端修改')])
    expect((await api.manifest(0)).filter(item => item.size > 0)).toHaveLength(1)
    expect(JSON.stringify(await second.cloud.backupPending())).toContain('本机修改')
  })

  it('清理时前一个写入还在等待超额回执，清理请求不会被阻塞', async () => {
    const api = account()
    const first = await open(api)
    await first.write(message('旧数据'))
    api.limit = 10
    const commit = api.save.getMockImplementation()!
    api.save.mockImplementationOnce(async changes => {
      first.cloud.enqueue([message(null)])
      await first.cloud.backupPending()
      return commit(changes)
    })
    await first.write(message('新增', 2))
    expect((await api.state()).used_bytes).toBe(0)
    expect(first.status).toHaveBeenLastCalledWith('quota')
    api.limit = 1e9
    await first.cloud.retry()
    expect((await open(api)).rows).toEqual([message('新增', 2)])
  })

  it('分页同步超过一千条消息，每次读写最多两百条', async () => {
    const api = account()
    const first = await open(api)
    await first.write(...Array.from({ length: 1001 }, (_, i) => message('分页', i)))
    expect((await open(api)).rows).toHaveLength(1001)
    expect(api.manifest.mock.lastCall).toEqual([1000])
    expect(api.save.mock.calls.map(([edits]) => edits.length)).toEqual([200, 200, 200, 200, 200, 1])
    expect(api.read.mock.calls.map(([names]) => names.length)).toEqual([200, 200, 200, 200, 200, 1])
  })

  it('大附件跨批次保留表情字符，替换和删除后旧分块不占用空间', async () => {
    const api = account()
    const first = await open(api)
    const attachment = '🌙'.repeat(2_150_000)
    await first.write(message(attachment))
    expect(api.save.mock.calls.length).toBeGreaterThan(1)
    for (const [changes] of api.save.mock.calls) {
      const sizes = changes.map(edit => bytes(edit.value!))
      expect(Math.max(...sizes)).toBeLessThanOrEqual(4 << 20)
      expect(sizes.reduce((a, b) => a + b, 0)).toBeLessThanOrEqual(8 << 20)
    }
    expect((await open(api)).rows).toEqual([message(attachment)])
    await first.write(message('已替换'))
    expect((await api.manifest(0)).filter(item => item.size > 0)).toHaveLength(1)
    await first.write(message(null))
    expect((await api.state()).used_bytes).toBe(0)
  })

  it('从旧版 v1 IndexedDB（仅含 records: name, dirty）无损升级到 v2，写入不再报本地写入失败', async () => {
    const api = account()
    const uid = ++device
    const cleanRow = message('云端已有', 1)
    const dirtyRow = message('离线未传', 2)
    const cleanEncoded = await encodeRow(cleanRow)
    const dirtyEncoded = await encodeRow(dirtyRow)
    const [cleanName, cleanVal] = [...cleanEncoded.entries()][0]
    const [dirtyName, dirtyVal] = [...dirtyEncoded.entries()][0]
    await api.save([{ name: cleanName, revision: 0, value: cleanVal }])

    const legacy = new Dexie(`mirage-phone-${uid}`)
    legacy.version(1).stores({ records: 'name, dirty' })
    await legacy.table('records').bulkPut([
      { name: cleanName, revision: 1, value: cleanVal, dirty: 0, stage: 1, stamp: '' },
      { name: dirtyName, revision: 0, value: dirtyVal, dirty: 1, stage: 1, stamp: '' },
    ])
    legacy.close()

    const status = vi.fn()
    const rows: Row[] = []
    const cloud = new PhoneCloud(uid, api, status, () => {})
    sessions.push(cloud)
    await cloud.open(async batch => { rows.push(...batch) })
    expect(status).not.toHaveBeenCalledWith('failed')
    expect(status).toHaveBeenLastCalledWith('synced')
    expect(rows).toEqual(expect.arrayContaining([cleanRow, dirtyRow]))

    // Subsequent writes succeed without NotFoundError on missing drafts/outbox stores.
    cloud.enqueue([['preferences', 'soundEnabled', 'true']])
    await cloud.flush()
    expect(status).not.toHaveBeenCalledWith('failed')
    expect(status).toHaveBeenLastCalledWith('synced')
    expect((await open(api)).rows).toEqual(expect.arrayContaining([
      cleanRow, dirtyRow, ['preferences', 'soundEnabled', 'true'],
    ]))
  })

  it('缺少 crypto.subtle 和 crypto.randomUUID 时仍可完成编码与同步', async () => {
    const originalCrypto = globalThis.crypto
    vi.stubGlobal('crypto', { getRandomValues: originalCrypto.getRandomValues.bind(originalCrypto) })
    try {
      const api = account()
      const client = await open(api)
      await client.write(message('非安全上下文消息', 7))
      expect(client.status).not.toHaveBeenCalledWith('failed')
      expect(client.status).toHaveBeenLastCalledWith('synced')
      expect((await open(api)).rows).toEqual([message('非安全上下文消息', 7)])
    } finally {
      vi.stubGlobal('crypto', originalCrypto)
    }
  })
})
