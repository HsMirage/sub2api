import { describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import type { OpenAIEndpointCapability, OpenAIResponsesMode } from '@/types'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key })
  }
})
import {
  OPENAI_ENDPOINT_CAPABILITIES,
  isDefaultOpenAIEndpointCapabilities,
  isOpenAIEndpointCapability,
  normalizeOpenAIEndpointCapabilities,
  useOpenAIEndpointCapabilities
} from '../useAccountFormPayload'

describe('OpenAI endpoint capabilities helpers', () => {
  it('recognizes all supported capabilities including seedance and minimax_h3', () => {
    expect(OPENAI_ENDPOINT_CAPABILITIES).toEqual([
      'chat_completions',
      'embeddings',
      'seedance',
      'minimax_h3'
    ])
    for (const cap of OPENAI_ENDPOINT_CAPABILITIES) {
      expect(isOpenAIEndpointCapability(cap)).toBe(true)
    }
    expect(isOpenAIEndpointCapability('unknown')).toBe(false)
    expect(isOpenAIEndpointCapability(null)).toBe(false)
  })

  it('normalizes in canonical order and falls back to default pair when empty', () => {
    expect(normalizeOpenAIEndpointCapabilities(['minimax_h3', 'seedance'])).toEqual([
      'seedance',
      'minimax_h3'
    ])
    expect(
      normalizeOpenAIEndpointCapabilities(['minimax_h3', 'embeddings', 'chat_completions'])
    ).toEqual(['chat_completions', 'embeddings', 'minimax_h3'])
    expect(normalizeOpenAIEndpointCapabilities([])).toEqual(['chat_completions', 'embeddings'])
  })

  it('identifies only the exact default pair as default', () => {
    expect(isDefaultOpenAIEndpointCapabilities(['chat_completions', 'embeddings'])).toBe(true)
    expect(isDefaultOpenAIEndpointCapabilities(['embeddings', 'chat_completions'])).toBe(true)
    expect(isDefaultOpenAIEndpointCapabilities(['seedance', 'minimax_h3'])).toBe(false)
    expect(isDefaultOpenAIEndpointCapabilities(['chat_completions', 'seedance'])).toBe(false)
    expect(
      isDefaultOpenAIEndpointCapabilities([
        'chat_completions',
        'embeddings',
        'seedance',
        'minimax_h3'
      ])
    ).toBe(false)
  })

  it('preserves non-default two-item capability pairs when applying to credentials', () => {
    const mode = ref<OpenAIResponsesMode>('auto')
    const caps = ref<OpenAIEndpointCapability[]>(['seedance', 'minimax_h3'])
    const { openAIEndpointCapabilityOptions, applyOpenAIEndpointCapabilities } =
      useOpenAIEndpointCapabilities(mode, caps)

    expect(openAIEndpointCapabilityOptions.value.map((o) => o.value)).toEqual([
      'chat_completions',
      'embeddings',
      'seedance',
      'minimax_h3'
    ])

    const creds: Record<string, unknown> = {}
    applyOpenAIEndpointCapabilities(creds)
    expect(creds.openai_capabilities).toEqual(['seedance', 'minimax_h3'])

    caps.value = ['chat_completions', 'seedance']
    applyOpenAIEndpointCapabilities(creds)
    expect(creds.openai_capabilities).toEqual(['chat_completions', 'seedance'])

    caps.value = ['chat_completions', 'embeddings']
    applyOpenAIEndpointCapabilities(creds)
    expect(creds).not.toHaveProperty('openai_capabilities')
  })
})
