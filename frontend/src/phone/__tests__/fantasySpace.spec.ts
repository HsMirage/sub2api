import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import { describe, expect, it, vi } from 'vitest'
import { preparePhotoTurn } from '../../../phone/photo.js'

const handset = readFileSync('phone/handset.js', 'utf8')
const extracted = [
  'cloneDesignImages',
  'sortDesignImagesForRef',
  'getActivePersonaForChat',
  'getMirageReferenceImages',
  'buildOfflineVideoTimelineTemplate',
  'buildOfflineVideoStoryboardPrompt',
  'safeExtractMessageContent',
].map(name => {
  const match = handset.match(new RegExp(`^(?:async )?function ${name}\\([\\s\\S]*?^\\}`, 'm'))
  if (!match) throw new Error(`missing function ${name}`)
  return match[0]
}).join('\n')

function createSandbox(overrides: Record<string, unknown> = {}) {
  const ctx: Record<string, unknown> = {
    MIRAGE_DESIGN_IMAGE_URI: /^data:image\/(?:png|jpeg|webp);base64,/,
    MIRAGE_COUPLE_HINT: /(?:合影|合照|一起|两人|两个人|双人|我们|牵手|拥抱|同框|你和我|和我|陪我|面对面|互动|with me|together|couple)/i,
    phoneRandomUUID: () => 'uuid-1',
    characters: [],
    personas: [],
    getCurrentChatSettings: () => ({}),
    ...overrides,
  }
  const source = `const MIRAGE_DESIGN_IMAGE_URI = /^data:image\\/(?:png|jpeg|webp);base64,/;\nconst MIRAGE_COUPLE_HINT = /(?:合影|合照|一起|两人|两个人|双人|我们|牵手|拥抱|同框|你和我|和我|陪我|面对面|互动|with me|together|couple)/i;\n${extracted}\n;this`
  return runInNewContext(source, ctx) as {
    getMirageReferenceImages: (chatID: string, prompt?: string) => string[]
    buildOfflineVideoTimelineTemplate: (seconds: number) => string
    buildOfflineVideoStoryboardPrompt: (messages: unknown[], character: unknown, persona: unknown, duration: number, hasRefs: boolean) => { role: string; content: string }[]
  }
}

describe('幻境空间参考图与线下剧情视频分镜', () => {
  const imgA = 'data:image/jpeg;base64,AAAA'
  const imgB = 'data:image/png;base64,BBBB'
  const imgC = 'data:image/webp;base64,CCCC'
  const imgD = 'data:image/jpeg;base64,DDDD'
  const userImg = 'data:image/jpeg;base64,UUUU'

  it('优先选取角色三视图作为参考图，并在合影或空位时融入当前面具照片，总数最多 3 张', () => {
    const actions = createSandbox({
      characters: [{
        id: 'c1',
        name: '林雾',
        designImages: [
          { id: '1', label: '细节图', dataUrl: imgA },
          { id: '2', label: '三视图', dataUrl: imgB },
          { id: '3', label: '细节图', dataUrl: imgC },
          { id: '4', label: '细节图', dataUrl: imgD },
        ],
      }],
      personas: [{
        id: 'p1',
        name: '星野',
        designImages: [{ id: 'u1', label: '三视图', dataUrl: userImg }],
      }],
      getCurrentChatSettings: () => ({ currentPersonaId: 'p1' }),
    })

    // 非合影且角色已有 3+ 张图时：三视图排第一，取前 3 张角色图
    expect(actions.getMirageReferenceImages('c1', '窗边独处自拍')).toEqual([imgB, imgA, imgC])
    // 合影场景时：取前 2 张角色图（三视图优先）+ 1 张面具参考图
    expect(actions.getMirageReferenceImages('c1', '我们一起在海边合影')).toEqual([imgB, imgA, userImg])
  })

  it('preparePhotoTurn 会在发图提交时附带解析到的参考图列表', async () => {
    const submit = vi.fn().mockResolvedValue(undefined)
    const turn = preparePhotoTurn(
      'c1', 'm1', '给我发一张自拍吧',
      { image_group_id: 9, image_model: 'gpt-image-1', image_mode: 'request', image_daily_limit: 5, image_used_today: 0 },
      submit, vi.fn(),
      { getReferenceImages: () => [imgB, userImg] },
    )
    turn.read('["好呀", "[[MIRAGE_PHOTO:暖色灯光下微笑自拍]]"]')
    await turn.send()
    expect(submit).toHaveBeenCalledWith('c1', expect.objectContaining({
      group_id: 9,
      model: 'gpt-image-1',
      prompt: '暖色灯光下微笑自拍',
      reference_images: [imgB, userImg],
    }))
  })

  it('线下剧情视频分镜提示词生成按目标秒数提供“xx秒：xxx”时间轴模版', () => {
    const actions = createSandbox()
    const tpl = actions.buildOfflineVideoTimelineTemplate(10)
    expect(tpl).toContain('0-')
    expect(tpl).toContain('秒：')
    expect(tpl).toContain('10秒：')

    const payload = actions.buildOfflineVideoStoryboardPrompt(
      [
        { sender: 'user', content: '我递给她一把伞，雨点打在石板路上。' },
        { sender: 'received', content: '她抬起头，眼里映着街灯微光，轻声道谢。' },
      ],
      { name: '林雾', bio: '黑发温柔的插画师' },
      { name: '星野', description: '穿风衣的摄影师' },
      8,
      true,
    )
    expect(payload).toHaveLength(2)
    expect(payload[0].role).toBe('system')
    expect(payload[0].content).toContain('8 秒')
    expect(payload[0].content).toContain('秒：')
    expect(payload[0].content).toContain('设计参考图')
    expect(payload[1].content).toContain('林雾')
    expect(payload[1].content).toContain('星野')
    expect(payload[1].content).toContain('雨点打在石板路上')
  })
})
