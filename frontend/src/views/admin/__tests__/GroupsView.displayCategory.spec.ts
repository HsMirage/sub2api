import { defineComponent, h, ref, type PropType } from 'vue'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AdminGroup } from '@/types'
import GroupsView from '../GroupsView.vue'

const mocks = vi.hoisted(() => ({
  list: vi.fn(), create: vi.fn(), update: vi.fn(), duplicate: vi.fn(),
  candidates: vi.fn(), usage: vi.fn(), capacity: vi.fn(), live: vi.fn(),
  showError: vi.fn(), showSuccess: vi.fn(),
  isSimpleMode: false,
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
  },
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: mocks.showError, showSuccess: mocks.showSuccess }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ get isSimpleMode() { return mocks.isSimpleMode } }) }))
vi.mock('@/stores/onboarding', () => ({ useOnboardingStore: () => ({ isCurrentStep: () => false, nextStep: vi.fn() }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key, locale: ref('zh') }),
}))

enableAutoUnmount(afterEach)

function makeGroup(patch: Partial<AdminGroup> = {}): AdminGroup {
  return {
    id: 201,
    name: 'Media Group',
    description: null,
    platform: 'openai',
    display_category: 'image',
    rate_multiplier: 1,
    is_exclusive: false,
    subsite_only: false,
    status: 'active',
    subscription_type: 'standard',
    daily_limit_usd: null,
    weekly_limit_usd: null,
    monthly_limit_usd: null,
    long_context_pricing_enabled: true,
    force_openai_fast: false,
    free_openai_fast: false,
    model_pricing: [],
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
    redact_upstream_errors: false,
    model_routing: null,
    model_routing_enabled: false,
    mcp_xml_inject: true,
    sort_order: 0,
    created_at: '2026-12-10T00:00:00Z',
    updated_at: '2026-12-10T00:00:00Z',
    ...patch,
  }
}

const SelectStub = defineComponent({
  props: {
    modelValue: [String, Number, Boolean],
    options: { type: Array as PropType<Array<{ value: string; label: string }>>, default: () => [] },
  },
  emits: ['update:modelValue', 'change'],
  setup(props, { emit, attrs }) {
    return () => h(
      'select',
      {
        ...attrs,
        value: props.modelValue as string,
        onChange: (event: Event) => {
          const value = (event.target as HTMLSelectElement).value
          emit('update:modelValue', value)
          emit('change', value)
        },
      },
      props.options.map(option => h('option', { value: option.value }, option.label)),
    )
  },
})

const ValidatedFieldStub = defineComponent({
  setup(_props, { expose }) {
    expose({ validate: () => true, resetValidation: () => undefined })
    return () => h('div')
  },
})

async function render() {
  const wrapper = mount(GroupsView, {
    global: {
      stubs: {
        AppLayout: { template: '<main><slot /></main>' },
        TablePageLayout: { template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>' },
        DataTable: {
          props: ['data'],
          template: '<div><div v-for="row in data" :key="row.id" :data-row="row.id"><slot name="cell-platform" :value="row.platform" :row="row" /><slot name="cell-actions" :row="row" /></div></div>',
        },
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
        Select: SelectStub,
        ReasoningEffortPolicyFields: ValidatedFieldStub,
        CodexManifestAccountsField: ValidatedFieldStub,
        ConfirmDialog: true,
        Pagination: true,
        EmptyState: true,
        PlatformIcon: true,
        Icon: true,
        GroupCapacityBadge: true,
        GroupRateMultipliersModal: true,
        GroupRPMOverridesModal: true,
        PricingEntryCard: true,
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
  mocks.isSimpleMode = false
  mocks.list.mockResolvedValue({ items: [makeGroup()], total: 1, page: 1, page_size: 20, pages: 1 })
  mocks.create.mockResolvedValue(makeGroup({ id: 202, display_category: 'video' }))
  mocks.update.mockResolvedValue(makeGroup({ display_category: '' }))
  mocks.candidates.mockResolvedValue([])
  mocks.usage.mockResolvedValue([])
  mocks.capacity.mockResolvedValue([])
  mocks.live.mockResolvedValue({ supported: false })
})

describe('GroupsView display_category handling', () => {
  it('omits display_category on edit when unchanged and sends empty string when cleared', async () => {
    mocks.update.mockResolvedValueOnce(makeGroup({ display_category: 'image' }))
    const wrapper = await render()
    const editBtn = wrapper.find('[data-row="201"] button')
    await editBtn.trigger('click')
    await flushPromises()

    await wrapper.get('#edit-group-form').trigger('submit')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledTimes(1)
    expect(mocks.update.mock.calls[0]?.[1]).not.toHaveProperty('display_category')

    await wrapper.find('[data-row="201"] button').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="group-form-display-category"]').setValue('')
    await wrapper.get('#edit-group-form').trigger('submit')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledTimes(2)
    expect(mocks.update.mock.calls[1]?.[1]).toHaveProperty('display_category', '')
  })

  it('preserves display_category in simple-mode create/update and clears stale row badge when response omits it', async () => {
    mocks.isSimpleMode = true
    mocks.update.mockResolvedValue({
      ...makeGroup({ id: 201 }),
      display_category: undefined,
    })
    const wrapper = await render()

    // Simple-mode create includes normalized display_category.
    await wrapper.get('[data-tour="groups-create-btn"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-tour="group-form-name"]').setValue('Simple Video')
    await wrapper.get('[data-test="group-form-display-category"]').setValue('video')
    await wrapper.get('#create-group-form').trigger('submit')
    await flushPromises()
    expect(mocks.create).toHaveBeenCalledWith({
      name: 'Simple Video',
      description: '',
      platform: 'anthropic',
      display_category: 'video',
    })

    // Simple-mode edit sends explicit reset to '' and clears badge even if response omits display_category.
    expect(wrapper.get('[data-row="201"]').text()).toContain('admin.groups.displayCategories.image')
    await wrapper.find('[data-row="201"] button').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="group-form-display-category"]').setValue('')
    await wrapper.get('#edit-group-form').trigger('submit')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith(201, {
      name: 'Media Group',
      description: '',
      display_category: '',
    })
    expect(wrapper.get('[data-row="201"]').text()).not.toContain('admin.groups.displayCategories.image')
  })
})
