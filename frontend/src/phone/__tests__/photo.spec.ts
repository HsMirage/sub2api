import { describe, expect, it, vi } from 'vitest'
import { preparePhotoTurn } from '../../../phone/photo.js'

const marker = '[[MIRAGE_PHOTO: 海边的晚霞 ]]'
const reply = JSON.stringify(['好呀', marker])
const config = {
  image_mode: 'request', image_group_id: 9, image_model: 'gpt-image-1',
  image_daily_limit: 3, image_used_today: 1,
}

function setup(text = '发张自拍吧', options: Partial<typeof config> = {}) {
  const submit = vi.fn()
  const alertUser = vi.fn()
  const turn = preparePhotoTurn('a', 'm1', text, { ...config, ...options }, submit, alertUser)
  return { turn, submit, alertUser }
}

describe('角色发图的计费触发条件', () => {
  it.each([{ image_mode: 'off' }, { image_group_id: 0 }, { image_model: '' }])(
    '未启用或配置不完整时忽略模型自发生成的标记 %o', async options => {
      const { turn, submit, alertUser } = setup('给我发一张照片', options)
      expect(turn.instruction).toBe('')
      expect(turn.read(reply)).toBe('["好呀"]')
      await turn.send()
      expect(submit).not.toHaveBeenCalled()
      expect(alertUser).not.toHaveBeenCalled()
    },
  )

  it.each(['给我发张自拍吧', '能不能拍一张你的照片？', '我想看你的照片', '帮我画一张海报', 'Please send a photo', '发一张生活照吧', '小明，给我发张图'])(
    '明确请求模式接受“%s”', async text => {
      const { turn, submit } = setup(text)
      expect(turn.instruction).toContain('本轮用户希望看到图片')
      expect(turn.read('```json\n' + reply + '\n```')).toBe('["好呀"]')
      await turn.send()
      expect(submit).toHaveBeenCalledWith('a', {
        group_id: 9, model: config.image_model, trigger: 'request', prompt: '海边的晚霞',
        request_id: expect.stringMatching(/^[\da-f-]{36}$/),
      })
    },
  )

  it.each(['你在干什么', '我给你发一张照片', '我发了一张照片给你', '给我照顾好自己', '给我发一张表格', '今天我拍了张照片', 'I sent you a photo', '发现照片里有一只猫', '看了你发的照片'])(
    '明确请求模式不把聊天内容当作授权“%s”', async text => {
      const { turn, submit } = setup(text)
      expect(turn.instruction).toBe('')
      turn.read(reply)
      await turn.send()
      expect(submit).not.toHaveBeenCalled()
    },
  )

  it.each(['不发图', '我没让你发图', '不需要自拍', '照片不用发了', '先别给我发图', '只要文字', 'Do not send images', 'Don’t send a photo', '', marker])(
    '即使允许主动发图也跳过拒绝、空消息和用户粘贴的内部标记“%s”', async text => {
      const { turn, submit } = setup(text, { image_mode: 'auto' })
      expect(turn.instruction).toBe('')
      turn.read(reply)
      await turn.send()
      expect(submit).not.toHaveBeenCalled()
    },
  )

  it('主动模式只在角色给出独立画面描述时提交，明确要求时仍标记为用户请求', async () => {
    const natural = setup('今天的海边好美', { image_mode: 'auto' })
    const chat = setup('早上好', { image_mode: 'auto' })
    const asked = setup('发张自拍', { image_mode: 'auto' })
    expect(natural.turn.instruction).toContain('自然地想分享')
    natural.turn.read(reply)
    chat.turn.read('["早上好"]')
    asked.turn.read(reply)
    await Promise.all([natural.turn.send(), chat.turn.send(), asked.turn.send()])
    expect(natural.submit.mock.calls[0][1].trigger).toBe('auto')
    expect(asked.submit.mock.calls[0][1].trigger).toBe('request')
    expect(chat.submit).not.toHaveBeenCalled()
    expect(chat.alertUser).not.toHaveBeenCalled()
  })

  it.each(['request', 'auto'])('达到日限后拒绝提交，只有明确请求才显示提示 %s', async mode => {
    const { turn, alertUser, submit } = setup(mode === 'request' ? '发张图' : '晚上好', {
      image_mode: mode, image_used_today: 3,
    })
    expect(turn.instruction).toBe('')
    turn.read(reply)
    await turn.send()
    expect(submit).not.toHaveBeenCalled()
    if (mode === 'request') expect(alertUser).toHaveBeenCalledWith(expect.stringContaining('次数已用完'))
    else expect(alertUser).not.toHaveBeenCalled()
  })

  it.each([
    JSON.stringify(['这是一个示例：' + marker]),
    JSON.stringify([{ type: 'reply_to', content: marker }]),
    JSON.stringify({ content: marker }),
    '[[MIRAGE_PHOTO:画面描述]]',
    '[[MIRAGE_PHOTO:https://example.invalid/picture]]',
    '[[MIRAGE_PHOTO:data:image/png;base64,XXXX]]',
  ])('引用、工具消息和无效描述不触发生图 %s', async raw => {
    const { turn, submit } = setup()
    expect(turn.read(raw)).not.toContain('MIRAGE_PHOTO')
    await turn.send()
    expect(submit).not.toHaveBeenCalled()
  })

  it('同一轮多次标记及并发发送只提交第一张，提交失败不会重试', async () => {
    const { turn, submit, alertUser } = setup()
    submit.mockRejectedValueOnce(new Error('请求超时'))
    expect(turn.read(JSON.stringify(['好', marker, '[[MIRAGE_PHOTO：第二张]]']))).toBe('["好"]')
    await Promise.all([turn.send(), turn.send()])
    await turn.send()
    expect(submit).toHaveBeenCalledTimes(1)
    expect(submit.mock.calls[0][1].prompt).toBe('海边的晚霞')
    expect(alertUser).toHaveBeenCalledTimes(1)
    expect(alertUser).toHaveBeenCalledWith('请求超时')
  })

  it('重新打开同一条消息时使用相同的生图回执，新消息可独立生图', async () => {
    const submit = vi.fn()
    for (const id of ['m1', 'm1', 'm2']) {
      const turn = preparePhotoTurn('a', id, '发张图', config, submit, vi.fn())
      turn.read(marker)
      await turn.send()
    }
    const receipts = submit.mock.calls.map(([, payload]) => payload.request_id)
    expect(receipts[0]).toBe(receipts[1])
    expect(receipts[0]).not.toBe(receipts[2])
  })

  it('两段聊天的图片按原会话提交，乱序回复不串图，使用不同请求编号', async () => {
    const submit = vi.fn()
    const a = preparePhotoTurn('a', 'm1', '发张图', config, submit, vi.fn())
    const b = preparePhotoTurn('b', 'm1', '发张图', config, submit, vi.fn())
    b.read('["[[MIRAGE_PHOTO:月光]]"]')
    a.read(reply)
    await Promise.all([b.send(), a.send()])
    expect(submit.mock.calls.map(([id, payload]) => [id, payload.prompt])).toEqual([['b', '月光'], ['a', '海边的晚霞']])
    expect(submit.mock.calls[0][1].request_id).not.toBe(submit.mock.calls[1][1].request_id)
  })
})
