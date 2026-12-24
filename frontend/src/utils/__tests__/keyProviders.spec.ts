import { describe, expect, it } from 'vitest'
import {
  buildKeyProviderOptions,
  KEY_PROVIDER_ORDER,
  keyProviderLabel,
  normalizeGroupDisplayCategory,
  resolveKeyProvider,
} from '../keyProviders'

const t = (key: string) => key

describe('keyProviders', () => {
  it('defines canonical 6-provider order', () => {
    expect(KEY_PROVIDER_ORDER).toEqual(['anthropic', 'openai', 'cn', 'image', 'video', 'other'])
  })

  it('normalizes display categories safely', () => {
    expect(normalizeGroupDisplayCategory('image')).toBe('image')
    expect(normalizeGroupDisplayCategory(' VIDEO ')).toBe('video')
    expect(normalizeGroupDisplayCategory('')).toBe('')
    expect(normalizeGroupDisplayCategory('unknown')).toBe('')
    expect(normalizeGroupDisplayCategory(null)).toBe('')
  })

  it('prioritizes effective_display_category and display_category mutually exclusively over platform', () => {
    expect(resolveKeyProvider({ platform: 'openai', effective_display_category: 'video' })).toBe('video')
    expect(resolveKeyProvider({ platform: 'gemini', display_category: 'image' })).toBe('image')
    expect(resolveKeyProvider({ platform: 'deepseek', display_category: '', effective_display_category: 'image' })).toBe('image')
    expect(resolveKeyProvider({ platform: 'composite', display_category: 'video' })).toBe('video')
  })

  it('falls back to platform mapping when no media category is set', () => {
    expect(resolveKeyProvider({ platform: 'anthropic' })).toBe('anthropic')
    expect(resolveKeyProvider({ platform: 'openai' })).toBe('openai')
    expect(resolveKeyProvider({ platform: 'deepseek' })).toBe('cn')
    expect(resolveKeyProvider({ platform: 'kimi' })).toBe('cn')
    expect(resolveKeyProvider({ platform: 'zhipu' })).toBe('cn')
    expect(resolveKeyProvider({ platform: 'minimax' })).toBe('cn')
    expect(resolveKeyProvider({ platform: 'gemini' })).toBe('other')
    expect(resolveKeyProvider({ platform: 'grok' })).toBe('other')
    expect(resolveKeyProvider({ platform: 'composite' })).toBe('other')
  })

  it('builds localized provider options with lucide icons for image and video', () => {
    const options = buildKeyProviderOptions(t)
    expect(options.map((o) => o.value)).toEqual(KEY_PROVIDER_ORDER)
    expect(options.map((o) => o.label)).toEqual([
      'Anthropic',
      'OpenAI',
      'keys.providerCN',
      'keys.providerImage',
      'keys.providerVideo',
      'keys.providerOther',
    ])
    expect(keyProviderLabel('image', t)).toBe('keys.providerImage')
    expect(keyProviderLabel('video', t)).toBe('keys.providerVideo')
    expect(options.find((o) => o.value === 'image')?.lucideIcon).toBe('i-lucide-image')
    expect(options.find((o) => o.value === 'video')?.lucideIcon).toBe('i-lucide-video')
  })
})
