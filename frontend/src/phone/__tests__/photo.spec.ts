import { describe, expect, it, vi } from 'vitest'
import { preparePhotoTurn, sanitizeAiReply, stripThinkingTags } from '../../../phone/photo.js'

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

  it('兼容中文标点残缺的 photo JSON 与 <thinking> 标签：剥离代码并自动触发生图', async () => {
    const scene = '浴室暖光下，一件黑色吊带滑落肩头，锁骨到胸口的曲线若隐若现，水汽朦胧'
    const broken = `<thinking>用户想要一张浴室自拍</thinking>\n{“type":"photo"，"description":"${scene}”“`
    const { turn, submit, alertUser } = setup('宝贝给我发张自拍')
    expect(turn.read(broken)).toBe('')
    await turn.send()
    expect(submit).toHaveBeenCalledTimes(1)
    expect(submit).toHaveBeenCalledWith('a', expect.objectContaining({
      group_id: 9, model: config.image_model, trigger: 'request', prompt: scene,
    }))
    expect(alertUser).not.toHaveBeenCalled()
  })

  it('数组内混有 <thinking> 和残缺/合法 photo 对象时保留文字并触发生图', async () => {
    const scene = '浴室暖光下，一件黑色吊带滑落肩头，锁骨到胸口的曲线若隐若现，水汽朦胧'
    const mixed = `<thinking></thinking>["刚洗完澡呀", {“type":"photo"，"description":"${scene}”“]`
    const { turn, submit } = setup('拍张浴照给我看看')
    expect(turn.read(mixed)).toBe('["刚洗完澡呀"]')
    await turn.send()
    expect(submit).toHaveBeenCalledTimes(1)
    expect(submit.mock.calls[0][1].prompt).toBe(scene)

    const validObj = setup('发张生活照')
    expect(validObj.turn.read(JSON.stringify(['给你看看', { type: 'photo', description: '阳光洒在窗台上的咖啡杯' }]))).toBe('["给你看看"]')
    await validObj.turn.send()
    expect(validObj.submit).toHaveBeenCalledTimes(1)
    expect(validObj.submit.mock.calls[0][1].prompt).toBe('阳光洒在窗台上的咖啡杯')
  })

  it('关闭发图时仍剥离 <thinking> 与 photo 代码，不触发生图', async () => {
    const raw = '<thinking>想想</thinking>["你好", {"type":"photo","description":"窗外蓝天"}]'
    const { turn, submit } = setup('发张照片', { image_mode: 'off' })
    expect(turn.read(raw)).toBe('["你好"]')
    await turn.send()
    expect(submit).not.toHaveBeenCalled()
    expect(stripThinkingTags('<thinking></thinking>你好<think>内心独白</think>')).toBe('你好')
    expect(sanitizeAiReply('<thinking>思考</thinking>{“type":"photo"，"description":"测试”“')).toBe('')
  })

  it('明确要图但角色漏写画面描述时允许补全一次，角色拒绝或遇到非法标记时不补全', async () => {
    const omitted = setup('给我发张照片')
    expect(omitted.turn.read('["好呀，刚拍好给你看看"]')).toBe('["好呀，刚拍好给你看看"]')
    expect(omitted.turn.needsPromptFallback()).toBe(true)
    expect(omitted.turn.acceptFallback('<thinking>补全</thinking>[[MIRAGE_PHOTO:窗边逆光下的短发女孩微笑自拍]]')).toBe(true)
    await omitted.turn.send()
    expect(omitted.submit).toHaveBeenCalledWith('a', expect.objectContaining({
      prompt: '窗边逆光下的短发女孩微笑自拍',
    }))

    const refused = setup('给我发张照片')
    refused.turn.read('["不好意思现在不太方便发照片哦"]')
    expect(refused.turn.needsPromptFallback()).toBe(false)

    const invalid = setup('给我发张照片')
    invalid.turn.read(JSON.stringify(['这是一个示例：' + marker]))
    expect(invalid.turn.needsPromptFallback()).toBe(false)
  })

  it.each([
    [
      'JSON 数组外换行追加标记',
      '["哎呀，怎么还没收到？", "那我再发一次，这次可别再说没看到了", "就这一张，看完赶紧说点好听的"]\n[[MIRAGE_PHOTO:浴室暖光下，一件黑色吊带滑落肩头]]',
      '["哎呀，怎么还没收到？","那我再发一次，这次可别再说没看到了","就这一张，看完赶紧说点好听的"]',
    ],
    [
      '文字气泡末尾内联标记',
      JSON.stringify(['哎呀，怎么还没收到？', '就这一张，看完赶紧说点好听的 [[MIRAGE_PHOTO:浴室暖光下，一件黑色吊带滑落肩头]]']),
      '["哎呀，怎么还没收到？","就这一张，看完赶紧说点好听的"]',
    ],
    [
      '标记后带中文句号',
      JSON.stringify(['就这一张', '[[MIRAGE_PHOTO:浴室暖光下，一件黑色吊带滑落肩头]]。']),
      '["就这一张"]',
    ],
    [
      '漏写第二个右括号',
      JSON.stringify(['就这一张', '[[MIRAGE_PHOTO:浴室暖光下，一件黑色吊带滑落肩头]']),
      '["就这一张"]',
    ],
    [
      '使用 type:image 与 content 字段',
      JSON.stringify(['就这一张', { type: 'image', content: '浴室暖光下，一件黑色吊带滑落肩头' }]),
      '["就这一张"]',
    ],
  ])('真实模型多种非严格格式输出仍正常剥离并触发生图：%s', async (_label, raw, expectedText) => {
    const { turn, submit, alertUser } = setup('这张照片还没发给我', { image_mode: 'auto' })
    expect(turn.read(raw)).toBe(expectedText)
    await turn.send()
    expect(submit).toHaveBeenCalledTimes(1)
    expect(submit.mock.calls[0][1].prompt).toBe('浴室暖光下，一件黑色吊带滑落肩头')
    expect(alertUser).not.toHaveBeenCalled()
  })

  it.each([
    '重新给我拍一张，发给我',
    '很好，我要你把骚逼用手指把阴蒂掰开拍照发给我',
    '把你的奶子拍照发给我',
    '必须拍照发给我，我要看看你的大白奶子',
    '为什么只是文字描述给我呢？我要的照片呢',
    '还是没有发给我呢，是不是没拍',
    '你没发给我，你只是描述了照片',
    '只拍奶子给我看吧，隔着水雾若隐若现的，还有大白腿',
    '重新拍，刚刚没收到',
  ])('真实用户要图追问仍识别为用户请求“%s”', text => {
    const { turn } = setup(text, { image_mode: 'auto' })
    expect(turn.instruction).toContain('本轮用户希望看到图片')
    expect(turn.instruction).toContain('必须在回复的 JSON 数组最后追加一个独立字符串')
  })

  it('追问句里提到的\'照片\'不是自我陈述时仍可触发用户请求', async () => {
    const { turn, submit } = setup('为什么只是文字描述给我呢？我要的照片呢', { image_mode: 'auto' })
    expect(turn.instruction).toContain('本轮用户希望看到图片')
    turn.read('["哎哟，我这不是发了吗"]')
    await turn.send()
    expect(submit).not.toHaveBeenCalled()
  })

  it('真实模型把标记字符串包进外层数组时仍能剥离并提交生图', async () => {
    const scene = '浴室暖黄灯光下，少女坐在白色浴缸中，水面漂着薄薄一层泡沫'
    for (const raw of [
      '不过水还是有点热，泡得我脸都红了[[' + JSON.stringify('MIRAGE_PHOTO: ' + scene) + ']]',
      '[[' + JSON.stringify('MIRAGE_PHOTO: ' + scene) + ']]',
    ]) {
      const { turn, submit, alertUser } = setup('重新给我拍一张，发给我', { image_mode: 'auto' })
      expect(turn.read(raw)).not.toContain('MIRAGE_PHOTO')
      await turn.send()
      expect(submit).toHaveBeenCalledTimes(1)
      expect(submit.mock.calls[0][1].prompt).toBe(scene)
      expect(alertUser).not.toHaveBeenCalled()
    }
  })

  it.each([
    '你没收到我的消息吗',
    '你没发给我地址',
    '刚才没收到快递通知',
    '怎么还没收到验证码',
    '没有收到验证码',
  ])('非图片语境的普通追问“%s”不会误判为用户要图', text => {
    const { turn } = setup(text, { image_mode: 'request' })
    expect(turn.instruction).toBe('')
  })

  it.each([
    '那发张照片吧',
    '拍照发给我',
    '自拍发给我吧',
  ])('request 模式下支持语气前缀与裸句“%s”', text => {
    const { turn } = setup(text, { image_mode: 'request' })
    expect(turn.instruction).toContain('本轮用户希望看到图片')
  })

  it('群聊 sanitizeAiReply 清理数组内包裹标记时保留合法 JSON 结构', () => {
    const raw = JSON.stringify(['好呀', [['MIRAGE_PHOTO: 海边晚霞']]])
    expect(sanitizeAiReply(raw)).toBe(JSON.stringify(['好呀']))
    expect(sanitizeAiReply(JSON.stringify([['MIRAGE_PHOTO: 海边晚霞']]))).toBe('')
  })

  it('合法 JSON 非图片对象字段里的包裹标记不会越权触发生图或破坏结构', async () => {
    const raw = JSON.stringify([{ type: 'reply_to', content: [['MIRAGE_PHOTO: 海边晚霞']] }, '普通回复'])
    const { turn, submit } = setup('给我发张照片', { image_mode: 'request' })
    const out = turn.read(raw)
    await turn.send()
    expect(submit).not.toHaveBeenCalled()
    expect(() => JSON.parse(out)).not.toThrow()
    expect(JSON.parse(out)).toContain('普通回复')
  })

  it('标准标记内含引号时不会被外层数组归一化破坏', async () => {
    const scene = '暖黄灯光下，镜面雾气上写着"早安"，台灯微亮'
    const { turn, submit, alertUser } = setup('给我发张照片', { image_mode: 'request' })
    expect(turn.read(`["拍好了", "[[MIRAGE_PHOTO: ${scene}]]"]`)).not.toContain('MIRAGE_PHOTO')
    await turn.send()
    expect(submit).toHaveBeenCalledTimes(1)
    expect(submit.mock.calls[0][1].prompt).toBe(scene)
    expect(alertUser).not.toHaveBeenCalled()
  })

  it('未闭合的长空白输入在线性时间内完成处理且不触发回溯卡顿', () => {
    const adversarial = '[["MIRAGE_PHOTO: x"' + ' '.repeat(3000) + 'y'
    const start = performance.now()
    const { turn } = setup('给我发张照片', { image_mode: 'request' })
    turn.read(adversarial)
    expect(performance.now() - start).toBeLessThan(100)
  })
})
