import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import PhoneWorkspace from '../PhoneWorkspace.vue'

const mocks = vi.hoisted(() => ({
  state: vi.fn(), open: vi.fn(), retry: vi.fn(), post: vi.fn(),
  enqueue: vi.fn(), flush: vi.fn(), backupPending: vi.fn(), restorePending: vi.fn(), discardPending: vi.fn(),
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
    enqueue = mocks.enqueue
    flush = mocks.flush
    backupPending = mocks.backupPending
    restorePending = mocks.restorePending
    discardPending = mocks.discardPending
    close = vi.fn()
  },
}))
const initial = { revision: 1, group_id: 10, model: 'old', temperature: 0.7, plan_gb: 1, used_bytes: 0 }
const port = { postMessage: mocks.post, close: vi.fn(), onmessage: vi.fn() }
beforeEach(() => {
  vi.resetAllMocks()
  vi.useFakeTimers()
  vi.stubGlobal('MessageChannel', class { port1 = port; port2 = {} })
  vi.stubGlobal('alert', vi.fn())
  vi.stubGlobal('confirm', vi.fn(() => true))
  mocks.state.mockResolvedValue(initial)
})
afterEach(() => {
  vi.restoreAllMocks()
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

  it('套餐配置不变也刷新空间用量，拒绝旧版本的轮询结果', async () => {
    const { wrapper, receive } = await start()
    await receive('connected')
    await receive('ready')
    mocks.status('synced')
    mocks.state.mockResolvedValueOnce({ ...initial, revision: 2, used_bytes: 1e6 })
    await vi.advanceTimersByTimeAsync(30000)
    expect(wrapper.get('.usage').text()).toContain('1.0 MB')
    expect(mocks.post).not.toHaveBeenCalledWith(expect.objectContaining({ type: 'config' }))
    await vi.advanceTimersByTimeAsync(30000)
    expect(wrapper.get('.usage').text()).toContain('1.0 MB')
    wrapper.unmount()
  })

  it('立即同步等待内页最后一批修改和对应确认，再等待云端写入成功', async () => {
    const { wrapper, receive } = await start()
    await receive('connected')
    await receive('ready')
    mocks.status('synced')
    let saved!: () => void
    mocks.flush.mockImplementationOnce(() => new Promise<void>(resolve => { saved = resolve }))
    await receive('reload')
    const { type, payload } = mocks.post.mock.lastCall![0]
    expect(type).toBe('flush')
    await receive('flushed', { id: '过期确认' })
    expect(mocks.flush).not.toHaveBeenCalled()
    const edits = [['preferences', 'theme', 'sky']]
    await receive('changes', edits)
    await receive('flushed', payload)
    expect(mocks.enqueue).toHaveBeenCalledWith(edits)
    expect(mocks.flush).toHaveBeenCalledOnce()
    expect(wrapper.emitted('restart')).toBeUndefined()
    saved()
    await flushPromises()
    expect(wrapper.emitted('restart')).toHaveLength(1)
    wrapper.unmount()
  })

  it('内页报错、超时和未上传完成时都不重启，允许原地重试', async () => {
    const { wrapper, receive } = await start()
    await receive('connected')
    await receive('ready')
    mocks.status('synced')
    await receive('reload')
    await receive('flushed', { ...mocks.post.mock.lastCall![0].payload, error: '保存失败' })
    expect(window.alert).toHaveBeenCalledWith('保存失败')
    await receive('reload')
    await vi.advanceTimersByTimeAsync(15001)
    expect(window.alert).toHaveBeenCalledWith(expect.stringContaining('超时'))
    expect(mocks.flush).not.toHaveBeenCalled()
    await receive('reload')
    mocks.status('pending')
    await receive('flushed', mocks.post.mock.lastCall![0].payload)
    expect(mocks.flush).toHaveBeenCalledOnce()
    expect(wrapper.emitted('restart')).toBeUndefined()
    wrapper.unmount()
  })

  it('冲突备份完成后还有上传未确认时，提示等待并保留当前页面', async () => {
    const { wrapper, receive } = await start()
    await receive('connected')
    await receive('ready')
    mocks.status('conflict')
    await nextTick()
    vi.stubGlobal('URL', { createObjectURL: vi.fn(() => 'blob:local'), revokeObjectURL: vi.fn() })
    const download = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    mocks.backupPending.mockResolvedValueOnce({ rows: [] })
    mocks.discardPending.mockRejectedValueOnce(new Error('请等待同步完成'))
    await wrapper.get('.sync-alert button').trigger('click')
    await receive('flushed', mocks.post.mock.lastCall![0].payload)
    await flushPromises()
    expect(download).toHaveBeenCalledOnce()
    expect(mocks.discardPending).not.toHaveBeenCalled()
    await receive('flushed', mocks.post.mock.lastCall![0].payload)
    await flushPromises()
    expect(window.alert).toHaveBeenCalledWith('请等待同步完成')
    expect(wrapper.emitted('restart')).toBeUndefined()
    wrapper.unmount()
  })

  it('我的页面允许确认导入冲突备份，仅在恢复同步成功后重启', async () => {
    const { wrapper, receive } = await start()
    await receive('connected')
    await receive('ready')
    mocks.status('synced')
    await wrapper.findAll('.phone-navigation button')[3].trigger('click')
    expect(wrapper.get('.mine').text()).toContain('恢复本机冲突备份')
    const input = wrapper.get('input[type=file]')
    const file = { version: 'MirageAI-conflict-1', owner: 9, rows: [['preferences', 'theme', 'sky']] }
    Object.defineProperty(input.element, 'files', { value: [{ text: async () => JSON.stringify(file) }] })
    await input.trigger('change')
    await receive('flushed', mocks.post.mock.lastCall![0].payload)
    await flushPromises()
    expect(window.confirm).toHaveBeenCalledWith(expect.stringContaining('删除'))
    expect(mocks.restorePending).toHaveBeenCalledWith(file)
    expect(wrapper.emitted('restart')).toHaveLength(1)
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
