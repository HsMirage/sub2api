import type { GroupPlatform } from '@/types'

export type GroupDisplayCategory = '' | 'image' | 'video'

export type KeyProvider = 'anthropic' | 'openai' | 'cn' | 'image' | 'video' | 'other'

export const KEY_PROVIDER_ORDER: readonly KeyProvider[] = [
  'anthropic',
  'openai',
  'cn',
  'image',
  'video',
  'other',
]

export interface KeyProviderOption {
  value: KeyProvider
  label: string
  icons?: GroupPlatform[]
  lucideIcon?: string
  iconBadgeClass?: string
}

export interface KeyProviderGroupLike {
  platform?: string | null
  display_category?: string | null
  effective_display_category?: string | null
}

export function normalizeGroupDisplayCategory(value?: string | null): GroupDisplayCategory {
  const normalized = (value ?? '').trim().toLowerCase()
  if (normalized === 'image' || normalized === 'video') {
    return normalized
  }
  return ''
}

export function resolveKeyProvider(group: KeyProviderGroupLike): KeyProvider {
  const category =
    normalizeGroupDisplayCategory(group.effective_display_category) ||
    normalizeGroupDisplayCategory(group.display_category)
  if (category === 'image') return 'image'
  if (category === 'video') return 'video'

  switch ((group.platform ?? '').trim().toLowerCase()) {
    case 'anthropic':
      return 'anthropic'
    case 'openai':
      return 'openai'
    case 'kimi':
    case 'zhipu':
    case 'deepseek':
    case 'minimax':
      return 'cn'
    default:
      return 'other'
  }
}

export function isKeyProvider(value: string): value is KeyProvider {
  return (KEY_PROVIDER_ORDER as readonly string[]).includes(value)
}

export function keyProviderLabel(provider: KeyProvider, t: (key: string) => string): string {
  switch (provider) {
    case 'anthropic':
      return 'Anthropic'
    case 'openai':
      return 'OpenAI'
    case 'cn':
      return t('keys.providerCN')
    case 'image':
      return t('keys.providerImage')
    case 'video':
      return t('keys.providerVideo')
    case 'other':
      return t('keys.providerOther')
  }
}

export function buildKeyProviderOptions(t: (key: string) => string): KeyProviderOption[] {
  return [
    { value: 'anthropic', label: keyProviderLabel('anthropic', t), icons: ['anthropic'] },
    { value: 'openai', label: keyProviderLabel('openai', t), icons: ['openai'] },
    { value: 'cn', label: keyProviderLabel('cn', t), icons: ['deepseek', 'kimi'] },
    {
      value: 'image',
      label: keyProviderLabel('image', t),
      lucideIcon: 'i-lucide-image',
      iconBadgeClass: 'bg-violet-100 text-violet-700 dark:bg-violet-900/40 dark:text-violet-300',
    },
    {
      value: 'video',
      label: keyProviderLabel('video', t),
      lucideIcon: 'i-lucide-video',
      iconBadgeClass: 'bg-sky-100 text-sky-700 dark:bg-sky-900/40 dark:text-sky-300',
    },
    { value: 'other', label: keyProviderLabel('other', t), icons: ['gemini', 'grok'] },
  ]
}
