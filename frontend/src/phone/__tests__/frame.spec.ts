// @vitest-environment node
import { gunzipSync } from 'node:zlib'
import { beforeAll, describe, expect, it } from 'vitest'
import { phoneFrame } from '../../../phone/build.ts'

describe('小手机独立页面', () => {
  let html: string
  let css: string
  let compressed: Buffer

  beforeAll(async () => {
    const generate = phoneFrame().generateBundle
    if (typeof generate !== 'function') throw new Error('未注册小手机构建插件')
    await Reflect.apply(generate, {
      emitFile(asset: { fileName: string; source: string | Buffer }) {
        if (asset.fileName === 'phone.html') html = String(asset.source)
        if (asset.fileName === 'phone.html.gz') compressed = Buffer.from(asset.source)
      },
    }, [])
    css = html.slice(html.indexOf('<style>'), html.indexOf('</style>'))
  })

  it('静态和动态图标使用内嵌 SVG，保留收藏选中态和加载动画', () => {
    for (const name of ['calendar-day', 'chevron-right', 'play-circle', 'image', 'paper-plane', 'spinner', 'star', 'heart']) {
      expect(css.includes(`.fa-${name}{--phone-icon:`), name).toBe(true)
    }
    expect(css.includes('.fas.fa-star{--phone-icon:')).toBe(true)
    expect(css.includes('.fas.fa-heart{--phone-icon:')).toBe(true)
    expect(css.includes('data:image/svg+xml;base64,')).toBe(true)
    expect(css.includes('mask:var(--phone-icon)')).toBe(true)
    expect(css.includes('phone-spin')).toBe(true)
    expect(/webfonts\/|data:font\/woff|fontawesome-free/i.test(css)).toBe(false)
  })

  it('封面与贴纸直接随页面加载，压缩版与原文一致', () => {
    expect(/--sky-cover:\s*url\(["']?data:image\/jpeg;base64,/.test(css)).toBe(true)
    expect(css.includes('data:image/png;base64,')).toBe(true)
    expect(css.includes('../src/assets/phone/')).toBe(false)
    expect(gunzipSync(compressed).toString() === html).toBe(true)
  })

  it('构建产物移除 backdrop-filter 模糊层以避免沙箱 iframe 渲染崩溃', () => {
    expect(/backdrop-filter\s*:\s*blur\(/i.test(css)).toBe(false)
  })
})
