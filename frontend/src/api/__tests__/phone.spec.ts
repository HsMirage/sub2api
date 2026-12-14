import { beforeEach, describe, expect, it, vi } from 'vitest'
import { phoneAPI } from '@/api/phone'

const client = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ default: client }))

describe('小手机站内请求', () => {
  beforeEach(() => {
    for (const request of Object.values(client)) request.mockReset().mockResolvedValue({ data: {} })
  })

  it('读写请求固定使用打开页面时的账号，切换账号后旧页面仍带原账号标记', async () => {
    const controller = new AbortController()
    const old = phoneAPI(15, controller.signal)
    const current = phoneAPI(16, new AbortController().signal)
    const options = { headers: { 'X-Phone-Owner': '15' }, baseURL: '/api/v1', signal: controller.signal }
    await current.state()
    await old.groups()
    await old.verificationFactors()
    await old.manifest(1000)
    await old.read(['row'])
    await old.save([{ name: 'row', revision: 7, value: null }])
    expect(client.get).toHaveBeenCalledWith('/phone/state', expect.objectContaining({ headers: { 'X-Phone-Owner': '16' } }))
    expect(client.get).toHaveBeenCalledWith('/groups/available', options)
    expect(client.get).toHaveBeenCalledWith('/user/security/verification-factors', options)
    expect(client.get).toHaveBeenCalledWith('/phone/manifest', { ...options, params: { after: 1000 } })
    expect(client.post).toHaveBeenCalledWith('/phone/read', { names: ['row'] }, options)
    expect(client.put).toHaveBeenCalledWith('/phone/data', { changes: [{ name: 'row', revision: 7, value: null }] }, { ...options, timeout: 180000 })
  })

  it('升级只提交目标档位和应付差价，保留方案版本及重试订单号', async () => {
    const api = phoneAPI(15, new AbortController().signal)
    const order = crypto.randomUUID()
    const plan = { gb: 10, cents: 2000, due_cents: 1000 }
    client.post.mockRejectedValueOnce(new Error('网络中断'))
    await expect(api.purchase(plan, 3, order)).rejects.toThrow('网络中断')
    await api.purchase(plan, 3, order)
    expect(client.post.mock.calls[1]).toEqual(client.post.mock.calls[0])
    expect(client.post).toHaveBeenCalledWith('/phone/storage', {
      order_id: order, gb: 10, cents: 1000, plan_version: 3,
    }, expect.objectContaining({ headers: { 'X-Phone-Owner': '15' } }))
  })
})
