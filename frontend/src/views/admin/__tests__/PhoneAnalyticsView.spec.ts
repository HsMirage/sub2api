import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhPhoneAnalytics from '@/i18n/locales/zh/admin/phoneAnalytics'

const mockPush = vi.fn()
const mockGetOverview = vi.fn()
const mockListUsers = vi.fn()

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: mockPush }),
  useRoute: () => ({ path: '/admin/phone', query: {} }),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    phone: {
      getOverview: (...args: any[]) => mockGetOverview(...args),
      listUsers: (...args: any[]) => mockListUsers(...args),
    },
  },
}))

vi.mock('@/utils/viewCache', () => ({
  getViewCache: () => null,
  setViewCache: vi.fn(),
}))

vi.mock('@/composables/useSiteTheme', () => ({
  useSiteTheme: () => ({ theme: { value: 'default' } }),
}))

vi.mock('vue-chartjs', () => ({
  Line: {
    name: 'Line',
    props: ['data', 'options'],
    template: '<div data-testid="mock-line-chart" />',
  },
}))

import PhoneAnalyticsView from '../PhoneAnalyticsView.vue'

const sampleOverview = {
  summary: {
    total_users: 16,
    new_users_today: 2,
    new_users_in_range: 16,
    active_seen_users_in_range: 16,
    active_ai_users_in_range: 2,
    dau_ai: 1,
    wau_ai: 2,
    mau_ai: 2,
    browsing_only_users: 13,
    engaged_users: 3,
    ai_caller_users: 2,
    chat_bound_users: 2,
    image_bound_users: 2,
    video_bound_users: 0,
    paid_storage_users: 0,
    total_storage_orders: 0,
    storage_revenue_cents: 0,
    storage_revenue_range_cents: 0,
    total_used_bytes: 250941,
    total_quota_bytes: 16000000000,
    range_requests: 91,
    range_chat_requests: 84,
    range_image_count: 7,
    range_video_count: 0,
    range_input_tokens: 120000,
    range_output_tokens: 45000,
    range_cache_creation_tokens: 5000,
    range_cache_read_tokens: 10000,
    range_total_tokens: 180000,
    range_actual_cost: 0.6553,
    range_total_cost: 0.912,
    range_account_cost: 0.41,
    range_avg_duration_ms: 1450,
    all_time_requests: 91,
    all_time_total_tokens: 180000,
    all_time_actual_cost: 0.6553,
    all_time_total_cost: 0.912,
    all_time_account_cost: 0.41,
    all_time_image_count: 7,
    all_time_video_count: 0,
  },
  funnel: {
    entered_users: 16,
    edited_users: 3,
    bound_group_users: 2,
    ai_caller_users: 2,
    paid_storage_users: 0,
  },
  trend: [
    {
      date: '2026-12-15',
      new_users: 10,
      active_users: 2,
      requests: 70,
      input_tokens: 90000,
      output_tokens: 30000,
      cache_tokens: 10000,
      total_tokens: 130000,
      actual_cost: 0.5,
      total_cost: 0.7,
      image_count: 5,
      video_count: 0,
    },
    {
      date: '2026-12-16',
      new_users: 6,
      active_users: 1,
      requests: 21,
      input_tokens: 30000,
      output_tokens: 15000,
      cache_tokens: 5000,
      total_tokens: 50000,
      actual_cost: 0.1553,
      total_cost: 0.212,
      image_count: 2,
      video_count: 0,
    },
  ],
  models: [
    {
      model: 'deepseek-v4.1-flash-1017',
      category: 'chat',
      users: 2,
      requests: 84,
      input_tokens: 120000,
      output_tokens: 45000,
      cache_tokens: 15000,
      total_tokens: 180000,
      actual_cost: 0.5553,
      total_cost: 0.812,
      image_count: 0,
      video_count: 0,
      avg_duration_ms: 1200,
    },
  ],
  storage_plans: [{ plan_gb: 1, users: 16, used_bytes: 250941 }],
  generated_at: '2026-12-16T11:00:00Z',
}

const sampleUsers = {
  items: [
    {
      user_id: 87,
      email: 'alice@example.com',
      username: 'alice',
      role: 'user',
      status: 'active',
      balance: 12.5,
      stage: 'active_ai',
      revision: 455,
      used_bytes: 85693,
      plan_gb: 1,
      paid_until: null,
      storage_orders_count: 0,
      storage_spent_cents: 0,
      chat_model: 'deepseek-v4.1-flash-1017',
      image_model: '',
      image_mode: 'off',
      video_model: '',
      group_id: 49,
      image_group_id: 0,
      video_group_id: 0,
      requests: 16,
      input_tokens: 25000,
      output_tokens: 10000,
      cache_creation_tokens: 0,
      cache_read_tokens: 0,
      total_tokens: 35000,
      actual_cost: 0.1155,
      total_cost: 0.2,
      account_cost: 0.09,
      image_count: 0,
      video_count: 0,
      avg_duration_ms: 980,
      last_call_at: '2026-12-15T06:16:11Z',
      last_seen_at: '2026-12-15T06:16:11Z',
      created_at: '2026-12-15T02:19:00Z',
    },
  ],
  total: 1,
  page: 1,
  page_size: 20,
  pages: 1,
}

function mountView() {
  const i18n = createI18n({
    legacy: false,
    locale: 'zh',
    messages: {
      zh: {
        common: { loading: '加载中...' },
        admin: { ...zhPhoneAnalytics },
      },
    },
  })

  return mount(PhoneAnalyticsView, {
    global: {
      plugins: [i18n],
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        UPageGrid: { template: '<div><slot /></div>' },
        UPageCard: {
          props: ['title', 'icon'],
          template: '<div><slot name="title">{{ title }}</slot><slot /></div>',
        },
        UCard: { template: '<div><slot name="header" /><slot /></div>' },
        UBadge: { template: '<span><slot /></span>' },
        UButton: {
          emits: ['click'],
          template: '<button type="button" @click="$emit(\'click\')"><slot /></button>',
        },
        UAlert: {
          props: ['title', 'description'],
          template: '<div role="alert">{{ title }} {{ description }}<slot name="actions" /></div>',
        },
        UIcon: { template: '<i />' },
        UInput: {
          props: ['modelValue', 'placeholder'],
          emits: ['update:modelValue'],
          template: '<input :value="modelValue" :placeholder="placeholder" @input="$emit(\'update:modelValue\', $event.target.value)" />',
        },
        USwitch: {
          props: ['modelValue'],
          emits: ['update:modelValue'],
          template: '<input type="checkbox" :checked="modelValue" @change="$emit(\'update:modelValue\', $event.target.checked)" />',
        },
      },
    },
  })
}

describe('PhoneAnalyticsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockGetOverview.mockResolvedValue(sampleOverview)
    mockListUsers.mockResolvedValue(sampleUsers)
  })

  it('renders KPI stats, trend chart, and per-user token & cost breakdown', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(mockGetOverview).toHaveBeenCalledTimes(1)
    expect(mockListUsers).toHaveBeenCalledTimes(1)

    expect(wrapper.get('[data-testid="phone-stat-total-users"]').text()).toContain('16')
    expect(wrapper.get('[data-testid="phone-stat-tokens"]').text()).toContain('180.0K')
    expect(wrapper.get('[data-testid="phone-stat-cost"]').text()).toContain('$0.6553')
    expect(wrapper.find('[data-testid="mock-line-chart"]').exists()).toBe(true)

    const userRow = wrapper.get('[data-testid="phone-user-row-87"]')
    expect(userRow.text()).toContain('alice@example.com')
    expect(userRow.text()).toContain('35.0K')
    expect(userRow.text()).toContain('$0.1155')
  })

  it('re-fetches with exclude_admins=true when toggling exclude admins switch', async () => {
    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('[data-testid="phone-exclude-admins-toggle"]').trigger('click')
    await flushPromises()

    expect(mockGetOverview).toHaveBeenLastCalledWith(
      expect.objectContaining({ exclude_admins: true }),
    )
    expect(mockListUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ exclude_admins: true }),
    )
  })

  it('filters users by stage pill and refreshes with refresh=true', async () => {
    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('[data-testid="phone-stage-active_ai"]').trigger('click')
    await flushPromises()
    expect(mockListUsers).toHaveBeenLastCalledWith(
      expect.objectContaining({ stage: 'active_ai', page: 1 }),
    )

    await wrapper.get('[data-testid="phone-refresh-btn"]').trigger('click')
    await flushPromises()
    expect(mockGetOverview).toHaveBeenLastCalledWith(
      expect.objectContaining({ refresh: true }),
    )
  })

  it('renders error alert when overview fails to load', async () => {
    mockGetOverview.mockRejectedValueOnce(new Error('network down'))
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-testid="phone-analytics-error"]').text()).toContain('network down')
  })
})
