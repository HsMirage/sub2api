import { describe, expect, it, vi } from 'vitest'
import type { ModelDefaultPricing } from '@/api/admin/channels'
import {
  applyModelDefaultPricingToEntry,
  canHydrateGroupPricingEntry,
  collectConfiguredPricingModelSet,
  createGroupPricingEntry,
  createGroupPricingHydrationSnapshot,
  fetchGroupPricingModelCandidates,
  hasConfiguredGroupEntryPrices,
  hydrateDefaultPricingForEntries,
  mergeGroupPricingModelCandidates,
} from '../groupModelPricing'

describe('groupModelPricing helpers', () => {
  it('merges candidate lists while filtering wildcards and deduplicating case-insensitively', () => {
    const merged = mergeGroupPricingModelCandidates([
      ['  gpt-5.4 ', 'gpt-5*', 'claude-sonnet-4'],
      ['GPT-5.4', 'custom-relay-model', 'gemini-*', ''],
      ['claude-sonnet-4', 'gpt-4o', 'custom-relay-model'],
    ])

    expect(merged).toEqual(['gpt-5.4', 'claude-sonnet-4', 'custom-relay-model', 'gpt-4o'])
  })

  it('collects configured pricing models case-insensitively', () => {
    const configured = collectConfiguredPricingModelSet([
      createGroupPricingEntry(['GPT-5.4', '  claude-opus-4  ']),
      createGroupPricingEntry([]),
    ])

    expect(configured.has('gpt-5.4')).toBe(true)
    expect(configured.has('claude-opus-4')).toBe(true)
    expect(configured.size).toBe(2)
  })

  it('applies USD and domestic CNY default pricing to a group entry', () => {
    const usdEntry = applyModelDefaultPricingToEntry(createGroupPricingEntry(['gpt-5.4']), {
      found: true,
      input_price: 2.5e-6,
      output_price: 15e-6,
      cache_read_price: 0.25e-6,
    })
    expect(usdEntry.pricing_currency).toBe('USD')
    expect(usdEntry.input_price).toBe(2.5)
    expect(usdEntry.output_price).toBe(15)
    expect(usdEntry.cache_read_price).toBe(0.25)

    const cnyEntry = applyModelDefaultPricingToEntry(createGroupPricingEntry(['deepseek-chat']), {
      found: true,
      is_domestic: true,
      billing_mode: 'token',
      cny_pricing: {
        input_price: 2e-6,
        output_price: 8e-6,
        intervals: [{ min_tokens: 0, max_tokens: 128000, input_price: 2e-6 }],
      },
    })
    expect(cnyEntry.pricing_currency).toBe('CNY')
    expect(cnyEntry.input_price).toBe(2)
    expect(cnyEntry.output_price).toBe(8)
    // Group token entries hide token intervals, so intervals stay empty in token mode.
    expect(cnyEntry.intervals).toEqual([])
  })

  it('detects whether a group entry already has configured prices', () => {
    const empty = createGroupPricingEntry(['gpt-5.4'])
    expect(hasConfiguredGroupEntryPrices(empty)).toBe(false)
    expect(hasConfiguredGroupEntryPrices({ ...empty, input_price: '' })).toBe(false)
    expect(hasConfiguredGroupEntryPrices({ ...empty, input_price: 0 })).toBe(true)
    expect(hasConfiguredGroupEntryPrices({ ...empty, per_request_price: 0.05 })).toBe(true)
  })

  it('fetches models only from specified groupIds and tolerates partial multi-group failure', async () => {
    const fetchGroupAccountModels = vi.fn().mockImplementation(async (id: number) => {
      if (id === 10) {
        throw new Error('group 10 failed')
      }
      return ['deepseek-custom', 'deepseek-chat', 'deepseek-*', 'DEEPSEEK-CHAT']
    })

    const models = await fetchGroupPricingModelCandidates({
      groupIds: [10, 12, 12, 0, -1],
      platform: 'deepseek',
      isSimpleMode: false,
      fetchGroupAccountModels,
    })

    expect(fetchGroupAccountModels).toHaveBeenCalledTimes(2)
    expect(fetchGroupAccountModels).toHaveBeenCalledWith(10, 'deepseek')
    expect(fetchGroupAccountModels).toHaveBeenCalledWith(12, 'deepseek')
    expect(models).toEqual(['deepseek-custom', 'deepseek-chat'])
  })

  it('returns empty list without calling fetcher when groupIds is empty or in simple mode', async () => {
    const fetchGroupAccountModels = vi.fn().mockResolvedValue(['gpt-5.4'])

    await expect(
      fetchGroupPricingModelCandidates({
        groupIds: [],
        platform: 'openai',
        isSimpleMode: false,
        fetchGroupAccountModels,
      }),
    ).resolves.toEqual([])

    await expect(
      fetchGroupPricingModelCandidates({
        groupIds: [3],
        platform: 'openai',
        isSimpleMode: true,
        fetchGroupAccountModels,
      }),
    ).resolves.toEqual([])

    expect(fetchGroupAccountModels).not.toHaveBeenCalled()
  })

  it('throws when all group account model fetches fail', async () => {
    const err = new Error('network down')
    await expect(
      fetchGroupPricingModelCandidates({
        groupIds: [1, 2],
        platform: 'openai',
        isSimpleMode: false,
        fetchGroupAccountModels: vi.fn().mockRejectedValue(err),
      }),
    ).rejects.toThrow('network down')
  })

  it('rejects stale hydration when models, billing_mode, pricing_currency, or prices changed', () => {
    const entry = createGroupPricingEntry(['gpt-4o'])
    const snapshot = createGroupPricingHydrationSnapshot(entry)

    expect(canHydrateGroupPricingEntry(entry, snapshot)).toBe(true)
    expect(canHydrateGroupPricingEntry({ ...entry, models: ['gpt-4.1-mini'] }, snapshot)).toBe(false)
    expect(canHydrateGroupPricingEntry({ ...entry, billing_mode: 'per_request' }, snapshot)).toBe(false)
    expect(canHydrateGroupPricingEntry({ ...entry, pricing_currency: 'CNY' }, snapshot)).toBe(false)
    expect(canHydrateGroupPricingEntry({ ...entry, input_price: 1 }, snapshot)).toBe(false)
  })

  it('hydrates default pricing with cancellation guard', async () => {
    const e1 = createGroupPricingEntry(['gpt-5.4'])
    const e2 = createGroupPricingEntry(['gpt-4o'])
    let cancelled = false
    const hydrated: Array<[string, ModelDefaultPricing]> = []

    const fetchDefaultPricing = vi.fn(async (model: string): Promise<ModelDefaultPricing> => {
      if (model === 'gpt-5.4') {
        cancelled = true
      }
      return { found: true, input_price: 2e-6, output_price: 8e-6 }
    })

    await hydrateDefaultPricingForEntries([e1, e2], {
      concurrency: 1,
      fetchDefaultPricing,
      isCancelled: () => cancelled,
      onEntryHydrated: (uid, result) => hydrated.push([uid, result]),
    })

    expect(fetchDefaultPricing).toHaveBeenCalledTimes(1)
    expect(hydrated).toEqual([])
  })
})
