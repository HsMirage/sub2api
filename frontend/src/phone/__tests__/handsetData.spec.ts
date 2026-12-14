import 'fake-indexeddb/auto'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import Dexie from 'dexie'
import { afterEach, describe, expect, it, vi } from 'vitest'

const handset = readFileSync('phone/handset.js', 'utf8')
const source = [
  'createPhoneUUID', 'handleSendButtonClick', 'sendApiMessage',
  'loadChatMessages', 'generateMessagesHash', 'chatRow', 'saveChatMessages', 'saveChatMessagesImmediate',
  'replacePhoneCollection', 'saveWorldbooks', 'savePersonas', 'saveCharacters', 'saveGroupChats',
  'restorePhoneBackup', 'regenerateLastResponse', 'confirmBatchImport', 'closeBatchPreview',
  'escapeHtml', 'processMentions', 'processOfflineContent', 'formatMomentText', 'formatOfflineText',
  'showGreetingSelectionModal', 'closeGreetingSelectionModal', 'selectGreeting', 'deleteSelectedPosts',
  'appendMiragePhoto', 'receiveMiragePhoto', 'clearSMSRecords', 'displayPhoneMessages', 'displayPhoneNotes',
  'displayCommentUnderMoment', 'safeExtractMessageContent', 'bookBytesToBase64', 'saveEditedOfflineMessage', 'loadOfflineHistoryPage', 'compressImage',
].map(name => {
  const body = handset.match(new RegExp(`^(?:async )?function ${name}\\([\\s\\S]*?^\\}`, 'm'))
  if (!body) throw Error(name)
  return body[0]
}).join('\n')
const opened: Dexie[] = []
const initial = { id: 'm1', sender: 'sent', content: '你好', timestamp: 100 }
const answer = { id: 'm2', sender: 'received', content: '晚上好', timestamp: 200 }
function start() {
  const db = new Dexie(crypto.randomUUID())
  db.version(1).stores(JSON.parse(readFileSync('phone/schema.json', 'utf8')))
  opened.push(db)
  const p = {
    db, window: {} as Record<string, unknown>, document, crypto, btoa, URL, setTimeout,
    currentChatCharacter: { id: 'a' }, chatMessages: { a: [{...initial}, {...answer}] },
    smsContacts: ['a'], smsMessages: { a: [] }, pinnedSMSConversations: new Set(),
    characters: [] as { id: string }[], worldbooks: [], groupChats: [], personas: [], selectedPostIds: new Set([1]),
    chatSave: Promise.resolve(), lastSavedMessageHashes: {}, showToast: vi.fn(), alert: vi.fn(),
    cleanupBlockedSystemMessages: vi.fn(), showTypingIndicator: vi.fn(), hideTypingIndicator: vi.fn(),
    pendingUserMessage: null, showRegenerateModal: vi.fn(async () => ''), importBatchEmojisFromData: vi.fn(),
    renderChatMessages: vi.fn(), addMessageWithAnimation: vi.fn(), renderMessageList: vi.fn(), updateFloatingButtonsVisibility: vi.fn(),
    callChatAPI: vi.fn(), parseAiResponse: JSON.parse, recordMemoryEvent: vi.fn(), deleteRelatedTimelineEvents: vi.fn(),
    phoneMessageKey: (id: string, message: { id: string }) => JSON.stringify([id, message.id]),
  }
  return { db, p, actions: runInNewContext(source + '\n;this', p) }
}
afterEach(async () => {
  await Promise.all(opened.splice(0).map(db => db.delete()))
  document.body.replaceChildren()
})

describe('小手机数据操作', () => {
  it.each(['characters', 'worldbooks', 'personas', 'groupChats'])('删除 %s 最后一项后刷新不再恢复', async name => {
    const { db, actions } = start()
    await db.table(name).add({ id: 'one' })
    await actions['save' + name[0].toUpperCase() + name.slice(1)]()
    expect(await db.table(name).count()).toBe(0)
  })
  it('连续提交保存和清空操作时，后一条请求不会丢失', async () => {
    const { db, p, actions } = start()
    const old = actions.saveChatMessagesImmediate(['a'])
    await Promise.resolve()
    p.chatMessages.a = []
    await Promise.all([old, actions.saveChatMessagesImmediate(new Set(['a']))])
    expect(await db.table('chatMessages').count()).toBe(0)
  })
  it('图片写入、会话保存同时执行，刷新后保留原图且没有副本', async () => {
    const { db, p, actions } = start()
    p.characters.push({ id: 'a' })
    const url = 'data:image/jpeg;base64,AAAA'
    await Promise.all([
      actions.receiveMiragePhoto('a', url, 'round', '晴天'),
      actions.saveChatMessages('a'),
      actions.receiveMiragePhoto('a', url, 'round', '晴天'),
    ])
    await actions.loadChatMessages()
    expect(p.chatMessages.a).toHaveLength(3)
    expect(p.chatMessages.a.at(-1)).toMatchObject({ id: 'photo-round', photoData: url })
    expect(await db.table('chatMessages').count()).toBe(3)
  })
  it('清空短信保留私聊的时间线及来源不明的角色记忆', async () => {
    const { db, actions } = start()
    await db.table('smsMessages').put({id: 1, characterId:'a'})
    await db.table('coreMemories').put({id: 'core', characterId:'a'})
    await db.table('episodicMemories').put({id: 'episode', characterId:'a'})
    await db.table('crossAppTimeline').bulkPut(['chat', 'sms'].map(appType => ({id: appType, characterId:'a', appType})))
    await actions.clearSMSRecords(['a'], false)
    expect(await db.table('smsMessages').count()).toBe(0)
    expect(await db.table('coreMemories').count()).toBe(1)
    expect(await db.table('episodicMemories').count()).toBe(1)
    expect(await db.table('crossAppTimeline').toCollection().primaryKeys()).toEqual(['chat'])
  })
  it('角色生成的联系人、备忘录及评论使用纯文本，保留尖括号和引号', () => {
    const { actions } = start()
    document.body.innerHTML = '<div class="phone-messages-list"></div><div class="phone-notes-list"></div><div data-moment-id="42"><div class="moment-comments-section"></div></div>'
    const text = `<b>星星的'信</b>`
    actions.displayPhoneMessages({contacts:[{name:text,lastMessage:text}]})
    actions.displayPhoneNotes({notes:[{title:text,preview:text}]})
    actions.displayCommentUnderMoment(42,{id:1,nickname:text,text})
    expect(document.querySelector('b')).toBeNull()
    for (const field of ['.phone-message-name','.phone-note-title','.comment-text-content']) {
      expect(document.querySelector(field)?.textContent).toBe(text)
    }
    expect(actions.safeExtractMessageContent({content:[{type:'text',text}]})).toBe(text)
  })
  it('事务失败不误记为已保存，下一次普通保存可以重试', async () => {
    const { db, actions } = start()
    const fail = vi.spyOn(db, 'transaction').mockRejectedValueOnce(new Error('写入失败'))
    await expect(actions.saveChatMessages()).rejects.toThrow('写入失败')
    fail.mockRestore()
    await actions.saveChatMessages()
    expect(await db.table('chatMessages').count()).toBe(2)
  })
  it('导入不匹配的角色备份不会清空当前角色，未提供的陪伴设置保留', async () => {
    const { db, actions } = start()
    await actions.saveChatMessages()
    await db.table('companionRecords').add({characterId:'a'})
    await expect(actions.restorePhoneBackup({exportInfo:{characterId:'b'},chatMessages:[]},'a')).rejects.toThrow('其他角色')
    expect(await db.table('chatMessages').count()).toBe(2)
    await actions.restorePhoneBackup({exportInfo:{characterId:'a'},chatMessages:[]},'a')
    expect(await db.table('companionRecords').count()).toBe(1)
    expect(await db.table('chatMessages').count()).toBe(0)
  })
  it('备份内含重复主键时整次导入回滚，联系人和私密动态可完整恢复', async () => {
    const { db, actions } = start()
    await actions.saveChatMessages()
    const backup = { version: 'MirageAI-1', chatMessages: [], contacts: [{id:1, characterId:'a'}],
      momentVisibility: [{id:2, momentId:42,visibility:'private'}] }
    await expect(actions.restorePhoneBackup({...backup,contacts:[...backup.contacts,...backup.contacts]})).rejects.toThrow()
    expect(await db.table('chatMessages').count()).toBe(2)
    await actions.restorePhoneBackup(backup)
    expect(await db.table('contacts').toArray()).toEqual(backup.contacts)
    expect(await db.table('momentVisibility').toArray()).toEqual(backup.momentVisibility)
  })
  it('重新生成失败保留原回复，成功后只替换文本', async () => {
    const { p, db, actions } = start()
    await actions.saveChatMessages()
    p.callChatAPI.mockRejectedValueOnce(new Error('网络中断')).mockResolvedValueOnce('["新回复"]')
    await actions.regenerateLastResponse()
    expect(p.chatMessages.a).toEqual([initial,answer])
    expect(await db.table('chatMessages').count()).toBe(2)
    expect(p.deleteRelatedTimelineEvents).not.toHaveBeenCalled()
    await actions.regenerateLastResponse()
    await actions.loadChatMessages()
    expect(p.chatMessages.a.map(v => v.content)).toEqual([initial.content, '新回复'])
    expect(p.deleteRelatedTimelineEvents).toHaveBeenCalledOnce()
  })
  it('关闭开场白不会卡住导航，确认选择后仅添加一次', async () => {
    const { actions, db } = start()
    const actor = {id:'a',name:'角色',greetings:[{name:'<b>问候</b>',messages:['<i>嗨</i>']}]}
    const cancel = actions.showGreetingSelectionModal(actor)
    expect(document.querySelector('.greeting-selection-title')?.textContent).toBe('<b>问候</b>')
    expect(document.querySelector('.greeting-selection-preview')?.textContent?.trim()).toBe('<i>嗨</i>')
    expect(document.querySelector('#greeting-selection-modal .modal-close')?.getAttribute('onclick')).toBe('closeGreetingSelectionModal()')
    actions.closeGreetingSelectionModal()
    await expect(cancel).resolves.toBe(false)
    const confirm = actions.showGreetingSelectionModal(actor)
    await actions.selectGreeting(0)
    await expect(confirm).resolves.toBe(true)
    expect(await db.table('chatMessages').count()).toBe(1)
  })
  it('批量删除帖子只清理对应回复的点赞', async () => {
    const { actions,db } = start()
    await db.table('forumPosts').bulkAdd([{id:1},{id:2}])
    await db.table('forumReplies').bulkAdd([{id:3,postId:1},{id:4,postId:2}])
    await db.table('replyLikes').bulkAdd([{id:5,replyId:3},{id:6,replyId:4}])
    await actions.deleteSelectedPosts()
    expect(await db.table('replyLikes').toArray()).toEqual([{id:6,replyId:4}])
  })
  it('消息中引用标签显示为文字，保留换行和提及', () => {
    const { actions } = start()
    const text = '<em>晚安</em>\n@小鲸'
    const host = document.createElement('div')
    for (const render of [actions.processMentions,actions.formatMomentText,actions.formatOfflineText]) {
      host.innerHTML = render(text)
      expect(host.querySelector('em')).toBeNull()
      expect(host.textContent).toContain('<em>晚安</em>')
      expect(host.querySelector('br')).toBeTruthy()
    }
  })
  it('确认批量导入能取到预览数据，书籍原始字节可以通过 JSON 同步', async () => {
    const { p, actions } = start()
    p.window.batchEmojiData = ['星星']
    await actions.confirmBatchImport()
    expect(p.importBatchEmojisFromData).toHaveBeenCalledWith(['星星'])
    const bytes = new Uint8Array([0,201,19,255])
    expect(atob(JSON.parse(JSON.stringify(actions.bookBytesToBase64(bytes.buffer))))).toBe(String.fromCharCode(...bytes))
  })
  it('沙盒环境缺少 crypto.randomUUID 时点击发送按钮仍可正常发送消息', async () => {
    const { db, p, actions } = start()
    document.body.innerHTML = '<textarea id="api-chat-input"></textarea><button id="smart-reply-btn"></button>'
    const input = document.getElementById('api-chat-input') as HTMLTextAreaElement
    input.value = '你好，今晚看星星吗？'
    const triggerSmartReply = vi.fn()
    Object.assign(p, {
      crypto: { getRandomValues: crypto.getRandomValues.bind(crypto) },
      navigator: { userAgent: 'Mozilla/5.0' },
      isOfflineMode: false,
      apiSettings: { configured: true },
      isWaitingForReply: false,
      maxRenderCount: null,
      currentMessageOffset: 0,
      keepCurrentOffset: false,
      currentReplyTo: null,
      SoundManager: { play: vi.fn(), TYPES: { MESSAGE_SENT: 'messageSent' } },
      cancelReply: vi.fn(),
      chatReplyStates: {},
      adjustHeartrateForMessage: vi.fn(),
      ChatStreakFlameManager: { recordInteraction: vi.fn(async () => {}) },
      getCurrentChatSettings: vi.fn(() => ({ chatStreakEnabled: false })),
      onUserMessageSent: vi.fn(),
      triggerSmartReply,
      localStorage: { getItem: () => 'auto' },
    })
    await actions.handleSendButtonClick()
    expect(input.value).toBe('')
    expect(p.chatMessages.a).toHaveLength(3)
    const sent = p.chatMessages.a.at(-1) as { id: string; content: Array<{ text: string }> }
    expect(sent.id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
    expect(sent.content[0].text).toBe('你好，今晚看星星吗？')
    expect(await db.table('chatMessages').count()).toBe(1)
    expect(triggerSmartReply).toHaveBeenCalledOnce()
  })
})
