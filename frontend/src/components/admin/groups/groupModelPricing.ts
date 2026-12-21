import { adminAPI } from '@/api/admin'
import channelsAPI, {
  type BillingMode,
  type ModelDefaultPricing,
  type PricingCurrency,
} from '@/api/admin/channels'
import {
  apiIntervalsToForm,
  apiVideoPricingToForm,
  createDefaultTimePricingForm,
  createDefaultVideoPricingForm,
  formVideoPricingToAPI,
  perTokenToMTok,
  type PricingFormEntry,
} from '@/components/admin/channel/types'
import type { GroupPlatform } from '@/types'

const PRICING_CATALOG_PLATFORMS = new Set<string>([
  'anthropic',
  'openai',
  'gemini',
  'antigravity',
  'grok',
  'kimi',
  'zhipu',
  'deepseek',
  'minimax',
  'typesafe',
])

let groupPricingUidSeq = 0

export function nextGroupPricingUid(): string {
  groupPricingUidSeq += 1
  return `group-pricing-${groupPricingUidSeq}`
}

export function createGroupPricingEntry(models: string[] = []): PricingFormEntry {
  return {
    _uid: nextGroupPricingUid(),
    models: [...models],
    billing_mode: 'token',
    pricing_currency: 'USD',
    cny_exchange_rate: null,
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: createDefaultTimePricingForm(),
    video_pricing: createDefaultVideoPricingForm(),
  }
}

export function supportsPricingCatalogSync(platform: string): boolean {
  return PRICING_CATALOG_PLATFORMS.has(platform.trim().toLowerCase())
}

export function mergeGroupPricingModelCandidates(sources: {
  groupCandidates?: string[]
  allowlistModels?: string[]
  catalogModels?: string[]
}): string[] {
  const seen = new Set<string>()
  const merged: string[] = []
  const orderedLists = [
    sources.groupCandidates ?? [],
    sources.allowlistModels ?? [],
    sources.catalogModels ?? [],
  ]

  for (const list of orderedLists) {
    for (const raw of list) {
      const model = raw.trim()
      if (!model || model.includes('*')) continue
      const key = model.toLowerCase()
      if (seen.has(key)) continue
      seen.add(key)
      merged.push(model)
    }
  }

  return merged
}

export function collectConfiguredPricingModelSet(entries: PricingFormEntry[]): Set<string> {
  const configured = new Set<string>()
  for (const entry of entries) {
    for (const raw of entry.models || []) {
      const key = raw.trim().toLowerCase()
      if (key) {
        configured.add(key)
      }
    }
  }
  return configured
}

function isFilledValue(value: number | string | null | undefined): boolean {
  return value !== null && value !== undefined && String(value).trim() !== ''
}

export function hasConfiguredGroupEntryPrices(entry: PricingFormEntry): boolean {
  return (
    isFilledValue(entry.input_price) ||
    isFilledValue(entry.output_price) ||
    isFilledValue(entry.cache_write_price) ||
    isFilledValue(entry.cache_write_1h_price) ||
    isFilledValue(entry.cache_write_12h_price) ||
    isFilledValue(entry.cache_read_price) ||
    isFilledValue(entry.image_input_price) ||
    isFilledValue(entry.image_output_price) ||
    isFilledValue(entry.per_request_price) ||
    (entry.intervals?.length ?? 0) > 0 ||
    formVideoPricingToAPI(entry.billing_mode, entry.video_pricing) !== null
  )
}

export interface GroupPricingHydrationSnapshot {
  models: string[]
  billing_mode: BillingMode
  pricing_currency: PricingCurrency
}

export function createGroupPricingHydrationSnapshot(
  entry: PricingFormEntry,
): GroupPricingHydrationSnapshot {
  return {
    models: [...entry.models],
    billing_mode: entry.billing_mode,
    pricing_currency: entry.pricing_currency === 'CNY' ? 'CNY' : 'USD',
  }
}

export function canHydrateGroupPricingEntry(
  current: PricingFormEntry,
  snapshot: GroupPricingHydrationSnapshot,
): boolean {
  if (hasConfiguredGroupEntryPrices(current)) return false
  if (current.billing_mode !== snapshot.billing_mode) return false
  const currentCurrency: PricingCurrency = current.pricing_currency === 'CNY' ? 'CNY' : 'USD'
  if (currentCurrency !== snapshot.pricing_currency) return false
  if (current.models.length !== snapshot.models.length) return false
  return current.models.every((model, index) => model === snapshot.models[index])
}

export function applyModelDefaultPricingToEntry(
  entry: PricingFormEntry,
  result: ModelDefaultPricing,
): PricingFormEntry {
  if (!result.found) {
    return entry
  }

  if (result.is_domestic && result.cny_pricing) {
    const cny = result.cny_pricing
    const nextMode = result.billing_mode || entry.billing_mode
    const nextIntervals =
      nextMode === 'token'
        ? []
        : cny.intervals?.length
          ? apiIntervalsToForm(cny.intervals)
          : entry.intervals
    return {
      ...entry,
      billing_mode: nextMode,
      pricing_currency: 'CNY',
      input_price: perTokenToMTok(cny.input_price ?? null),
      output_price: perTokenToMTok(cny.output_price ?? null),
      cache_write_price: perTokenToMTok(cny.cache_write_price ?? null),
      cache_read_price: perTokenToMTok(cny.cache_read_price ?? null),
      image_input_price: perTokenToMTok(cny.image_input_price ?? null),
      image_output_price: perTokenToMTok(cny.image_output_price ?? null),
      per_request_price: cny.per_request_price ?? null,
      intervals: nextIntervals,
      video_pricing:
        nextMode === 'video' ? apiVideoPricingToForm(cny.video_pricing) : entry.video_pricing,
    }
  }

  return {
    ...entry,
    pricing_currency: 'USD',
    cny_exchange_rate: null,
    input_price: perTokenToMTok(result.input_price ?? null),
    output_price: perTokenToMTok(result.output_price ?? null),
    cache_write_price: perTokenToMTok(result.cache_write_price ?? null),
    cache_write_1h_price: perTokenToMTok(result.cache_write_1h_price ?? null),
    cache_write_12h_price: perTokenToMTok(result.cache_write_12h_price ?? null),
    cache_read_price: perTokenToMTok(result.cache_read_price ?? null),
    image_input_price: perTokenToMTok(result.image_input_price ?? null),
    image_output_price: perTokenToMTok(result.image_output_price ?? null),
    max_reasoning_effort_multiplier: result.max_reasoning_effort_multiplier ?? null,
  }
}

export interface FetchGroupPricingModelCandidatesParams {
  groupId: number
  platform: GroupPlatform
  isSimpleMode: boolean
  allowlistModels?: string[]
  fetchGroupCandidates?: (id: number, platform: GroupPlatform) => Promise<string[]>
  fetchCatalogModels?: (platform: string) => Promise<{ models: string[] }>
}

export async function fetchGroupPricingModelCandidates(
  params: FetchGroupPricingModelCandidatesParams,
): Promise<string[]> {
  const fetchGroupCandidates =
    params.fetchGroupCandidates ?? adminAPI.groups.getModelAllowlistCandidates
  const fetchCatalogModels =
    params.fetchCatalogModels ??
    adminAPI.channels?.syncPricingModels ??
    channelsAPI.syncPricingModels

  type RemoteSource = 'group' | 'catalog'
  const tasks: Array<{ source: RemoteSource; promise: Promise<string[]> }> = []

  if (!params.isSimpleMode && typeof fetchGroupCandidates === 'function') {
    tasks.push({
      source: 'group',
      promise: fetchGroupCandidates(params.groupId, params.platform),
    })
  }
  if (supportsPricingCatalogSync(params.platform) && typeof fetchCatalogModels === 'function') {
    tasks.push({
      source: 'catalog',
      promise: fetchCatalogModels(params.platform).then((res) => res?.models ?? []),
    })
  }

  const settled = await Promise.allSettled(tasks.map((task) => task.promise))

  let groupCandidates: string[] = []
  let catalogModels: string[] = []
  let succeededCount = 0
  let firstError: unknown = null

  settled.forEach((outcome, index) => {
    const source = tasks[index].source
    if (outcome.status === 'fulfilled') {
      succeededCount += 1
      if (source === 'group') {
        groupCandidates = outcome.value ?? []
      } else {
        catalogModels = outcome.value ?? []
      }
    } else if (firstError === null) {
      firstError = outcome.reason
    }
  })

  const merged = mergeGroupPricingModelCandidates({
    groupCandidates,
    allowlistModels: params.allowlistModels,
    catalogModels,
  })

  if (tasks.length > 0 && succeededCount === 0 && merged.length === 0) {
    throw firstError
  }

  return merged
}

export interface HydrateDefaultPricingOptions {
  fetchDefaultPricing?: (model: string) => Promise<ModelDefaultPricing>
  concurrency?: number
  isCancelled?: () => boolean
  onEntryHydrated: (uid: string, result: ModelDefaultPricing) => void
}

export async function hydrateDefaultPricingForEntries(
  entries: PricingFormEntry[],
  options: HydrateDefaultPricingOptions,
): Promise<void> {
  const targets = entries.filter(
    (entry): entry is PricingFormEntry & { _uid: string } =>
      Boolean(entry._uid) && entry.models.length > 0,
  )
  if (targets.length === 0) return

  const fetchDefaultPricing =
    options.fetchDefaultPricing ??
    adminAPI.channels?.getModelDefaultPricing ??
    channelsAPI.getModelDefaultPricing
  if (typeof fetchDefaultPricing !== 'function') return

  const concurrency = Math.max(1, options.concurrency ?? 6)
  let cursor = 0

  const worker = async () => {
    while (cursor < targets.length) {
      if (options.isCancelled?.()) return
      const target = targets[cursor]
      cursor += 1
      try {
        const result = await fetchDefaultPricing(target.models[0])
        if (options.isCancelled?.()) return
        if (result?.found) {
          options.onEntryHydrated(target._uid, result)
        }
      } catch {
        // 默认价格查询失败不影响已导入的模型条目
      }
    }
  }

  const workerCount = Math.min(concurrency, targets.length)
  await Promise.all(Array.from({ length: workerCount }, () => worker()))
}
