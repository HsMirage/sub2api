import { afterEach, describe, expect, it, vi } from 'vitest'
import { attachPhoto, exportPhotos } from '../../../phone/history.js'

const src = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=='
const saved = { type: 'mirage_photo', photoRef: 'abc', photoCaption: '青空', photoBytes: src.length }

function render(read: (name: string) => Promise<string>) {
  let show: (entries: {isIntersecting: boolean}[]) => void = () => {}
  const disconnect = vi.fn()
  vi.stubGlobal('IntersectionObserver', class {
    constructor(callback: typeof show) { show = callback }
    observe = vi.fn()
    disconnect = disconnect
  })
  const bubble = document.createElement('div')
  document.body.appendChild(bubble)
  attachPhoto(bubble, saved, read)
  return { bubble, disconnect, visible: (value: boolean) => show([{ isIntersecting: value }]) }
}
afterEach(() => {
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})

describe('历史图片', () => {
  it('仅在可见时读取，重复回调不会重复下载', async () => {
    const read = vi.fn().mockResolvedValue(src)
    const { bubble, visible } = render(read)
    visible(false)
    expect(read).not.toHaveBeenCalled()
    visible(true)
    visible(true)
    await vi.waitFor(() => expect(bubble.querySelector('img')?.src).toBe(src))
    expect(read).toHaveBeenCalledOnce()
    expect(read).toHaveBeenCalledWith(saved.photoRef)
    expect(bubble.querySelector('img')?.alt).toBe('青空')
  })
  it('已离开会话时释放观察器，不请求图片', () => {
    const read = vi.fn()
    const { bubble, visible, disconnect } = render(read)
    bubble.remove()
    visible(true)
    expect(read).not.toHaveBeenCalled()
    expect(disconnect).toHaveBeenCalledOnce()
  })
  it('读取失败可点击重试，拒绝外部地址', async () => {
    const read = vi.fn().mockResolvedValueOnce('https://example.invalid/asset').mockResolvedValue(src)
    const { bubble, visible } = render(read)
    visible(true)
    await vi.waitFor(() => expect(bubble.textContent).toContain('重试'))
    expect(bubble.querySelector('img')).toBeNull()
    bubble.querySelector('button')?.click()
    await vi.waitFor(() => expect(bubble.querySelector('img')?.src).toBe(src))
    expect(read).toHaveBeenCalledTimes(2)
  })
  it('完整备份包含图片原文，省去设备内部引用，读取出错时不生成残缺备份', async () => {
    const read = vi.fn().mockResolvedValueOnce(src).mockRejectedValueOnce(new Error('断网'))
    const rows = [{ messageData: { ...saved } }, { messageData: { content: '晚安' } }]
    await expect(exportPhotos(rows, read)).resolves.toEqual([
      { messageData: { type: saved.type, photoCaption: saved.photoCaption, photoData: src } },
      { messageData: { content: '晚安' } },
    ])
    await expect(exportPhotos([{ messageData: { ...saved } }], read)).rejects.toThrow('断网')
  })
})
