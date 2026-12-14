import 'fake-indexeddb/auto'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import Dexie from 'dexie'
import { afterEach, describe, expect, it, vi } from 'vitest'

const handset = readFileSync('phone/handset.js', 'utf8')
const source = [
  'escapeHtml', 'generateForumPosts', 'createForumPoll', 'renderForumPoll', 'showPostView',
  'saveVoteRecord', 'cleanOldVoteRecords', 'getUserVoteHistory', 'showVoteHistory',
].map(name => {
  const match = handset.match(new RegExp(`^(?:async )?function ${name}\\([\\s\\S]*?^\\}`, 'm'))
  if (!match) throw Error(name)
  return match[0]
}).join('\n')
const opened: Dexie[] = []
const question = '<b>周末去哪？</b>'
const options = ['<em>公园</em>', '图书馆', '图书馆']
async function start(type: string, choices: unknown[] = options) {
  const db = new Dexie(crypto.randomUUID())
  db.version(1).stores(JSON.parse(readFileSync('phone/schema.json', 'utf8')))
  opened.push(db)
  await db.table('forums').add({ id: 1, name: '校园', characterIds: [], personaId: 'a' })
  const post = { title: '<b>周末</b>', authorName: '小明', content: '大家来投票', poll: { type, question, options: choices } }
  const context = {
    db, document, localStorage, window: {}, setTimeout: vi.fn(), showApp: vi.fn(), showToast: vi.fn(),
    characters: [], personas: [{ id: 'a', name: '我' }], worldEvent: null, createCompressedDefaultAvatar: vi.fn(),
    callForumAPI: vi.fn(async (_prompt: string) => JSON.stringify([post])), alert: vi.fn(),
  }
  const actions = runInNewContext(source + '\n;this', context)
  document.body.innerHTML = '<main id="post-view-content"></main><button id="favorite-btn"><i></i></button>'
  await actions.generateForumPosts(1)
  expect(context.alert).not.toHaveBeenCalled()
  const saved = () => db.table('forumPosts').toCollection().first()
  const id = (await saved()).id
  const show = () => actions.showPostView(id)
  await show()
  const buttons = () => Array.from(document.querySelectorAll<HTMLButtonElement>('.poll-option'))
  return { db, context, actions, saved, show, buttons, id }
}
afterEach(async () => {
  await Promise.all(opened.splice(0).map(db => db.delete()))
  document.body.replaceChildren()
  localStorage.clear()
  vi.restoreAllMocks()
})

describe('论坛投票', () => {
  it('生成提示只要求结构化投票，题目和选项以原文展示，单选后重开保持票数和选择', async () => {
    const { context, saved, show, buttons, actions, id } = await start('single')
    const prompt = context.callForumAPI.mock.lastCall![0]
    expect(prompt).toContain('"poll": {"type": "single"')
    expect(prompt).not.toMatch(/onclick|forum-poll|handlePollVote/)
    expect(document.querySelector('.forum-poll h4')?.textContent).toBe(question)
    expect(document.querySelector('.option-text')?.textContent).toBe(options[0])
    expect(document.querySelector('.forum-poll [onclick], .forum-poll em, .forum-poll b, .vote-submit-btn')).toBeNull()
    const before = (await saved()).poll.options
    buttons()[0].click()
    buttons()[1].click()
    await vi.waitFor(() => expect(context.showToast).toHaveBeenLastCalledWith('投票成功！', 'success'))
    before[0].votes++
    expect((await saved()).poll.options).toEqual(before)
    expect(JSON.parse(localStorage.getItem('poll_voted_' + id)!)).toEqual(['option_1'])
    await show()
    expect(buttons().every(button => button.disabled)).toBe(true)
    expect(buttons()[0].classList.contains('user-voted')).toBe(true)
    expect(buttons()[0].textContent).toContain(before[0].votes + '票')
    actions.showVoteHistory()
    expect(document.querySelector('.vote-choice')?.textContent).toContain(options[0])
    expect(document.querySelector('.vote-history-item em, .vote-history-item b')).toBeNull()
  })

  it('多选允许撤选，同名选项计票独立，提交后只标记选中的编号', async () => {
    const { context, saved, buttons, show } = await start('multiple')
    const before = (await saved()).poll.options
    const submit = document.querySelector<HTMLButtonElement>('.vote-submit-btn')!
    submit.click()
    expect(context.showToast).toHaveBeenLastCalledWith('请至少选择一个选项', 'info')
    buttons()[0].click()
    buttons()[1].click()
    buttons()[2].click()
    buttons()[1].click()
    expect((await saved()).poll.options).toEqual(before)
    submit.click()
    await vi.waitFor(() => expect(context.showToast).toHaveBeenLastCalledWith('投票成功！', 'success'))
    before[0].votes++
    before[2].votes++
    expect((await saved()).poll.options).toEqual(before)
    await show()
    expect(buttons().filter(el => el.dataset.selected === 'true').map(el => el.dataset.optionId)).toEqual(['option_1', 'option_3'])
  })

  it('保存失败时允许重试，不提前锁定投票', async () => {
    const { db, context, buttons, id } = await start('single')
    vi.spyOn(db, 'transaction').mockRejectedValueOnce(new Error('保存失败'))
    buttons()[0].click()
    await vi.waitFor(() => expect(context.showToast).toHaveBeenLastCalledWith('投票失败，请重试', 'error'))
    expect(localStorage.getItem('poll_voted_' + id)).toBeNull()
    buttons()[2].click()
    await vi.waitFor(() => expect(context.showToast).toHaveBeenLastCalledWith('投票成功！', 'success'))
    expect(JSON.parse(localStorage.getItem('poll_voted_' + id)!)).toEqual(['option_3'])
  })

  it.each([['unknown', ['a', 'b']], ['single', ['a']], ['multiple', ['a', {}]]])('忽略无效投票并保留正文 %s', async (type, choices) => {
    await start(type, choices)
    expect(document.querySelector('.forum-poll')).toBeNull()
    expect(document.querySelector('.post-full-body')?.textContent).toBe('大家来投票')
  })
})
