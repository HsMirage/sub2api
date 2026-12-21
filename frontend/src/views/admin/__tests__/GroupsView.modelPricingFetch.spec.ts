import { defineComponent, h, ref, type PropType } from 'vue'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AdminGroup } from '@/types'
import GroupsView from '../GroupsView.vue'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  getAll: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  duplicate: vi.fn(),
  candidates: vi.fn(),
  accountCandidates: vi.fn(),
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
      getAll: mocks.getAll,
      getModelAllowlistCandidates: mocks.candidates,
      getAccountModelCandidates: mocks.accountCandidates,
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
  mocks.getAll.mockResolvedValue([makeGroup({ id: 42, name: 'OpenAI Group', platform: 'openai' })])
  mocks.candidates.mockResolvedValue(['should-not-be-used-for-pricing'])
  mocks.accountCandidates.mockResolvedValue(['gpt-5.4', 'gpt-4o', 'o3-mini', 'gpt-4.1-mini'])
  mocks.syncPricingModels.mockResolvedValue({ models: ['catalog-model-should-not-appear'] })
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

describe('GroupsView per-model pricing upstream account model fetching', () => {
  it('fetches only bound upstream account models, never calls pricing catalog, and submits imported entries', async () => {
    const wrapper = await renderView()

    const editBtn = wrapper
      .get('[data-row="42"]')
      .findAll('button')
      .find((button) => button.text() === 'common.edit')!
    await editBtn.trigger('click')
    await flushPromises()
    mocks.candidates.mockClear()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    expect(mocks.accountCandidates).toHaveBeenCalledWith(42, 'openai')
    expect(mocks.syncPricingModels).not.toHaveBeenCalled()
    expect(mocks.candidates).not.toHaveBeenCalled()

    const rows = wrapper.findAll('[data-pricing-model]')
    expect(rows.map((r) => r.attributes('data-pricing-model'))).toEqual([
      'gpt-5.4',
      'gpt-4o',
      'o3-mini',
      'gpt-4.1-mini',
    ])
    const configuredCheckbox = wrapper.get('[data-pricing-model="gpt-5.4"] [role="checkbox"]')
    expect(configuredCheckbox.attributes('disabled')).toBeDefined()

    // Pressing Enter in the search input must not submit the group form.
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
  })

  it('shows empty state in create mode when no source groups are selected for copying accounts', async () => {
    const wrapper = await renderView()
    await wrapper.get('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    expect(mocks.accountCandidates).not.toHaveBeenCalled()
    expect(mocks.syncPricingModels).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="group-pricing-empty-models"]').exists()).toBe(true)
  })

  it('fetches models from copy_accounts_from_group_ids in create mode', async () => {
    const wrapper = await renderView()
    await wrapper.get('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()

    const createDialog = wrapper.findComponent({ name: 'GroupFormDialog' })
    createDialog.props('form').copy_accounts_from_group_ids = [42]
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    expect(mocks.accountCandidates).toHaveBeenCalledWith(42, 'anthropic')
    expect(mocks.syncPricingModels).not.toHaveBeenCalled()
    const rows = wrapper.findAll('[data-pricing-model]')
    expect(rows.map((r) => r.attributes('data-pricing-model'))).toEqual([
      'gpt-5.4',
      'gpt-4o',
      'o3-mini',
      'gpt-4.1-mini',
    ])
  })

  it('supports importing selected models as a single merged rule', async () => {
    const wrapper = await renderView()
    const editBtn = wrapper
      .get('[data-row="42"]')
      .findAll('button')
      .find((button) => button.text() === 'common.edit')!
    await editBtn.trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-select-all-btn"]').trigger('click')
    await wrapper.get('[data-testid="group-pricing-import-merged-btn"]').trigger('click')
    await flushPromises()

    const cards = wrapper.findAll('[data-testid="pricing-entry-card-stub"]')
    expect(cards).toHaveLength(2)
    expect(cards[1].attributes('data-models')).toBe('gpt-4o,o3-mini,gpt-4.1-mini')
  })

  it('discards stale default pricing responses when user edits model, currency, or billing mode mid-flight', async () => {
    let resolvePricing!: (value: { found: boolean; input_price?: number; output_price?: number }) => void
    mocks.getModelDefaultPricing.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolvePricing = resolve
        }),
    )
    mocks.accountCandidates.mockResolvedValue(['gpt-4o'])
    mocks.list.mockResolvedValue({
      items: [makeGroup({ model_pricing: [] })],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1,
    })

    const wrapper = await renderView()
    const editBtn = wrapper
      .get('[data-row="42"]')
      .findAll('button')
      .find((button) => button.text() === 'common.edit')!
    await editBtn.trigger('click')
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="group-pricing-select-all-btn"]').trigger('click')
    await wrapper.get('[data-testid="group-pricing-import-separate-btn"]').trigger('click')
    await flushPromises()

    const card = wrapper.findComponent(PricingEntryCardStub)
    expect(card.exists()).toBe(true)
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

  it('shows inline error when account model fetch fails and resets picker on platform change in create mode', async () => {
    mocks.accountCandidates.mockRejectedValue(new Error('network error'))

    const wrapper = await renderView()
    await wrapper.get('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()

    const createDialog = wrapper.findComponent({ name: 'GroupFormDialog' })
    createDialog.props('form').copy_accounts_from_group_ids = [42]
    await flushPromises()

    await wrapper.get('[data-testid="group-pricing-fetch-models-btn"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="group-pricing-fetch-error"]').exists()).toBe(true)
    expect(mocks.showError).toHaveBeenCalled()

    await wrapper.get('#create-group-form [data-tour="group-form-platform"]').setValue('gemini')
    await flushPromises()
    expect(wrapper.find('[data-testid="group-pricing-model-picker"]').exists()).toBe(false)
  })
})
