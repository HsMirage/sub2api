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
  'triggerSmartReply', 'processAIReply', 'callChatAPI', 'renderMiragePhoto',
  'receiveMiragePhoto', 'appendMiragePhoto', 'loadMoments',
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
  db.version(1).stores({ chatMessages: 'id, characterId', moments: 'id, timestamp' })
  databases.push(db)
  const actor = { id: 'one', name: '甲', isGroup: false }
  const photoTurn = {
    instruction: '根据当前角色决定照片',
    read: vi.fn((raw: string) => raw.replace('【生图】', '')),
    send: vi.fn(),
  }
  const latest = { sender: 'sent', id: 'm1', timestamp: 1, content: [{ type: 'text', text: '给我发张照片' }] }
  const context = {
    document, window: { emergencyCleanupDone: true }, db, chatSave: Promise.resolve(), currentChatCharacter: actor, attachMiragePhoto: attachPhoto,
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
    cleanupCorruptedMessages: vi.fn(), showTypingIndicator: vi.fn(), hideTypingIndicator: vi.fn(),
    createPushNotification: vi.fn(), checkForAICallTrigger: vi.fn(), renderMessageList: vi.fn(),
    updateFloatingButtonsVisibility: vi.fn(), triggerStatusUpdateAfterMessage: vi.fn(),
    ChatStreakFlameManager: { recordInteraction: vi.fn() }, addMessageWithAnimation: vi.fn(),
    prepareMiragePhotoTurn: vi.fn(() => photoTurn),
    requestPhoneCompletion: vi.fn(async (_body: string) => ({
      ok: true, json: async () => ({ choices: [{ message: { content: '["好呀","给你看"]【生图】' } }] }),
    })),
    parseAiResponse: vi.fn(JSON.parse), startTimeUpdater: vi.fn(), skyEmpty: vi.fn(() => '<p>暂无动态</p>'),
  }
  const actions = runInNewContext(functions + '\n;({triggerSmartReply, callChatAPI, receiveMiragePhoto, renderMiragePhoto, loadMoments})', context)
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

  it('请求返回前切换角色，旧回复不会执行在新会话上', async () => {
    const { context, actions, photoTurn } = phone()
    context.requestPhoneCompletion.mockImplementationOnce(async () => {
      context.currentChatCharacter = context.characters[1]
      return { ok: true, json: async () => ({ choices: [{ message: { content: '[{"type":"block_user"}]' } }] }) }
    })
    actions.triggerSmartReply()
    await vi.waitFor(() => expect(context.isWaitingForReply).toBe(false))
    expect(context.parseAiResponse).not.toHaveBeenCalled()
    expect(context.addMessageWithAnimation).not.toHaveBeenCalled()
    expect(context.chatMessages.two).toEqual([])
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
})
