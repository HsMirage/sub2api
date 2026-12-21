import { defineComponent, h, ref, type PropType } from 'vue'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AdminGroup } from '@/types'
import GroupsView from '../GroupsView.vue'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  duplicate: vi.fn(),
  candidates: vi.fn(),
  syncPricingModels: vi.fn(),
  getModelDefaultPricing: vi.fn(),
  usage: vi.fn(),
  capacity: vi.fn(),
  live: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    groups: {
      list: mocks.list,
      create: mocks.create,
      update: mocks.update,
      duplicate: mocks.duplicate,
      getAll: vi.fn().mockResolvedValue([]),
      getModelAllowlistCandidates: mocks.candidates,
      getUsageSummary: mocks.usage,
      getCapacitySummary: mocks.capacity,
      getLiveCapability: mocks.live,
      delete: vi.fn(),
      updateSortOrder: vi.fn(),
    },
    accounts: { list: vi.fn().mockResolvedValue({ items: [] }), getById: vi.fn() },
    channels: {
      syncPricingModels: mocks.syncPricingModels,
      getModelDefaultPricing: mocks.getModelDefaultPricing,
    },
  },
}))

vi.mock('@/api/admin/channels', () => ({
  default: {
    syncPricingModels: mocks.syncPricingModels,
    getModelDefaultPricing: mocks.getModelDefaultPricing,
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: mocks.showError, showSuccess: mocks.showSuccess }),
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isSimpleMode: false }) }))
vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({ isCurrentStep: () => false, nextStep: vi.fn() }),
}))
vi.mock('vue-i18n', async () => ({
  ...(await vi.importActual<typeof import('vue-i18n')>('vue-i18n')),
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => (params ? `${key}${JSON.stringify(params)}` : key),
    locale: ref('zh'),
  }),
}))

enableAutoUnmount(afterEach)

function makeGroup(patch: Partial<AdminGroup> = {}): AdminGroup {
  return {
    id: 42,
    name: 'OpenAI Group',
    description: null,
    platform: 'openai',
    rate_multiplier: 1,
    is_exclusive: false,
    status: 'active',
    subscription_type: 'standard',
    daily_limit_usd: null,
    weekly_limit_usd: null,
    monthly_limit_usd: null,
    long_context_pricing_enabled: true,
    force_openai_fast: false,
    free_openai_fast: false,
    model_pricing: [
      {
        platform: 'openai',
        models: ['gpt-5.4'],
        billing_mode: 'token',
        input_price: 2.5e-6,
        output_price: 15e-6,
      },
    ],
    allow_image_generation: false,
    allow_batch_image_generation: false,
    image_rate_independent: false,
    image_rate_multiplier: 1,
    batch_image_discount_multiplier: 0.5,
    batch_image_hold_multiplier: 0.6,
    image_price_1k: null,
    image_price_2k: null,
    image_price_4k: null,
    video_rate_independent: false,
    video_rate_multiplier: 1,
    video_price_480p: null,
    video_price_720p: null,
    video_price_1080p: null,
    web_search_price_per_call: null,
    search_price_per_1k: null,
    grok_moderation_refusal_price: null,
    audio_realtime_price_per_min: null,
    audio_tts_price_per_million_chars: null,
    audio_stt_price_per_hour: null,
    peak_rate_enabled: false,
    peak_start: '',
    peak_end: '',
    peak_rate_multiplier: 1,
    profit_control_enabled: false,
    profit_min_margin: 0,
    profit_safety_buffer: 0,
    claude_code_only: false,
    fallback_group_id: null,
    fallback_group_id_on_invalid_request: null,
    allow_live: false,
    require_oauth_only: false,
    require_privacy_set: false,
    model_routing: null,
    model_routing_enabled: false,
    mcp_xml_inject: true,
    sort_order: 0,
    created_at: '2026-12-20T00:00:00Z',
    updated_at: '2026-12-20T00:00:00Z',
    ...patch,
  }
}

const SelectStub = defineComponent({
  props: {
    modelValue: [String, Number, Boolean],
    options: { type: Array as PropType<Array<{ value: string; label: string }>>, default: () => [] },
  },
  emits: ['update:modelValue', 'change'],
  setup(props, { emit }) {
    return () =>
      h(
        'select',
        {
          value: props.modelValue as string,
          onChange: (event: Event) => {
            const value = (event.target as HTMLSelectElement).value
            emit('update:modelValue', value)
            emit('change', value)
          },
        },
        props.options.map((option) => h('option', { value: option.value }, option.label)),
      )
  },
})

const ValidatedFieldStub = defineComponent({
  setup(_props, { expose }) {
    expose({ validate: () => true, resetValidation: () => undefined })
    return () => h('div')
  },
})

const PricingEntryCardStub = defineComponent({
  name: 'PricingEntryCard',
  props: {
    entry: { type: Object, required: true },
  },
  emits: ['update', 'remove'],
  setup(props) {
    return () =>
      h('div', {
        'data-testid': 'pricing-entry-card-stub',
        'data-models': (props.entry.models || []).join(','),
        'data-billing-mode': String(props.entry.billing_mode ?? ''),
        'data-currency': String(props.entry.pricing_currency ?? ''),
        'data-input-price': String(props.entry.input_price ?? ''),
        'data-output-price': String(props.entry.output_price ?? ''),
      })
  },
})

async function renderView() {
  const wrapper = mount(GroupsView, {
    global: {
      stubs: {
        AppLayout: { template: '<main><slot /></main>' },
        TablePageLayout: {
          template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>',
        },
        DataTable: {
          props: ['data'],
          template:
            '<div><div v-for="row in data" :key="row.id" :data-row="row.id"><slot name="cell-actions" :row="row" /></div></div>',
        },
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
        Select: SelectStub,
        ReasoningEffortPolicyFields: ValidatedFieldStub,
        CodexManifestAccountsField: ValidatedFieldStub,
        PricingEntryCard: PricingEntryCardStub,
        ConfirmDialog: true,
        Pagination: true,
        EmptyState: true,
        PlatformIcon: true,
        Icon: true,
        GroupCapacityBadge: true,
        GroupRateMultipliersModal: true,
        GroupRPMOverridesModal: true,
        VueDraggable: true,
      },
    },
  })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  mocks.list.mockResolvedValue({ items: [makeGroup()], total: 1, page: 1, page_size: 20, pages: 1 })
  mocks.candidates.mockResolvedValue(['gpt-5.4', 'gpt-4o', 'o3-mini'])
  mocks.syncPricingModels.mockResolvedValue({ models: ['gpt-4o', 'gpt-4.1-mini'] })
  mocks.getModelDefaultPricing.mockImplementation(async (model: string) => {
    if (model === 'gpt-4o') {
      return { found: true, input_price: 2.5e-6, output_price: 10e-6 }
    }
    if (model === 'gpt-4.1-mini') {
      return { found: true, input_price: 0.4e-6, output_price: 1.6e-6 }
    }
    return { found: false }
  })
  mocks.usage.mockResolvedValue({})
  mocks.capacity.mockResolvedValue({})
  mocks.live.mockResolvedValue({ supported: true })
  mocks.update.mockResolvedValue(makeGroup())
})

describe('GroupsView per-model pricing model fetching', () => {
  it('fetches, filters, selects, imports individually with default pricing, and submits updated model_pricing', async () => {
    const wrapper = await renderView()

    const editBtn = wrapper
      .get('[data-row="42"]')
      .findAll('button')
      .find((button) => button.text() === 'common.edit')!
    await editBtn.trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    expect(mocks.candidates).toHaveBeenCalledWith(42, 'openai')
    expect(mocks.syncPricingModels).toHaveBeenCalledWith('openai')

    // All 4 merged models appear; gpt-5.4 is already configured and disabled.
    const rows = wrapper.findAll('[data-pricing-model]')
    expect(rows.map((r) => r.attributes('data-pricing-model'))).toEqual([
      'gpt-5.4',
      'gpt-4o',
      'o3-mini',
      'gpt-4.1-mini',
    ])
    const configuredCheckbox = wrapper.get('[data-pricing-model="gpt-5.4"] [role="checkbox"]')
    expect(configuredCheckbox.attributes('disabled')).toBeDefined()

    // Filter to gpt-4 models; pressing Enter in the search input must not submit the group form.
    const searchInput = wrapper.get('input[data-testid="group-pricing-model-search"]')
    await searchInput.setValue('gpt-4')
    await searchInput.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(mocks.update).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="group-pricing-select-all-btn"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-import-separate-btn"]').trigger('click')
    await flushPromises()

    const cards = wrapper.findAll('[data-testid="pricing-entry-card-stub"]')
    expect(cards.map((c) => c.attributes('data-models'))).toEqual(['gpt-5.4', 'gpt-4o', 'gpt-4.1-mini'])
    expect(cards[1].attributes('data-input-price')).toBe('2.5')
    expect(cards[1].attributes('data-output-price')).toBe('10')
    expect(cards[2].attributes('data-input-price')).toBe('0.4')
    expect(cards[2].attributes('data-output-price')).toBe('1.6')

    // Submit the edit form and confirm imported pricing entries are serialized in the API payload.
    await wrapper.get('#edit-group-form').trigger('submit')
    await flushPromises()

    expect(mocks.update).toHaveBeenCalledTimes(1)
    const payload = mocks.update.mock.calls[0][1]
    expect(payload.model_pricing).toHaveLength(3)
    expect(payload.model_pricing.map((p: { models: string[] }) => p.models)).toEqual([
      ['gpt-5.4'],
      ['gpt-4o'],
      ['gpt-4.1-mini'],
    ])
    expect(payload.model_pricing[1].input_price).toBeCloseTo(2.5e-6)
    expect(payload.model_pricing[2].output_price).toBeCloseTo(1.6e-6)
  })

  it('supports importing multiple selected models as a single merged pricing rule', async () => {
    const wrapper = await renderView()
    await wrapper.get('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-select-all-btn"]').trigger('click')
    await wrapper.get('[data-testid="group-pricing-import-merged-btn"]').trigger('click')
    await flushPromises()

    const cards = wrapper.findAll('[data-testid="pricing-entry-card-stub"]')
    expect(cards).toHaveLength(1)
    expect(cards[0].attributes('data-models')).toBe('gpt-5.4,gpt-4o,o3-mini,gpt-4.1-mini')
  })

  it('discards stale default pricing responses when user edits model, currency, or billing mode mid-flight', async () => {
    let resolvePricing!: (value: { found: boolean; input_price?: number; output_price?: number }) => void
    mocks.getModelDefaultPricing.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolvePricing = resolve
        }),
    )
    mocks.candidates.mockResolvedValue(['gpt-4o'])
    mocks.syncPricingModels.mockResolvedValue({ models: [] })

    const wrapper = await renderView()
    await wrapper.get('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="group-pricing-select-all-btn"]').trigger('click')
    await wrapper.get('[data-testid="group-pricing-import-separate-btn"]').trigger('click')
    await flushPromises()

    const card = wrapper.findComponent(PricingEntryCardStub)
    expect(card.exists()).toBe(true)
    // Simulate user editing the imported card's model and currency while default pricing is still pending.
    card.vm.$emit('update', {
      ...card.props('entry'),
      models: ['gpt-4.1-mini'],
      pricing_currency: 'CNY',
      billing_mode: 'per_request',
    })
    await flushPromises()

    resolvePricing({ found: true, input_price: 2.5e-6, output_price: 10e-6 })
    await flushPromises()

    const updatedCard = wrapper.get('[data-testid="pricing-entry-card-stub"]')
    expect(updatedCard.attributes('data-models')).toBe('gpt-4.1-mini')
    expect(updatedCard.attributes('data-currency')).toBe('CNY')
    expect(updatedCard.attributes('data-billing-mode')).toBe('per_request')
    expect(updatedCard.attributes('data-input-price')).toBe('')
    expect(updatedCard.attributes('data-output-price')).toBe('')
  })

  it('shows inline error when all fetch sources fail and resets picker on platform change', async () => {
    mocks.candidates.mockRejectedValue(new Error('network error'))
    mocks.syncPricingModels.mockRejectedValue(new Error('catalog error'))

    const wrapper = await renderView()
    await wrapper.get('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="group-pricing-fetch-error"]').exists()).toBe(true)
    expect(mocks.showError).toHaveBeenCalled()

    // Switching platform resets and closes the picker.
    await wrapper.get('#create-group-form [data-tour="group-form-platform"]').setValue('gemini')
    await flushPromises()
    expect(wrapper.find('[data-testid="group-pricing-model-picker"]').exists()).toBe(false)
  })
})
