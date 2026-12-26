import { reactive, ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ui from '@nuxt/ui/vue-plugin'

const {
  sidebarAppState,
  sidebarAuthState,
  sidebarAdminSettingsState,
  sidebarTeamsState,
  sidebarTicketState,
} = vi.hoisted(() => ({
  sidebarAppState: {
    sidebarCollapsed: false,
    mobileOpen: false,
    sidebarScrollTop: 0,
    siteName: 'AI API Gateway',
    siteLogo: '',
    siteVersion: '2.5.33',
    publicSettingsLoaded: true,
    docUrl: '',
    backendModeEnabled: false,
    subsiteId: 0,
    cachedPublicSettings: {
      model_plaza_enabled: true,
      subsite_enabled: true,
      subsite_self_apply_enabled: false,
      custom_menu_items: [],
    } as Record<string, unknown>,
    setSidebarCollapsed: vi.fn(),
    setMobileOpen: vi.fn(),
  },
  sidebarAuthState: {
    user: { id: 900001, role: 'user', email: 'u@example.test', username: 'u' } as Record<string, unknown> | null,
    isAdmin: false,
    isAdminObserver: false,
    isSubsiteUser: false,
    isSimpleMode: false,
    ownsSubsite: false,
  },
  sidebarAdminSettingsState: {
    paymentEnabled: true,
    opsMonitoringEnabled: true,
    customMenuItems: [] as Array<Record<string, unknown>>,
    fetch: vi.fn(),
  },
  sidebarTeamsState: {
    pendingInvitesCount: 0,
    fetchMyInvitations: vi.fn().mockResolvedValue([]),
  },
  sidebarTicketState: {
    unreadAdmin: 0,
    unreadUser: 0,
    errorAdmin: false,
    errorUser: false,
  },
}))

vi.mock('vue-i18n', () => ({
  createI18n: () => ({
    global: {
      t: (key: string) => key,
      locale: { value: 'zh' },
    },
  }),
  useI18n: () => ({
    t: (key: string) => key,
    locale: ref('zh'),
  }),
}))

vi.mock('@/stores', () => ({
  useAppStore: () => reactive(sidebarAppState),
  useAuthStore: () => reactive(sidebarAuthState),
  useAdminSettingsStore: () => reactive(sidebarAdminSettingsState),
  useOnboardingStore: () => ({
    isCurrentStep: () => false,
    nextStep: vi.fn(),
  }),
  useSubscriptionStore: () => reactive({
    hasActiveSubscriptions: false,
  }),
  useTeamsStore: () => reactive(sidebarTeamsState),
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => reactive(sidebarAppState),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => reactive(sidebarAuthState),
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => reactive(sidebarAdminSettingsState),
}))

vi.mock('@/stores/ticketNotifications', () => ({
  useTicketNotificationStore: () => ({
    errorFor: (scope: 'admin' | 'user') => (scope === 'admin' ? sidebarTicketState.errorAdmin : sidebarTicketState.errorUser),
    unreadFor: (scope: 'admin' | 'user') => (scope === 'admin' ? sidebarTicketState.unreadAdmin : sidebarTicketState.unreadUser),
  }),
}))

vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({
    canUseBatchImage: ref(false),
    refreshBatchImageAccess: vi.fn().mockResolvedValue(false),
  }),
}))

vi.mock('@/composables/useSubsiteOwnerAccess', () => ({
  useSubsiteOwnerAccess: () => ({
    ownsSubsite: ref(false),
    refreshSubsiteOwnerAccess: vi.fn().mockResolvedValue(false),
  }),
}))

vi.mock('@/composables/useSubsiteApplicationAccess', () => ({
  useSubsiteApplicationAccess: () => ({
    subsiteAppStatus: { get value() { return null } },
    subsiteAppPending: { get value() { return false } },
    subsiteAppOwns: { get value() { return false } },
    refreshSubsiteApplicationAccess: vi.fn().mockResolvedValue(null),
  }),
}))

vi.mock('@/composables/useTodaySpendSummary', () => ({
  resetTodaySpendCache: vi.fn(),
  useTodaySpendSummary: () => ({
    todayCost: ref(0),
    todayCostUserId: ref<number | null>(900001),
    refreshTodaySpend: vi.fn().mockResolvedValue(0),
  }),
}))

vi.mock('@/composables/useReleaseChangelog', () => ({
  useReleaseChangelog: () => ({
    openChangelog: vi.fn(),
  }),
}))

vi.mock('@/components/common/VersionBadge.vue', () => ({
  default: {
    name: 'VersionBadge',
    props: ['version'],
    template: '<span data-testid="sidebar-version-badge" />',
  },
}))

import AppSidebar from '@/components/layout/AppSidebar.vue'

function mountWithRealNavigationMenu(initialPath = '/dashboard') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/:pathMatch(.*)*', component: { template: '<div />' } },
    ],
  })
  const DashboardSidebarStub = {
    props: ['collapsed'],
    template: '<aside class="console-sidebar" :data-collapsed="String(Boolean(collapsed))"><slot name="header" :collapsed="Boolean(collapsed)" /><slot :collapsed="Boolean(collapsed)" /><slot name="footer" :collapsed="Boolean(collapsed)" /></aside>',
  }
  const wrapper = mount(AppSidebar, {
    attachTo: document.body,
    global: {
      plugins: [createPinia(), router, ui],
      stubs: {
        UDashboardSidebar: DashboardSidebarStub,
        DashboardSidebar: DashboardSidebarStub,
        UDashboardSearchButton: { template: '<button data-testid="sidebar-search-btn" />' },
        DashboardSearchButton: { template: '<button data-testid="sidebar-search-btn" />' },
        VersionBadge: { template: '<span data-testid="sidebar-version-badge" />' },
        SubscriptionProgressMini: { template: '<div />' },
        UserMenu: { template: '<div />' },
      },
    },
  })
  return { wrapper, router, ready: router.push(initialPath).then(() => router.isReady()) }
}

function findTriggerButton(wrapper: ReturnType<typeof mount>, label: string) {
  const btn = wrapper.findAll('button[data-slot="link"]').find((el) => el.text().trim() === label)
  if (!btn) {
    throw new Error(`Trigger button not found for label: ${label}`)
  }
  return btn
}

describe('AppSidebar with real @nuxt/ui UNavigationMenu', () => {
  beforeEach(() => {
    sidebarAppState.sidebarCollapsed = false
    sidebarAppState.mobileOpen = false
    sidebarAppState.subsiteId = 0
    sidebarAppState.setMobileOpen.mockClear()
    sidebarAuthState.user = { id: 900001, role: 'user', email: 'u@example.test', username: 'u' }
    sidebarAuthState.isAdmin = false
    sidebarAuthState.isAdminObserver = false
    sidebarAuthState.isSubsiteUser = false
    sidebarAuthState.isSimpleMode = false
    sidebarAppState.cachedPublicSettings = {
      model_plaza_enabled: true,
      subsite_enabled: true,
      subsite_self_apply_enabled: false,
      custom_menu_items: [],
    }
  })

  it('defaults #group-connect to collapsed for regular users and toggles cleanly on click', async () => {
    const { wrapper, ready } = mountWithRealNavigationMenu('/dashboard')
    await ready
    await flushPromises()

    const connectTrigger = findTriggerButton(wrapper, 'nav.connectGuide')
    expect(connectTrigger.attributes('aria-expanded')).toBe('false')
    expect(connectTrigger.attributes('data-state')).toBe('closed')
    expect(wrapper.find('a[href="/connect/cc-switch"]').exists()).toBe(false)

    await connectTrigger.trigger('click')
    await flushPromises()
    expect(connectTrigger.attributes('aria-expanded')).toBe('true')
    expect(connectTrigger.attributes('data-state')).toBe('open')
    expect(wrapper.find('a[href="/connect/cc-switch"]').exists()).toBe(true)
    expect(wrapper.find('a[href="/connect/pi"]').exists()).toBe(true)

    await connectTrigger.trigger('click')
    await flushPromises()
    expect(connectTrigger.attributes('aria-expanded')).toBe('false')
    expect(connectTrigger.attributes('data-state')).toBe('closed')
    expect(wrapper.find('a[href="/connect/cc-switch"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('defaults connect guide to collapsed inside admin My Account and toggles without collapsing My Account', async () => {
    sidebarAuthState.isAdmin = true
    sidebarAuthState.user = { id: 1, role: 'admin', email: 'admin@example.test', username: 'Admin' }

    const { wrapper, ready } = mountWithRealNavigationMenu('/admin/dashboard')
    await ready
    await flushPromises()

    const myAccountTrigger = findTriggerButton(wrapper, 'nav.myAccount')
    expect(myAccountTrigger.attributes('aria-expanded')).toBe('false')

    await myAccountTrigger.trigger('click')
    await flushPromises()
    expect(myAccountTrigger.attributes('aria-expanded')).toBe('true')

    const connectTrigger = wrapper.get('[data-nested-group="#admin-personal-connect"]')
    expect(connectTrigger.attributes('aria-expanded')).toBe('false')
    expect(connectTrigger.attributes('data-expanded')).toBe('false')
    expect(wrapper.find('a[href="/connect/cc-switch"]').exists()).toBe(false)

    sidebarAppState.setMobileOpen.mockClear()
    await connectTrigger.trigger('click')
    await flushPromises()
    expect(myAccountTrigger.attributes('aria-expanded')).toBe('true')
    expect(connectTrigger.attributes('aria-expanded')).toBe('true')
    expect(connectTrigger.attributes('data-expanded')).toBe('true')
    expect(sidebarAppState.setMobileOpen).not.toHaveBeenCalled()
    expect(wrapper.find('a[href="/connect/cc-switch"]').exists()).toBe(true)
    expect(wrapper.find('a[href="/connect/pi"]').exists()).toBe(true)

    await connectTrigger.trigger('click')
    await flushPromises()
    expect(myAccountTrigger.attributes('aria-expanded')).toBe('true')
    expect(connectTrigger.attributes('aria-expanded')).toBe('false')
    expect(connectTrigger.attributes('data-expanded')).toBe('false')
    expect(wrapper.find('a[href="/connect/cc-switch"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
