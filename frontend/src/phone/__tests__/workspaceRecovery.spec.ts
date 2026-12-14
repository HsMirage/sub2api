import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import PhoneWorkspace from '../PhoneWorkspace.vue'

const mocks = vi.hoisted(() => ({
  state: vi.fn(), open: vi.fn(), retry: vi.fn(), post: vi.fn(),
  status: (_value: string) => {},
}))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ user: { id: 9 } }) }))
vi.mock('@/api/phone', () => ({ phoneAPI: () => ({ state: mocks.state }) }))
vi.mock('../PhoneSettings.vue', () => ({ default: { name: 'PhoneSettings', template: '<div />' } }))
vi.mock('../cloud', () => ({
  PhoneCloud: class {
    constructor(_id: number, _api: unknown, status: (value: string) => void) { mocks.status = status }
    open = mocks.open
    retry = mocks.retry
    close = vi.fn()
  },
}))
const initial = { revision: 1, group_id: 10, model: 'old', temperature: 0.7, plan_gb: 1, used_bytes: 0 }
const port = { postMessage: mocks.post, close: vi.fn(), onmessage: vi.fn() }
beforeEach(() => {
  vi.resetAllMocks()
  vi.useFakeTimers()
  vi.stubGlobal('MessageChannel', class { port1 = port; port2 = {} })
  mocks.state.mockResolvedValue(initial)
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})
async function start() {
  const wrapper = mount(PhoneWorkspace, {
    props: { userId: 9 },
    global: { stubs: { RouterLink: true, UIcon: true } },
  })
  const frame = wrapper.get('iframe')
  Object.defineProperty(frame.element, 'contentWindow', { value: { postMessage: vi.fn() } })
  await frame.trigger('load')
  const receive = async (type: string, payload?: unknown) => {
    await port.onmessage({ data: { type, payload } })
    await nextTick()
  }
  return { wrapper, receive }
}

describe('工作区恢复与导航', () => {
  it('启动使用恢复期间保存的设置，延迟就绪会清除超时提示', async () => {
    let resume!: () => void
    mocks.open.mockImplementationOnce(() => new Promise<void>(resolve => { resume = resolve }))
    const { wrapper, receive } = await start()
    const loading = receive('connected')
    await flushPromises()
    await receive('settings')
    wrapper.getComponent({ name: 'PhoneSettings' }).vm.$emit('updated', { ...initial, model: 'new' })
    await vi.advanceTimersByTimeAsync(60001)
    expect(wrapper.text()).toContain('连接超时')
    resume()
    await loading
    expect(mocks.post).toHaveBeenCalledWith({ type: 'start', payload: expect.objectContaining({ model: 'new' }) })
    await receive('ready')
    expect(wrapper.find('.stage-status').exists()).toBe(false)
    wrapper.unmount()
  })

  it('已发现其他设备更新时仍优先允许重试本机同步', async () => {
    const { wrapper, receive } = await start()
    await receive('connected')
    await receive('ready')
    mocks.status('synced')
    mocks.state.mockResolvedValueOnce({ ...initial, revision: 2 })
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(wrapper.get('.sync-alert').text()).toContain('立即同步')
    for (const status of ['pending', 'capacity', 'failed']) {
      mocks.status(status)
      await nextTick()
      const action = wrapper.get('.sync-alert button')
      expect(action.text()).toBe('重试同步')
      await action.trigger('click')
    }
    expect(mocks.retry).toHaveBeenCalledTimes(3)
    wrapper.unmount()
  })

  it('角色编辑入口是独立按钮，群聊不显示角色编辑入口', async () => {
    const { wrapper, receive } = await start()
    await receive('connected')
    await receive('ready')
    await receive('inbox', [{ id: 'c', name: '青禾' }, { id: 'g', name: '邮局', group: true }])
    await wrapper.findAll('.phone-navigation button')[1].trigger('click')
    expect(wrapper.findAll('.recent-list .edit-role')).toHaveLength(1)
    await wrapper.get('.recent-list button.person + button[aria-label="编辑角色 青禾"]').trigger('click')
    expect(mocks.post).toHaveBeenLastCalledWith({ type: 'navigate', payload: { type: 'edit', id: 'c' } })
    wrapper.unmount()
  })
})
