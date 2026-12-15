import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import type { phoneAPI, PhoneState } from '@/api/phone'
import PhoneSettings from '../PhoneSettings.vue'

const groups = vi.hoisted(() => vi.fn())
const factors = vi.hoisted(() => vi.fn())
vi.mock('@/stores', () => ({ useAuthStore: () => ({ user: { balance: 8 } }) }))

const state: PhoneState = {
  revision: 2, used_bytes: 1000, plan_gb: 1, paid_until: null, plan_version: 0, plans: [],
  group_id: 11, model: 'chat-model', temperature: 0.7,
  image_group_id: 0, image_model: '', image_mode: 'off', image_daily_limit: 3, image_used_today: 2,
}
const proof = { method: 'totp', totp_code: '123456' }
const verification = defineComponent({
  template: '<div>站内身份验证</div>',
  setup(_, { expose }) { expose({ buildVerification: () => proof }) },
})
const selected = { ...state, image_group_id: 12 }
const api = {
  groups, verificationFactors: factors, purchase: vi.fn(),
  state: vi.fn(), models: vi.fn(), model: vi.fn(), select: vi.fn(),
  imageSettings: vi.fn(), imageModels: vi.fn(), selectImageGroup: vi.fn(),
  videoSettings: vi.fn(), videoModels: vi.fn(), selectVideoGroup: vi.fn(),
}
beforeEach(() => {
  vi.resetAllMocks()
  HTMLDialogElement.prototype.showModal = vi.fn()
  groups.mockResolvedValue([
    { id: 11, name: '聊天分组', platform: 'openai', allow_image_generation: false },
    { id: 12, name: '插画', platform: 'openai', allow_image_generation: true },
    { id: 13, name: '不支持的分组', platform: 'gemini', allow_image_generation: true },
    { id: 14, name: '摄影', platform: 'grok', allow_image_generation: true },
    { id: 15, name: '混合', platform: 'composite', allow_image_generation: true },
  ])
  factors.mockResolvedValue({ totp: true })
  api.state.mockResolvedValue(state)
  api.models.mockResolvedValue(['chat-model'])
  api.model.mockResolvedValue(state)
  api.selectImageGroup.mockResolvedValue(selected)
  api.imageModels.mockResolvedValue(['gpt-image-1', 'gpt-image-2'])
  api.imageSettings.mockResolvedValue(selected)
  api.selectVideoGroup.mockResolvedValue({ ...state, video_group_id: 14 })
  api.videoModels.mockResolvedValue(['grok-imagine-video-1.5', 'grok-imagine-video'])
  api.videoSettings.mockResolvedValue({ ...state, video_group_id: 14, video_model: 'grok-imagine-video-1.5' })
})
async function open(initial = state, panel: 'api' | 'storage' = 'api') {
  const wrapper = mount(PhoneSettings, {
    props: { state: initial, api: api as unknown as ReturnType<typeof phoneAPI>, panel },
    global: { stubs: { UIcon: true, KeyFactorVerification: verification } },
  })
  await flushPromises()
  const press = async (name: string) => {
    await wrapper.findAll('button').find(b => b.text() === name)!.trigger('click')
    await flushPromises()
  }
  const field = (name: string) => wrapper.get(`[aria-label="${name}"]`)
  return { wrapper, press, field }
}

describe('小手机设置', () => {
  it('默认关闭发图，清楚提示每日用量和独立计费', async () => {
    const { wrapper, press, field } = await open()
    await press('角色发图')
    expect((field('发图方式').element as HTMLSelectElement).value).toBe('off')
    expect((field('每日上限').element as HTMLInputElement).value).toBe('3')
    expect(wrapper.text()).toContain('今天已提交 2 次')
    expect(wrapper.text()).toContain('生成失败也计次')
    expect(wrapper.text()).toContain('所有角色共用上限')
    expect(wrapper.text()).toContain('北京时间零点')
    expect(wrapper.text()).toContain('单独计费')
    expect(wrapper.find('a').exists()).toBe(false)
    expect(api.selectImageGroup).not.toHaveBeenCalled()
    expect(api.imageModels).not.toHaveBeenCalled()
    await press('聊天')
    await press('保存设置')
    expect(api.model).toHaveBeenCalledWith(11, 'chat-model', 0.7)
    expect(api.imageSettings).not.toHaveBeenCalled()
  })
  it.each(['auto', 'request'] as const)('模式 %s 独立选择服务，验证通过后才可保存', async mode => {
    api.selectImageGroup.mockRejectedValueOnce({ reason: 'VERIFY_REQUIRED' })
    const { wrapper, press, field } = await open()
    await press('角色发图')
    await field('发图方式').setValue(mode)
    const names = field('生图分组').findAll('option').map(o => o.text())
    expect(names.slice(1)).toEqual(['插画', '摄影', '混合'])
    await field('生图分组').setValue('12')
    await flushPromises()
    expect(api.selectImageGroup).toHaveBeenCalledWith(12, undefined)
    expect(api.imageModels).not.toHaveBeenCalled()
    expect(factors).toHaveBeenCalledOnce()
    await press('验证并创建密钥')
    expect(api.selectImageGroup).toHaveBeenLastCalledWith(12, proof)
    expect(wrapper.emitted('updated')?.[0]).toEqual([selected])
    await wrapper.setProps({ state: selected })
    expect((field('发图方式').element as HTMLSelectElement).value).toBe(mode)
    expect(api.imageSettings).not.toHaveBeenCalled()
    await field('图像模型').setValue('gpt-image-2')
    for (const value of ['0', '3.5', '101', '']) {
      await field('每日上限').setValue(value)
      expect(wrapper.get('.primary').attributes('disabled')).toBeDefined()
    }
    await field('每日上限').setValue('100')
    await press('保存设置')
    expect(api.imageSettings).toHaveBeenCalledWith({ group_id: 12, model: 'gpt-image-2', mode, daily_limit: 100 })
    expect(api.select).not.toHaveBeenCalled()
    expect(api.model).not.toHaveBeenCalled()
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
  it('切换生图分组时保留已选模式和每日上限，保存前服务仍暂停', async () => {
    const { wrapper, press, field } = await open({ ...selected, image_mode: 'auto', image_model: 'gpt-image-1' })
    await press('角色发图')
    await field('每日上限').setValue('7')
    const switched = { ...selected, image_group_id: 14 }
    api.selectImageGroup.mockResolvedValueOnce(switched)
    api.imageModels.mockResolvedValueOnce(['grok-imagine-image'])
    await field('生图分组').setValue('14')
    await flushPromises()
    await wrapper.setProps({ state: switched })
    expect(wrapper.emitted('updated')?.[0]).toEqual([switched])
    expect(api.imageSettings).not.toHaveBeenCalled()
    expect((field('发图方式').element as HTMLSelectElement).value).toBe('auto')
    await press('保存设置')
    expect(api.imageSettings).toHaveBeenCalledWith({ group_id: 14, mode: 'auto', model: 'grok-imagine-image', daily_limit: 7 })
  })
  it('聊天设置打开期间他端关闭发图，首次进入发图页只改上限不会重新启用', async () => {
    const { wrapper, press, field } = await open({ ...selected, image_mode: 'auto', image_model: 'gpt-image-1' })
    await wrapper.setProps({ state: { ...selected, image_daily_limit: 8 } })
    await press('角色发图')
    expect((field('发图方式').element as HTMLSelectElement).value).toBe('off')
    expect((field('每日上限').element as HTMLInputElement).value).toBe('8')
    await field('每日上限').setValue('9')
    await press('保存设置')
    expect(api.imageSettings).toHaveBeenCalledWith({ group_id: 12, mode: 'off', model: '', daily_limit: 9 })
  })
  it('他端修改上限时同步未编辑的发图方式，冲突草稿需再次确认才能覆盖', async () => {
    const { wrapper, press, field } = await open({ ...selected, image_mode: 'auto', image_model: 'gpt-image-1' })
    await press('角色发图')
    await field('每日上限').setValue('7')
    await wrapper.setProps({ state: { ...selected, image_daily_limit: 4 } })
    expect((field('发图方式').element as HTMLSelectElement).value).toBe('off')
    expect((field('每日上限').element as HTMLInputElement).value).toBe('7')
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    await press('保存设置')
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining('每天最多 4 次'))
    expect(api.imageSettings).not.toHaveBeenCalled()
    await press('保存设置')
    expect(api.imageSettings).toHaveBeenCalledWith({ group_id: 12, mode: 'off', model: '', daily_limit: 7 })
    confirm.mockRestore()
  })
  it('切组保留的主动发图草稿遇到他端开启按需发图时要求确认', async () => {
    const { wrapper, press, field } = await open({ ...selected, image_mode: 'auto', image_model: 'gpt-image-1' })
    await press('角色发图')
    const switched = { ...selected, image_group_id: 14 }
    api.selectImageGroup.mockResolvedValueOnce(switched)
    await field('生图分组').setValue('14')
    await flushPromises()
    await wrapper.setProps({ state: switched })
    await wrapper.setProps({ state: { ...switched, image_mode: 'request', image_model: 'gpt-image-1', image_daily_limit: 9 } })
    expect((field('发图方式').element as HTMLSelectElement).value).toBe('auto')
    expect((field('每日上限').element as HTMLInputElement).value).toBe('9')
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    await press('保存设置')
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining('仅按要求发图'))
    expect(api.imageSettings).not.toHaveBeenCalled()
    confirm.mockRestore()
  })
  it('模型读取失败时展示原因，仍可关闭发图', async () => {
    api.imageModels.mockRejectedValueOnce({ message: '当前分组已暂停生图' })
    const { wrapper, press, field } = await open({ ...selected, image_mode: 'auto', image_model: 'gpt-image-1' })
    await press('角色发图')
    expect(wrapper.get('[role="alert"]').text()).toContain('当前分组已暂停生图')
    await field('发图方式').setValue('off')
    await press('保存设置')
    expect(api.imageSettings).toHaveBeenCalledWith({ group_id: 12, mode: 'off', model: '', daily_limit: 3 })
  })
  it('未开放生图时提供说明和重新加载入口', async () => {
    groups.mockResolvedValueOnce([])
    const { wrapper, press, field } = await open()
    await press('角色发图')
    await field('发图方式').setValue('request')
    expect(wrapper.text()).toContain('没有可用的生图分组')
    await press('重新加载分组')
    expect(field('生图分组').text()).toContain('插画')
  })
  it('云空间仍读取容量，不请求模型或分组', async () => {
    const { wrapper } = await open(state, 'storage')
    expect(wrapper.text()).toContain('1 GB 免费空间')
    expect(wrapper.text()).not.toContain('角色发图')
    expect(api.state).toHaveBeenCalledOnce()
    expect(groups).not.toHaveBeenCalled()
  })
  it('报价冲突且刷新失败时隐藏过期报价，重载后需重新确认金额', async () => {
    const initial = { ...state, plans: [{ gb: 10, cents: 2000, due_cents: 2000 }] }
    const latest = { ...initial, plan_version: 1, plans: [{ gb: 10, cents: 2000, due_cents: 1200 }] }
    api.state.mockResolvedValueOnce(initial).mockRejectedValueOnce(new Error('网络异常')).mockResolvedValueOnce(latest)
    api.purchase.mockRejectedValueOnce({ reason: 'PHONE_CONFLICT' })
    const { wrapper, press } = await open(initial, 'storage')
    await wrapper.get('.plan').trigger('click')
    await press('确认从余额支付 ¥20')
    expect(wrapper.get('[role="alert"]').text()).toContain('网络异常')
    expect(wrapper.find('.plan').exists()).toBe(false)
    await press('重新加载报价')
    await wrapper.setProps({ state: latest })
    expect(api.purchase).toHaveBeenCalledTimes(1)
    await wrapper.get('.plan').trigger('click')
    expect(wrapper.get('.primary').text()).toContain('¥12')
  })
  it('二次打开后可直接点击拉取模型刷新完整模型列表', async () => {
    api.models.mockResolvedValueOnce(['chat-model']).mockResolvedValueOnce(['chat-model', 'gpt-5', 'claude-sonnet-4'])
    const { wrapper, field } = await open()
    expect(field('聊天模型').findAll('option').map(o => o.text()).slice(1)).toEqual(['chat-model'])
    await wrapper.get('.fetch-models-btn').trigger('click')
    await flushPromises()
    expect(api.models).toHaveBeenCalledTimes(2)
    expect(field('聊天模型').findAll('option').map(o => o.text()).slice(1)).toEqual(['chat-model', 'gpt-5', 'claude-sonnet-4'])
    expect(wrapper.get('[role="status"]').text()).toContain('已拉取 3 个可用模型')
  })
  it('剧情视频页支持选择视频分组、拉取视频模型并保存设置', async () => {
    const { wrapper, press, field } = await open()
    await press('剧情视频')
    await field('视频分组').setValue('14')
    await flushPromises()
    const videoSelected = { ...state, video_group_id: 14 }
    expect(api.selectVideoGroup).toHaveBeenCalledWith(14, undefined)
    await wrapper.setProps({ state: videoSelected })
    await field('视频模型').setValue('grok-imagine-video-1.5')
    await press('保存设置')
    expect(api.videoSettings).toHaveBeenCalledWith({ group_id: 14, model: 'grok-imagine-video-1.5' })
  })
})
