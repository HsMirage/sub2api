import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { gzipSync } from 'node:zlib'
import { icons as lucide } from '@iconify-json/lucide'
import { build, transform } from 'esbuild'
import type { Plugin } from 'vite'

const root = resolve(process.cwd(), 'phone')
const read = (name: string) => readFileSync(resolve(root, name), 'utf8')
const image = (file: string, type: string) =>
  `data:image/${type};base64,${readFileSync(resolve(root, '../src/assets/phone', file)).toString('base64')}`
const policy = "sandbox allow-scripts allow-downloads allow-modals; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

// Page scripts use the class names as selectors and change them at runtime.
// Only embed glyphs used by the handset. Lucide's own aliases cover the rest.
const glyphs: Record<string, string> = {
  'apple-alt': 'apple', 'arrows-alt': 'move', 'arrows-alt-h': 'move-horizontal', at: 'at-sign',
  bars: 'menu', 'book-reader': 'book-open-text', 'calendar-day': 'calendar-days',
  'check-double': 'check-check', 'chess-board': 'grid-3x3', 'cloud-upload-alt': 'cloud-upload',
  cogs: 'settings-2', comment: 'message-circle', 'comment-dots': 'message-circle-more',
  comments: 'messages-square', 'compact-disc': 'disc', 'compress-alt': 'minimize-2',
  'compress-arrows-alt': 'minimize', desktop: 'monitor', 'ellipsis-h': 'ellipsis',
  'ellipsis-v': 'ellipsis-vertical', envelope: 'mail', 'exchange-alt': 'arrow-right-left',
  'exclamation-triangle': 'triangle-alert', 'expand-alt': 'maximize-2', 'external-link-alt': 'external-link',
  'feather-alt': 'feather', 'file-export': 'file-output', fire: 'flame', font: 'type',
  'globe-americas': 'earth', 'globe-asia': 'earth', 'hand-paper': 'hand', heartbeat: 'heart-pulse',
  'info-circle': 'info', 'layer-group': 'layers', 'life-ring': 'life-buoy', 'list-ol': 'list-ordered', magic: 'wand-sparkles',
  'map-marked-alt': 'map', 'map-marker-alt': 'map-pin', microphone: 'mic', 'microphone-slash': 'mic-off',
  'mobile-alt': 'smartphone', 'money-bill-wave': 'banknote', 'paint-brush': 'brush',
  'paper-plane': 'send', 'pencil-alt': 'pencil', pills: 'pill', 'question-circle': 'circle-question-mark',
  'quote-left': 'quote', random: 'shuffle', 'redo-alt': 'redo-2', robot: 'bot',
  'share-square': 'square-arrow-out-up-right', sort: 'arrow-up-down', spinner: 'loader-circle',
  'step-backward': 'skip-back', 'step-forward': 'skip-forward', stop: 'square', 'sync-alt': 'refresh-cw',
  thumbtack: 'pin', times: 'x', 'times-circle': 'circle-x', 'trash-alt': 'trash', tshirt: 'shirt',
  'user-edit': 'user-round-pen', 'user-friends': 'users-round', 'user-secret': 'venetian-mask',
  'user-slash': 'user-round-x', 'user-tie': 'user-round-cog', 'video-slash': 'video-off',
  'volume-mute': 'volume-x', 'volume-up': 'volume-2', 'vote-yea': 'vote', weibo: 'radio',
  'window-maximize': 'panels-top-left', 'window-minimize': 'minus', 'yen-sign': 'japanese-yen',
}

function iconCSS(source: string) {
  // Computed suffixes in photo previews, group headings and getMemoryTypeIcon.
  const names = new Set(['play-circle', 'image', 'chevron-right', 'chevron-down', 'star', 'calendar-day', 'book', 'clock', 'circle'])
  for (const match of Array.from(source.matchAll(/\bfa-([a-z0-9]+(?:-[a-z0-9]+)*)(?![\w-])/g))) {
    if (match[1] !== 'spin' && match[1] !== 'pulse') names.add(match[1])
  }
  const rules = [`
    i:where(.fa,.fas,.far,.fab) { display: inline-block; font-style: normal; line-height: 1 }
    i[class*="fa-"]::before {
      content: ""; display: inline-block; width: 1em; height: 1em; vertical-align: -.125em;
      background-color: currentColor;
      -webkit-mask: var(--phone-icon) center / contain no-repeat;
      mask: var(--phone-icon) center / contain no-repeat;
    }
    @media (prefers-reduced-motion: no-preference) {
      .fa-spin::before { animation: phone-spin 1s linear infinite }
      .fa-pulse::before { animation: phone-pulse 1s ease-in-out infinite alternate }
    }
    @keyframes phone-spin { to { transform: rotate(1turn) } }
    @keyframes phone-pulse { to { opacity: .4 } }
  `]
  for (const name of Array.from(names).sort()) {
    const key = glyphs[name] ?? lucide.aliases?.[name]?.parent ?? name
    const icon = lucide.icons[key]
    if (!icon) throw new Error(`幻境空间缺少图标映射 fa-${name}`)
    const mask = (body: string) => {
      const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${lucide.width} ${lucide.height}">${body}</svg>`
      return `url("data:image/svg+xml;base64,${Buffer.from(svg).toString('base64')}")`
    }
    rules.push(`.fa-${name} { --phone-icon: ${mask(icon.body)} }`)
    if (['heart', 'star', 'stop'].includes(name)) {
      rules.push(`.fas.fa-${name} { --phone-icon: ${mask(icon.body.replace(/fill="none"/g, 'fill="currentColor"'))} }`)
    }
  }
  return rules.join('\n')
}

// Keep it out of the main console bundle and retain globals for inline handlers.
async function renderPhone(): Promise<string> {
  const html = read('handset.html')
  const scripts = read('handset.js') + '\n' + read('navigation.js')
  const styles = iconCSS(html + '\n' + scripts)
  const bridge = await build({ entryPoints: [resolve(root, 'bridge.js')], bundle: true, write: false, format: 'iife', minify: true, target: 'es2022' })
  const app = await transform(scripts, { loader: 'js', minifyWhitespace: true, minifyIdentifiers: true, target: 'es2022', charset: 'utf8' })
  const stickers = read('stickers.css').replace('../src/assets/phone/friends.png', image('friends.png', 'png'))
  const sky = `:root { --sky-cover: url("${image('sky.jpg', 'jpeg')}") }`
  // Legacy themes.css defines 220+ backdrop-filter blur layers that trigger GPU compositing
  // instability (STATUS_ACCESS_VIOLATION) inside sandboxed cross-process iframes on Chromium.
  const sanitizedThemes = read('themes.css').replace(/(?:-webkit-)?backdrop-filter\s*:[^;{}]+;?/gi, '')
  const css = await transform([styles, sky, sanitizedThemes, stickers, read('screen.css'), read('pages.css'), read('controls.css')].join('\n'), { loader: 'css', minify: true, charset: 'utf8' })
  return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover"><title>幻境空间 · 幻境 MirageAI</title><style>${css.code}</style></head><body>${html}<script id="application" type="text/plain">${app.code.replace(/<\/script/gi, '<\\/script')}</script><script>${bridge.outputFiles[0].text}</script></body></html>`
}

export function phoneFrame(): Plugin {
  return {
    name: 'mirage-phone',
    configureServer(server) {
      server.middlewares.use('/phone.html', async (_, res, next) => {
        try {
          res.setHeader('Content-Type', 'text/html; charset=utf-8')
          res.setHeader('Content-Security-Policy', policy)
          res.end(await renderPhone())
        } catch (err) { next(err) }
      })
    },
    async generateBundle() {
      const source = await renderPhone()
      this.emitFile({ type: 'asset', fileName: 'phone.html', source })
      this.emitFile({ type: 'asset', fileName: 'phone.html.gz', source: gzipSync(source) })
    },
  }
}
