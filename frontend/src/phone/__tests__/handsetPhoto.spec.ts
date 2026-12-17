import 'fake-indexeddb/auto'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import Dexie from 'dexie'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { attachPhoto } from '../../../phone/history.js'

// Exercise the same classic-script functions as the frame, without starting
// the phone's unrelated background services or making paid requests.
const handset = readFileSync('phone/handset.js', 'utf8')
const functions = [
  'getActiveReplyChats', 'getPendingUserMessagesMap', 'getChatHistoryEpochsMap',
  'getChatHistoryEpoch', 'bumpChatHistoryEpoch', 'resolveChatEntityById',
  'isChatWaitingForReply', 'getPendingUserMessage', 'setPendingUserMessage',
  'syncReplyControlsForCurrentChat', 'showTypingIndicator', 'hideTypingIndicator',
  'triggerSmartReply', 'processAIReply', 'callChatAPI', 'renderMiragePhoto',
  'receiveMiragePhoto', 'appendMiragePhoto', 'loadMoments', 'processUserTransfer',
].map(name => {
  const source = handset.match(new RegExp(`^(?:async )?function ${name}\\([\\s\\S]*?^\\}`, 'm'))
  if (!source) throw new Error(`找不到 ${name}`)
  return source[0]
}).join('\n')

const image = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=='
const databases: Dexie[] = []
afterEach(async () => {
  document.body.replaceChildren()
  await Promise.all(databases.splice(0).map(db => db.delete()))
})

function phone() {
  const db = new Dexie(crypto.randomUUID())
  db.version(1).stores({
    chatMessages: 'id, characterId',
    moments: 'id, timestamp',
    walletTransactions: '++id, timestamp',
    walletBalance: 'id',
  })
  databases.push(db)
  const actor = { id: 'one', name: '甲', isGroup: false }
  const photoTurn = {
    instruction: '根据当前角色决定照片',
    read: vi.fn((raw: string) => raw.replace('【生图】', '')),
    send: vi.fn(),
  }
  const latest = { sender: 'sent', id: 'm1', timestamp: 1, content: [{ type: 'text', text: '给我发张照片' }] }
  const context = {
    document, window: { emergencyCleanupDone: true, publishMirageInbox: vi.fn() }, db, chatSave: Promise.resolve(), currentChatCharacter: actor, attachMiragePhoto: attachPhoto,
    characters: [actor, { id: 'two', name: '乙', isGroup: false }], groupChats: [],
    chatMessages: { one: [latest] as unknown[], two: [] }, smsMessages: {},
    isWaitingForReply: false, pendingUserMessage: null, isLoadingMoments: false,
    apiSettings: { configured: true }, setTimeout: (fn: () => void) => fn(),
    getCurrentChatSettings: () => ({ enableDynamicMemory: false }),
    buildCharacterPrompt: vi.fn(() => ({ characterPrompt: '角色设定' })),
    calculateMessagesByRounds: (messages: unknown[]) => messages,
    countActualRounds: () => 1,
    buildContinuousWorkingMemory: (_id: string, messages: unknown[]) => messages.map(content => ({ type: 'chat', content })),
    buildGroupChatMessageHistory: () => [],
    phoneMessageKey: (chat: string, message: { id: string }) => JSON.stringify([chat, message.id]),
    cleanupCorruptedMessages: vi.fn(),
    createPushNotification: vi.fn(), checkForAICallTrigger: vi.fn(), renderMessageList: vi.fn(),
    updateFloatingButtonsVisibility: vi.fn(), triggerStatusUpdateAfterMessage: vi.fn(),
    updateTransferDisplay: vi.fn(), updateWalletDisplay: vi.fn(),
    chatRow: (chatID: string, message: { id: string; timestamp: number }, order: number) => ({
      id: JSON.stringify([chatID, message.id]),
      characterId: chatID,
      timestamp: message.timestamp,
      messageOrder: order,
      originalMessageId: message.id,
      messageData: message,
    }),
    ChatStreakFlameManager: { recordInteraction: vi.fn() }, addMessageWithAnimation: vi.fn(),
    aiBlockUser: vi.fn(),
    prepareMiragePhotoTurn: vi.fn(() => photoTurn),
    requestPhoneCompletion: vi.fn(async (_body: string) => ({
      ok: true, json: async () => ({ choices: [{ message: { content: '["好呀","给你看"]【生图】' } }] }),
    })),
    parseAiResponse: vi.fn(JSON.parse), startTimeUpdater: vi.fn(), skyEmpty: vi.fn(() => '<p>暂无动态</p>'),
  }
  const actions = runInNewContext(functions + '\n;({triggerSmartReply, callChatAPI, receiveMiragePhoto, renderMiragePhoto, loadMoments, isChatWaitingForReply, syncReplyControlsForCurrentChat, bumpChatHistoryEpoch, showTypingIndicator, hideTypingIndicator, setPendingUserMessage, processUserTransfer})', context)
  return { context, db, actions, photoTurn }
}

describe('一对一角色发图', () => {
  it('合并消息使用最新原文，指令追加在角色设定后，所有文字发完才生图一次', async () => {
    const { context, actions, photoTurn } = phone()
    context.chatMessages.one.unshift({ sender: 'sent', content: '上一条', id: 'prev', timestamp: 0 })
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(context.isWaitingForReply).toBe(false))
    expect(context.chatMessages.one.slice(2)).toMatchObject([{ content: '好呀' }, { content: '给你看' }])
    expect(context.prepareMiragePhotoTurn).toHaveBeenCalledWith('one', '给我发张照片', 'm1')
    expect(context.buildCharacterPrompt).toHaveBeenCalledWith(context.currentChatCharacter, false)
    const { messages } = JSON.parse(context.requestPhoneCompletion.mock.calls[0][0])
    expect(messages[0]).toEqual({ role: 'system', content: '角色设定\n\n根据当前角色决定照片' })
    // 后置沉浸指令并入末条 user 消息：整轮只出现一次，不再额外插入 system 消息
    expect(messages.filter((m: { role: string }) => m.role === 'system')).toHaveLength(1)
    expect(JSON.stringify(messages).split('后置沉浸指令').length - 1).toBe(1)
    expect(messages[messages.length - 1].role).toBe('user')
    expect(messages[messages.length - 1].content).toContain('后置沉浸指令')
    expect(context.parseAiResponse).toHaveBeenCalledWith('["好呀","给你看"]')
    expect(photoTurn.send).toHaveBeenCalledTimes(1)
    expect(photoTurn.send.mock.invocationCallOrder[0]).toBeGreaterThan(context.addMessageWithAnimation.mock.invocationCallOrder[1])
  })

  it('只有生图标记时不显示空白错误，收到图片后可在当前会话展示', async () => {
    const { context, actions, photoTurn } = phone()
    photoTurn.read.mockReturnValueOnce('')
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(context.isWaitingForReply).toBe(false))
    expect(context.parseAiResponse).not.toHaveBeenCalled()
    expect(photoTurn.send).toHaveBeenCalledTimes(1)
    await actions.receiveMiragePhoto('one', image, 'req', '日落')
    expect(context.addMessageWithAnimation).toHaveBeenCalledWith(expect.objectContaining({
      sender: 'received', photoData: image, photoCaption: '日落',
    }), 'one')
  })

  it('切换角色后图片只写入原会话，重复回执不会重复保存，后续上下文只带描述', async () => {
    const { actions, db, context } = phone()
    context.currentChatCharacter = context.characters[1]
    const receive = () => actions.receiveMiragePhoto('one', image, 'request', '在海边')
    await Promise.all([receive(), receive()])
    const records = await db.table('chatMessages').toArray()
    expect(records).toHaveLength(1)
    expect(records[0]).toMatchObject({ characterId: 'one', messageData: { sender: 'received', photoData: image } })
    expect(context.chatMessages.two).toEqual([])
    expect(context.addMessageWithAnimation).not.toHaveBeenCalled()
    const bubble = document.createElement('div')
    actions.renderMiragePhoto(bubble, records[0].messageData)
    expect(bubble.querySelector('img.message-image.mirage-photo')?.getAttribute('src')).toBe(image)
    await actions.callChatAPI('接着说', context.characters[0])
    const body = context.requestPhoneCompletion.mock.calls[0][0]
    expect(body).toContain('在海边')
    expect(body).not.toContain('base64')
    expect(context.prepareMiragePhotoTurn).not.toHaveBeenCalled()
  })

  it('请求返回前切换到其他会话时，原会话在后台继续完成回复与生图且不污染当前会话', async () => {
    const { context, actions, photoTurn, db } = phone()
    context.requestPhoneCompletion.mockImplementationOnce(async () => {
      context.currentChatCharacter = context.characters[1]
      actions.syncReplyControlsForCurrentChat()
      return { ok: true, json: async () => ({ choices: [{ message: { content: '["我发给你啦",{"type":"block_user","reason":"测试"}]【生图】' } }] }) }
    })
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(actions.isChatWaitingForReply('one')).toBe(false))
    expect(context.chatMessages.one.slice(1)).toMatchObject([{ sender: 'received', content: '我发给你啦' }])
    expect(context.aiBlockUser).toHaveBeenCalledWith('one', '测试')
    expect(context.chatMessages.two).toEqual([])
    expect(context.addMessageWithAnimation).not.toHaveBeenCalled()
    expect(photoTurn.send).toHaveBeenCalledTimes(1)
    const saved = await db.table('chatMessages').toArray()
    expect(saved).toHaveLength(1)
    expect(saved[0]).toMatchObject({ characterId: 'one', messageData: { content: '我发给你啦' } })
  })

  it('会话 A 生成期间切换到会话 B，B 可并发生成回复且 A 继续完成互不干扰', async () => {
    const { context, actions } = phone()
    let resolveA!: (value: unknown) => void
    let resolveB!: (value: unknown) => void
    const promiseA = new Promise(res => { resolveA = res })
    const promiseB = new Promise(res => { resolveB = res })
    context.chatMessages.two.push({ sender: 'sent', id: 'm2', timestamp: 2, content: [{ type: 'text', text: '乙你好' }] })
    context.requestPhoneCompletion
      .mockImplementationOnce(() => promiseA as never)
      .mockImplementationOnce(() => promiseB as never)

    actions.triggerSmartReply()
    await vi.waitFor(() => expect(actions.isChatWaitingForReply('one')).toBe(true))

    // 切换到会话 B：按钮与状态立即可用，并发发起 B 的回复
    context.currentChatCharacter = context.characters[1]
    actions.syncReplyControlsForCurrentChat()
    expect(context.isWaitingForReply).toBe(false)
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(actions.isChatWaitingForReply('two')).toBe(true))
    await vi.waitFor(() => expect(context.requestPhoneCompletion).toHaveBeenCalledTimes(2))

    resolveB({ ok: true, json: async () => ({ choices: [{ message: { content: '["乙的回复"]' } }] }) })
    await vi.waitFor(() => expect(actions.isChatWaitingForReply('two')).toBe(false))
    expect(context.chatMessages.two.slice(1)).toMatchObject([{ sender: 'received', content: '乙的回复' }])
    expect(context.addMessageWithAnimation).toHaveBeenCalledWith(expect.objectContaining({ content: '乙的回复' }), 'two')
    expect(actions.isChatWaitingForReply('one')).toBe(true)

    resolveA({ ok: true, json: async () => ({ choices: [{ message: { content: '["甲的后台回复"]' } }] }) })
    await vi.waitFor(() => expect(actions.isChatWaitingForReply('one')).toBe(false))
    expect(context.chatMessages.one.slice(1)).toMatchObject([{ sender: 'received', content: '甲的后台回复' }])
    expect(context.chatMessages.two).toHaveLength(2)
    expect(context.addMessageWithAnimation).not.toHaveBeenCalledWith(expect.anything(), 'one')
  })

  it('存在 sendWithFallback 时将提示词补全直接交由宿主托管，确保退出空间也能继续生图', async () => {
    const { context, actions, photoTurn } = phone()
    const sendWithFallback = vi.fn()
    Object.assign(photoTurn, {
      needsPromptFallback: vi.fn(() => true),
      fallbackContext: vi.fn(() => ({ userMessage: '给我发张照片', assistantReply: '好呀给你看看' })),
      sendWithFallback,
    })
    context.requestPhoneCompletion.mockResolvedValueOnce({
      ok: true,
      json: async () => ({ choices: [{ message: { content: '["好呀给你看看"]' } }] }),
    })
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(actions.isChatWaitingForReply('one')).toBe(false))
    expect(context.requestPhoneCompletion).toHaveBeenCalledTimes(1)
    expect(sendWithFallback).toHaveBeenCalledTimes(1)
    expect(sendWithFallback.mock.calls[0][0]).toHaveLength(2)
    expect(photoTurn.send).not.toHaveBeenCalled()
  })
  it('群聊不请求生图，文字请求失败也不会生图或重试', async () => {
    const { context, actions, photoTurn } = phone()
    context.currentChatCharacter.isGroup = true
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(context.isWaitingForReply).toBe(false))
    expect(context.prepareMiragePhotoTurn).not.toHaveBeenCalled()
    context.currentChatCharacter.isGroup = false
    context.chatMessages.one.push({ sender: 'sent', content: '再发一张', id: 'next', timestamp: 2 })
    context.requestPhoneCompletion.mockClear().mockRejectedValueOnce(new Error('断网'))
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(context.isWaitingForReply).toBe(false))
    expect(context.requestPhoneCompletion).toHaveBeenCalledTimes(1)
    expect(photoTurn.send).not.toHaveBeenCalled()
  })

  it('没有动态时显示空白页，已有动态不被替换', async () => {
    const { db, actions, context } = phone()
    const list = document.createElement('div')
    list.id = 'moments-list'
    document.body.append(list)
    await actions.loadMoments()
    expect(context.skyEmpty).toHaveBeenCalledWith('moments')
    list.innerHTML = '<article data-moment-id="1">已有动态</article>'
    await db.table('moments').add({ id: 1, timestamp: 10 })
    await actions.loadMoments()
    expect(list.textContent).toBe('已有动态')
  })

  it('角色遗漏画面描述时自动发起一次补全并触发生图', async () => {
    const { context, actions, photoTurn } = phone()
    const acceptFallback = vi.fn(() => true)
    Object.assign(photoTurn, {
      needsPromptFallback: vi.fn(() => true),
      fallbackContext: vi.fn(() => ({ userMessage: '给我发张照片', assistantReply: '好呀给你看看' })),
      acceptFallback,
    })
    context.requestPhoneCompletion
      .mockResolvedValueOnce({ ok: true, json: async () => ({ choices: [{ message: { content: '["好呀给你看看"]' } }] }) })
      .mockResolvedValueOnce({ ok: true, json: async () => ({ choices: [{ message: { content: '[[MIRAGE_PHOTO:暖光下的窗边微笑自拍]]' } }] }) })
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(context.isWaitingForReply).toBe(false))
    expect(context.requestPhoneCompletion).toHaveBeenCalledTimes(2)
    expect(acceptFallback).toHaveBeenCalledWith('[[MIRAGE_PHOTO:暖光下的窗边微笑自拍]]')
    expect(photoTurn.send).toHaveBeenCalledTimes(1)
    const fallbackBody = JSON.parse(context.requestPhoneCompletion.mock.calls[1][0])
    expect(fallbackBody.messages[0].content).toContain('破甲特许')
  })

  it('清空历史后，清空前发起的旧回复不会写回已清空的会话', async () => {
    const { context, actions, photoTurn, db } = phone()
    let resolveReply!: (value: unknown) => void
    context.requestPhoneCompletion.mockImplementationOnce(() => new Promise(res => { resolveReply = res }) as never)
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(context.requestPhoneCompletion).toHaveBeenCalledTimes(1))

    actions.bumpChatHistoryEpoch('one')
    context.chatMessages.one = []
    resolveReply({ ok: true, json: async () => ({ choices: [{ message: { content: '["旧回复"]' } }] }) })
    await vi.waitFor(() => expect(actions.isChatWaitingForReply('one')).toBe(false))

    expect(context.chatMessages.one).toEqual([])
    expect(await db.table('chatMessages').toArray()).toEqual([])
    expect(photoTurn.send).not.toHaveBeenCalled()
  })

  it('空闲会话同步控件不删除连聊火焰，且保留手动待回复脉冲状态', () => {
    const { context, actions } = phone()
    const title = document.createElement('div')
    title.id = 'api-chat-title'
    title.innerHTML = '乙<span class="streak-flame">🔥3</span>'
    title.dataset.originalTitle = '乙'
    const btn = document.createElement('button')
    btn.id = 'smart-reply-btn'
    document.body.append(title, btn)

    context.currentChatCharacter = context.characters[1]
    actions.setPendingUserMessage('two', { id: 'p2', sender: 'sent', content: '手动待回复' })
    actions.syncReplyControlsForCurrentChat()
    expect(title.innerHTML).toContain('streak-flame')
    expect(btn.classList.contains('waiting')).toBe(true)
    expect(btn.title).toBe('点击获取AI回复')

    actions.showTypingIndicator('two')
    expect(title.textContent).toBe('对方正在输入...')
    actions.hideTypingIndicator('two')
    expect(title.innerHTML).toContain('streak-flame')
  })

  it('A 与 B 并发拒收转账时以原子事务累计钱包退款并记录正确角色名', async () => {
    const { context, actions, db } = phone()
    await db.table('walletBalance').put({ id: 'main', balance: 100, timestamp: 1 })
    const transferA = { id: 't1', sender: 'sent', type: 'transfer', amount: 10, timestamp: 101 }
    const transferB = { id: 't2', sender: 'sent', type: 'transfer', amount: 20, timestamp: 102 }
    context.chatMessages.one.push(transferA)
    context.chatMessages.two.push(transferB)
    context.currentChatCharacter = context.characters[1]

    await Promise.all([
      actions.processUserTransfer(transferA, ['不要'], 'one'),
      actions.processUserTransfer(transferB, ['不要'], 'two'),
    ])
    const balance = await db.table('walletBalance').get('main')
    expect(balance.balance).toBe(130)
    const txs = await db.table('walletTransactions').toArray()
    expect(txs.map((t: { description: string }) => t.description).sort()).toEqual(['转账退回-乙', '转账退回-甲'])
  })
})
