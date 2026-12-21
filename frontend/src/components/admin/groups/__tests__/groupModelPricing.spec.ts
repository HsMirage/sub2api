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
  supportsPricingCatalogSync,
} from '../groupModelPricing'

describe('groupModelPricing helpers', () => {
  it('merges candidates in priority order while filtering wildcards and deduplicating case-insensitively', () => {
    const merged = mergeGroupPricingModelCandidates({
      groupCandidates: ['  gpt-5.4 ', 'gpt-5*', 'claude-sonnet-4'],
      allowlistModels: ['GPT-5.4', 'custom-relay-model', 'gemini-*', ''],
      catalogModels: ['claude-sonnet-4', 'gpt-4o', 'custom-relay-model'],
    })

    expect(merged).toEqual(['gpt-5.4', 'claude-sonnet-4', 'custom-relay-model', 'gpt-4o'])
  })

  it('identifies platforms supported by pricing catalog sync', () => {
    expect(supportsPricingCatalogSync('openai')).toBe(true)
    expect(supportsPricingCatalogSync('deepseek')).toBe(true)
    expect(supportsPricingCatalogSync('composite')).toBe(false)
    expect(supportsPricingCatalogSync('cline')).toBe(false)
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

  it('merges group candidates and catalog models and tolerates partial source failure', async () => {
    const fetchGroupCandidates = vi.fn().mockRejectedValue(new Error('allowlist unavailable'))
    const fetchCatalogModels = vi.fn().mockResolvedValue({ models: ['deepseek-chat', 'deepseek-reasoner'] })

    const models = await fetchGroupPricingModelCandidates({
      groupId: 9,
      platform: 'deepseek',
      isSimpleMode: false,
      allowlistModels: ['deepseek-custom'],
      fetchGroupCandidates,
      fetchCatalogModels,
    })

    expect(fetchGroupCandidates).toHaveBeenCalledWith(9, 'deepseek')
    expect(fetchCatalogModels).toHaveBeenCalledWith('deepseek')
    expect(models).toEqual(['deepseek-custom', 'deepseek-chat', 'deepseek-reasoner'])
  })

  it('skips catalog sync for composite groups and skips group candidates in simple mode', async () => {
    const fetchGroupCandidates = vi.fn().mockResolvedValue(['gpt-5.4', 'claude-opus-4'])
    const fetchCatalogModels = vi.fn().mockResolvedValue({ models: ['should-not-run'] })

    const compositeModels = await fetchGroupPricingModelCandidates({
      groupId: 3,
      platform: 'composite',
      isSimpleMode: false,
      fetchGroupCandidates,
      fetchCatalogModels,
    })
    expect(compositeModels).toEqual(['gpt-5.4', 'claude-opus-4'])
    expect(fetchCatalogModels).not.toHaveBeenCalled()

    fetchGroupCandidates.mockClear()
    fetchCatalogModels.mockResolvedValue({ models: ['gpt-5.4'] })
    const simpleModels = await fetchGroupPricingModelCandidates({
      groupId: 3,
      platform: 'openai',
      isSimpleMode: true,
      fetchGroupCandidates,
      fetchCatalogModels,
    })
    expect(simpleModels).toEqual(['gpt-5.4'])
    expect(fetchGroupCandidates).not.toHaveBeenCalled()
  })

  it('throws when all remote sources fail and no local allowlist models exist', async () => {
    const err = new Error('network down')
    await expect(
      fetchGroupPricingModelCandidates({
        groupId: 1,
        platform: 'openai',
        isSimpleMode: false,
        allowlistModels: [],
        fetchGroupCandidates: vi.fn().mockRejectedValue(err),
        fetchCatalogModels: vi.fn().mockRejectedValue(new Error('catalog down')),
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
