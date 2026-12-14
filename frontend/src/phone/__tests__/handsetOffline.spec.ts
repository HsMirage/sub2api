import 'fake-indexeddb/auto'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import Dexie from 'dexie'
import { afterEach, describe, expect, it, vi } from 'vitest'

const handset = readFileSync('phone/handset.js', 'utf8')
const source = [
  'chatRow', 'saveOfflineMessages', 'regenerateLastOfflineMessage', 'regenerateOfflineMessage',
  'generateOfflineResponse', 'generateOfflineContinuation', 'deleteOfflineMessages', 'deleteOfflineMessage',
  'confirmOfflineMultiDelete', 'resetOfflineUISettings', 'loadAndApplyOfflineUISettings', 'saveOfflineUISettingsToDB',
].map(name => {
  const match = handset.match(new RegExp(`^(?:async )?function ${name}\\([\\s\\S]*?^\\}`, 'm'))
  if (!match) throw Error(name)
  return match[0]
}).join('\n')
const opened: Dexie[] = []
async function start() {
  const db = new Dexie(crypto.randomUUID())
  db.version(1).stores(JSON.parse(readFileSync('phone/schema.json', 'utf8')))
  opened.push(db)
  const history = ['你好', '你好', '旧回复'].map((content, i) => ({
    id: 100 + i, timestamp: 5000 + i, content, sender: i === 2 ? 'received' : 'sent', isOfflineMode: true,
  }))
  const messages = history.map(item => ({ ...item, id: String(item.id), sender: item.sender === 'sent' ? 'user' : 'ai' }))
  const p = {
    db, document, localStorage, window: {}, windowId: 'main', confirm: () => true, currentSessionStartTime: 1,
    currentChatCharacter: { id: 'a', name: '青禾' }, chatMessages: { a: history }, offlineMessages: messages,
    offlineCurrentMessages: messages.slice(1), offlineHistoryMessages: messages.slice(0, 1),
    offlineHistoryTotalCount: 1, offlineHistoryLoadedCount: 1, selectedOfflineMessageIds: new Set(['100']),
    isOfflineMultiSelectMode: true, selectedOfflinePresets: [], showToast: vi.fn(), showRegenerateModal: async () => '再短一些',
    showOfflineLoadingMessage: vi.fn(), hideOfflineLoadingMessage: vi.fn(), renderOfflineMessages: vi.fn(),
    scrollOfflineMessagesToBottom: vi.fn(), getCurrentChatSettings: () => ({ enableDynamicMemory: false }),
    isBlocked: () => false, safeExtractMessageContent: (item: { content: string }) => item.content,
    callOfflineChatAPI: vi.fn(async (_prompt: string) => '新回复'),
    phoneMessageKey: (id: string, item: { id: number }) => JSON.stringify([id, item.id]),
    offlineUISettings: { wallpaperData: '壁纸', fontSize: 27 }, applyOfflineUISettings: vi.fn(),
    updateOfflineUISettingsForm: vi.fn(), updateOfflinePreview: vi.fn(),
  }
  const actions = runInNewContext(source + '\n;this', p)
  await db.table('chatMessages').bulkAdd(history.map((item, i) => actions.chatRow('a', item, i)))
  actions.saveOfflineMessages()
  return { db, p, actions, stored: () => db.table('chatMessages').orderBy('timestamp').toArray() }
}
afterEach(async () => {
  await Promise.all(opened.splice(0).map(db => db.delete()))
  document.body.replaceChildren()
  localStorage.clear()
  vi.restoreAllMocks()
})

describe('线下聊天', () => {
  it.each(['regenerateLastOfflineMessage', 'regenerateOfflineMessage'])('%s 请求失败和空回复都保留原文', async name => {
    const { p, actions, stored } = await start()
    const before = await stored()
    p.callOfflineChatAPI.mockRejectedValueOnce(new Error('断线')).mockResolvedValueOnce('  ')
    for (let i = 0; i < 2; i++) {
      await actions[name]('102')
      expect(await stored()).toEqual(before)
      expect(p.offlineMessages[2].content).toBe('旧回复')
      expect(p.chatMessages.a[2].content).toBe('旧回复')
      expect(localStorage.getItem('offlineMessages_a_main')).toContain('旧回复')
      expect(p.showToast).toHaveBeenLastCalledWith('重新生成失败', 'error')
    }
  })

  it('重新生成时不把旧回复加入上下文，保存失败回滚，成功只替换原记录内容', async () => {
    const { db, p, actions, stored } = await start()
    const before = await stored()
    const fail = () => { throw new Error('写入失败') }
    db.table('chatMessages').hook('updating', fail)
    await actions.regenerateLastOfflineMessage()
    db.table('chatMessages').hook('updating').unsubscribe(fail)
    expect(await stored()).toEqual(before)
    expect(p.offlineMessages[2].content).toBe('旧回复')
    await actions.regenerateOfflineMessage('102')
    expect(p.callOfflineChatAPI.mock.lastCall![0]).not.toContain('旧回复')
    expect(p.callOfflineChatAPI.mock.lastCall![0]).toContain('再短一些')
    before[2].messageData.content = '新回复'
    expect(await stored()).toEqual(before)
    expect(p.chatMessages.a[2].content).toBe('新回复')
    expect(p.offlineMessages[2].content).toBe('新回复')
    expect(localStorage.getItem('offlineMessages_a_main')).toContain('新回复')
  })

  it('多选与单删均按编号删除，保留一毫秒内的同文消息和未选中的回复', async () => {
    const { p, actions, stored } = await start()
    await actions.confirmOfflineMultiDelete()
    expect((await stored()).map(item => item.originalMessageId)).toEqual([101, 102])
    expect(p.chatMessages.a.map(item => item.id)).toEqual([101, 102])
    expect(p.offlineHistoryMessages).toEqual([])
    expect(p.offlineHistoryTotalCount).toBe(0)
    await actions.deleteOfflineMessage(101)
    expect((await stored()).map(item => item.originalMessageId)).toEqual([102])
    expect(p.offlineMessages.map(item => item.id)).toEqual(['102'])
    expect(localStorage.getItem('offlineMessages_a_main')).not.toContain('你好')
  })

  it('选中两条记录时任一删除失败都回滚，并保留选中内容', async () => {
    const { db, p, actions, stored } = await start()
    const before = await stored()
    p.selectedOfflineMessageIds.add('101')
    db.table('chatMessages').hook('deleting', (_id, row) => {
      if (row.originalMessageId === 101) throw new Error('写入失败')
    })
    await actions.confirmOfflineMultiDelete()
    expect(await stored()).toEqual(before)
    expect(p.offlineMessages).toHaveLength(3)
    expect(p.selectedOfflineMessageIds.size).toBe(2)
    expect(p.showToast).toHaveBeenLastCalledWith('删除失败，请重试。', 'error')
  })

  it('重置后重新进入仍使用默认样式和空壁纸，不影响其他角色', async () => {
    const { db, p, actions } = await start()
    document.body.innerHTML = '<input id="offline-wallpaper-file" type="file">'
    await actions.saveOfflineUISettingsToDB()
    await db.table('offlineUISettings').put({ id: 'b_main_ui_settings', settings: { fontSize: 33 } })
    localStorage.setItem('offlineUISettings_a', '{"fontSize":22}')
    await actions.resetOfflineUISettings()
    expect(localStorage.getItem('offlineUISettings_a_main')).toBeNull()
    expect(localStorage.getItem('offlineUISettings_a')).toBeNull()
    p.offlineUISettings = { wallpaperData: '其他', fontSize: 42 }
    await actions.loadAndApplyOfflineUISettings()
    expect(p.offlineUISettings).toMatchObject({ wallpaperData: '', fontSize: 15 })
    expect((await db.table('offlineUISettings').get('b_main_ui_settings')).settings.fontSize).toBe(33)
  })
})
