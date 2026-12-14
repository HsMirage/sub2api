import { beforeEach, describe, expect, it, vi } from 'vitest'
import { phoneAPI } from '@/api/phone'

const client = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ default: client }))

describe('小手机站内生图请求', () => {
  const { signal } = new AbortController()
  const api = phoneAPI(17, signal)
  const options = { baseURL: '/api/v1', signal, headers: { 'X-Phone-Owner': '17' } }
  beforeEach(() => {
    for (const request of Object.values(client)) request.mockReset().mockResolvedValue({ data: {} })
  })

  it('单独绑定生图分组，透传站内验证，读取该分组的模型并保存设置', async () => {
    const proof = { method: 'totp' as const, totp_code: '123456' }
    const settings = { group_id: 32, mode: 'auto' as const, model: 'gpt-image-1', daily_limit: 8 }
    await api.selectImageGroup(32, proof)
    expect(client.post).toHaveBeenCalledWith('/phone/image-group', { group_id: 32, verification: proof }, options)
    client.get.mockResolvedValueOnce({ data: { models: ['gpt-image-1'] } })
    expect(await api.imageModels()).toEqual(['gpt-image-1'])
    expect(client.get).toHaveBeenCalledWith('/phone/image-models', options)
    await api.imageSettings(settings)
    expect(client.put).toHaveBeenCalledWith('/phone/image-settings', settings, options)
  })

  it.each(['request', 'auto'] as const)('按触发方式 %s 发送一张图，保留请求编号与账号标记', async trigger => {
    const request = { group_id: 32, model: 'gpt-image-1', prompt: '蓝天', request_id: crypto.randomUUID(), trigger }
    const result = { image: 'data:image/png;base64,YQ==' }
    client.post.mockResolvedValueOnce({ data: result })
    expect(await api.image(request)).toEqual(result)
    expect(client.post).toHaveBeenCalledWith('/phone/image', request, { ...options, timeout: 360000 })
  })

  it('上限错误直接交给页面处理，不自动重试', async () => {
    const error = { reason: 'PHONE_IMAGE_LIMIT', message: '已达到每日生图次数上限' }
    client.post.mockRejectedValueOnce(error)
    await expect(api.image({ group_id: 32, model: 'gpt-image-1', prompt: '蓝天', request_id: crypto.randomUUID(), trigger: 'auto' })).rejects.toEqual(error)
    expect(client.post).toHaveBeenCalledTimes(1)
  })
})
