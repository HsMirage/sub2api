<template>
  <AppLayout>
    <div class="flex min-w-0 flex-col gap-4 sm:gap-6">
      <!-- Top Control Bar -->
      <div
        class="flex flex-col gap-3 rounded-xl bg-default p-3.5 ring-1 ring-default sm:p-4 dark:shadow-[inset_0_1px_0_rgb(255_255_255/0.035)]"
      >
        <div class="flex flex-wrap items-center justify-between gap-3">
          <!-- Date Presets & Inputs -->
          <div class="flex flex-wrap items-center gap-2">
            <div class="inline-flex flex-wrap items-center gap-1 rounded-lg bg-elevated p-0.5 ring-1 ring-inset ring-default">
              <button
                v-for="preset in datePresets"
                :key="preset.key"
                type="button"
                class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors"
                :class="
                  activePreset === preset.key
                    ? 'bg-default text-highlighted shadow-xs ring-1 ring-default'
                    : 'text-muted hover:text-highlighted'
                "
                :data-testid="`phone-preset-${preset.key}`"
                @click="applyPreset(preset.key)"
              >
                {{ preset.label }}
              </button>
            </div>

            <div class="flex items-center gap-1.5 text-xs">
              <input
                v-model="startDate"
                type="date"
                :max="endDate"
                aria-label="Start date"
                class="h-8 rounded-lg bg-elevated/70 px-2.5 text-xs tabular-nums text-highlighted ring-1 ring-inset ring-default focus:ring-2 focus:ring-primary focus:outline-none"
                @change="onCustomDateChange"
              />
              <span class="text-dimmed">–</span>
              <input
                v-model="endDate"
                type="date"
                :min="startDate"
                :max="todayDate"
                aria-label="End date"
                class="h-8 rounded-lg bg-elevated/70 px-2.5 text-xs tabular-nums text-highlighted ring-1 ring-inset ring-default focus:ring-2 focus:ring-primary focus:outline-none"
                @change="onCustomDateChange"
              />
            </div>
          </div>

          <!-- Exclude Admins Toggle + Refresh -->
          <div class="flex flex-wrap items-center gap-3">
            <label
              class="inline-flex cursor-pointer items-center gap-2 rounded-lg bg-elevated/60 px-2.5 py-1.5 text-xs font-medium text-toned ring-1 ring-inset ring-default transition-colors hover:bg-elevated"
            >
              <USwitch
                v-model="excludeAdmins"
                size="xs"
                data-testid="phone-exclude-admins-toggle"
              />
              <span>{{ t('admin.phoneAnalytics.excludeAdmins') }}</span>
            </label>

            <UButton
              color="neutral"
              variant="outline"
              size="sm"
              icon="i-lucide-refresh-cw"
              :loading="isRefreshing"
              data-testid="phone-refresh-btn"
              @click="handleRefresh"
            >
              {{ t('admin.phoneAnalytics.refresh') }}
            </UButton>
          </div>
        </div>

        <!-- Privacy & Freshness Bar -->
        <div class="flex flex-wrap items-center justify-between gap-2 border-t border-default pt-2.5 text-xs text-muted">
          <div class="flex items-center gap-1.5">
            <UIcon name="i-lucide-shield-check" class="size-3.5 shrink-0 text-success" aria-hidden="true" />
            <span>{{ t('admin.phoneAnalytics.privacyNote') }}</span>
          </div>
          <span v-if="overview?.generated_at" class="tabular-nums text-dimmed">
            {{ t('admin.phoneAnalytics.updatedAt', { time: formatTimeShort(overview.generated_at) }) }}
          </span>
        </div>
      </div>

      <!-- Initial Loading Skeleton -->
      <div
        v-if="showInitialSkeleton"
        class="flex flex-col gap-4 sm:gap-6"
        role="status"
        aria-busy="true"
        :aria-label="t('common.loading')"
        data-testid="phone-analytics-skeleton"
      >
        <div class="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4 lg:gap-px">
          <div
            v-for="i in 8"
            :key="i"
            class="h-32 animate-pulse motion-reduce:animate-none bg-default p-4 ring-1 ring-default sm:p-5"
            :class="corner(i - 1)"
          >
            <div class="mb-3 size-8 rounded-lg bg-elevated/80" />
            <div class="h-3 w-20 rounded bg-elevated/80" />
            <div class="mt-2.5 h-7 w-28 rounded bg-elevated/80" />
          </div>
        </div>
        <div class="grid grid-cols-1 gap-4 lg:grid-cols-12">
          <div class="h-80 animate-pulse motion-reduce:animate-none rounded-xl bg-default ring-1 ring-default lg:col-span-7" />
          <div class="h-80 animate-pulse motion-reduce:animate-none rounded-xl bg-default ring-1 ring-default lg:col-span-5" />
        </div>
        <div class="h-72 animate-pulse motion-reduce:animate-none rounded-xl bg-default ring-1 ring-default" />
      </div>

      <!-- Error State -->
      <UAlert
        v-else-if="overviewError"
        role="alert"
        color="error"
        variant="subtle"
        orientation="horizontal"
        icon="i-lucide-circle-alert"
        :title="t('admin.phoneAnalytics.loadFailed')"
        :description="overviewError"
        data-testid="phone-analytics-error"
      >
        <template #actions>
          <UButton color="neutral" variant="outline" size="sm" @click="handleRefresh">
            {{ t('admin.phoneAnalytics.retry') }}
          </UButton>
        </template>
      </UAlert>

      <template v-else-if="summary">
        <!-- 8-Tile Joined Matte-Carbon KPI Grid -->
        <UPageGrid :class="statGridClass">
          <!-- 1. Total Users -->
          <DashboardStat
            icon="i-lucide-users"
            :title="t('admin.phoneAnalytics.kpi.totalUsers')"
            :value="formatNumber(summary.total_users)"
            :class="corner(0)"
            data-testid="phone-stat-total-users"
          >
            <template #badge>
              <UBadge
                :color="summary.new_users_in_range > 0 ? 'success' : 'neutral'"
                variant="subtle"
                size="xs"
              >
                {{ t('admin.phoneAnalytics.kpi.newInRange', { count: formatNumber(summary.new_users_in_range) }) }}
              </UBadge>
            </template>
            <template #sub>
              <div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5">
                <span>
                  {{ t('admin.phoneAnalytics.kpi.newToday') }}:
                  <span class="font-medium text-highlighted">+{{ formatNumber(summary.new_users_today) }}</span>
                </span>
                <span>
                  {{ t('admin.phoneAnalytics.kpi.seenInRange') }}:
                  <span class="font-medium text-toned">{{ formatNumber(summary.active_seen_users_in_range) }}</span>
                </span>
              </div>
            </template>
          </DashboardStat>

          <!-- 2. Active AI Users -->
          <DashboardStat
            icon="i-lucide-sparkles"
            :title="t('admin.phoneAnalytics.kpi.activeAiUsers')"
            :value="formatNumber(summary.active_ai_users_in_range)"
            :tone="summary.active_ai_users_in_range > 0 ? 'success' : 'default'"
            :class="corner(1)"
            data-testid="phone-stat-ai-users"
          >
            <template #badge>
              <UBadge color="primary" variant="subtle" size="xs">
                {{ t('admin.phoneAnalytics.kpi.aiConversion', { rate: aiConversionRate }) }}
              </UBadge>
            </template>
            <template #sub>
              <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                <span>DAU <span class="font-medium text-highlighted">{{ formatNumber(summary.dau_ai) }}</span></span>
                <span>WAU <span class="font-medium text-toned">{{ formatNumber(summary.wau_ai) }}</span></span>
                <span>MAU <span class="font-medium text-toned">{{ formatNumber(summary.mau_ai) }}</span></span>
                <span class="text-dimmed">
                  · {{ t('admin.phoneAnalytics.kpi.allTimeCallers') }} {{ formatNumber(summary.ai_caller_users) }}
                </span>
              </div>
            </template>
          </DashboardStat>

          <!-- 3. Range Tokens -->
          <DashboardStat
            icon="i-lucide-cpu"
            :title="t('admin.phoneAnalytics.kpi.rangeTokens')"
            :value="formatTokens(summary.range_total_tokens)"
            :class="corner(2)"
            data-testid="phone-stat-tokens"
          >
            <template #badge>
              <UBadge color="neutral" variant="subtle" size="xs">
                {{ t('admin.phoneAnalytics.kpi.allTimeTokens') }} {{ formatTokens(summary.all_time_total_tokens) }}
              </UBadge>
            </template>
            <template #sub>
              <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                <span>{{ t('admin.phoneAnalytics.kpi.inputShort') }} <span class="font-medium text-toned">{{ formatTokens(summary.range_input_tokens) }}</span></span>
                <span>{{ t('admin.phoneAnalytics.kpi.outputShort') }} <span class="font-medium text-highlighted">{{ formatTokens(summary.range_output_tokens) }}</span></span>
                <span v-if="rangeCacheTokens > 0" class="text-dimmed">
                  {{ t('admin.phoneAnalytics.kpi.cacheShort') }} {{ formatTokens(rangeCacheTokens) }}
                </span>
              </div>
            </template>
          </DashboardStat>

          <!-- 4. Range Actual Cost -->
          <DashboardStat
            icon="i-lucide-coins"
            :title="t('admin.phoneAnalytics.kpi.rangeCost')"
            :value="`$${formatCost(summary.range_actual_cost)}`"
            :class="corner(3)"
            data-testid="phone-stat-cost"
          >
            <template v-if="summary.active_ai_users_in_range > 0" #badge>
              <UBadge color="primary" variant="subtle" size="xs">
                {{ t('admin.phoneAnalytics.kpi.arpuBadge', { value: formatCost(rangeArpu) }) }}
              </UBadge>
            </template>
            <template #sub>
              <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                <span>{{ t('admin.phoneAnalytics.kpi.accountCost') }} <span class="font-medium text-toned">${{ formatCost(summary.range_account_cost) }}</span></span>
                <span class="text-dimmed">{{ t('admin.phoneAnalytics.kpi.standardCost') }} ${{ formatCost(summary.range_total_cost) }}</span>
                <span>{{ t('admin.phoneAnalytics.kpi.allTimeCost') }} <span class="font-medium text-highlighted">${{ formatCost(summary.all_time_actual_cost) }}</span></span>
              </div>
            </template>
          </DashboardStat>

          <!-- 5. AI Requests & Latency -->
          <DashboardStat
            icon="i-lucide-activity"
            :title="t('admin.phoneAnalytics.kpi.requestsPerf')"
            :value="formatNumber(summary.range_requests)"
            :class="corner(4)"
          >
            <template v-if="summary.range_avg_duration_ms > 0" #badge>
              <UBadge color="neutral" variant="subtle" size="xs">
                {{ t('admin.phoneAnalytics.kpi.avgDuration', { value: formatDuration(summary.range_avg_duration_ms) }) }}
              </UBadge>
            </template>
            <template #sub>
              <div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5">
                <span>{{ t('admin.phoneAnalytics.kpi.chatRequests') }} <span class="font-medium text-toned">{{ formatNumber(summary.range_chat_requests) }}</span></span>
                <span>{{ t('admin.phoneAnalytics.kpi.allTimeTokens') }} <span class="font-medium text-highlighted">{{ formatNumber(summary.all_time_requests) }}</span></span>
              </div>
            </template>
          </DashboardStat>

          <!-- 6. Multimodal (Images & Videos) -->
          <DashboardStat
            icon="i-lucide-image"
            :title="t('admin.phoneAnalytics.kpi.multimodal')"
            :class="corner(5)"
          >
            <template #value>
              <span class="inline-flex items-baseline gap-2">
                <span>{{ t('admin.phoneAnalytics.kpi.imagesUnit', { count: formatNumber(summary.range_image_count) }) }}</span>
                <span class="text-base font-medium text-muted">/</span>
                <span>{{ t('admin.phoneAnalytics.kpi.videosUnit', { count: formatNumber(summary.range_video_count) }) }}</span>
              </span>
            </template>
            <template #sub>
              <span>
                {{
                  t('admin.phoneAnalytics.kpi.boundBreakdown', {
                    chat: formatNumber(summary.chat_bound_users),
                    image: formatNumber(summary.image_bound_users),
                    video: formatNumber(summary.video_bound_users),
                  })
                }}
              </span>
            </template>
          </DashboardStat>

          <!-- 7. Cloud Storage Usage -->
          <DashboardStat
            icon="i-lucide-hard-drive"
            :title="t('admin.phoneAnalytics.kpi.cloudStorage')"
            :value="formatBytes(summary.total_used_bytes)"
            :class="corner(6)"
          >
            <template #badge>
              <UBadge color="neutral" variant="subtle" size="xs">
                {{ t('admin.phoneAnalytics.kpi.engagedCount', { count: formatNumber(summary.engaged_users) }) }}
              </UBadge>
            </template>
            <template #sub>
              <div class="flex items-center gap-2 pt-0.5">
                <span class="h-1.5 flex-1 overflow-hidden rounded-full bg-elevated">
                  <span
                    class="block h-full rounded-full bg-primary transition-[width] duration-300"
                    :style="{ width: `${storageUsagePercent}%` }"
                  />
                </span>
                <span class="shrink-0 text-dimmed">
                  {{ t('admin.phoneAnalytics.kpi.quotaOf', { quota: formatBytes(summary.total_quota_bytes) }) }}
                </span>
              </div>
            </template>
          </DashboardStat>

          <!-- 8. Storage Revenue -->
          <DashboardStat
            icon="i-lucide-wallet"
            :title="t('admin.phoneAnalytics.kpi.storageRevenue')"
            :value="`¥${formatCny(summary.storage_revenue_cents)}`"
            :class="corner(7)"
          >
            <template #badge>
              <UBadge
                :color="summary.paid_storage_users > 0 ? 'success' : 'neutral'"
                variant="subtle"
                size="xs"
              >
                {{ t('admin.phoneAnalytics.kpi.paidUsers', { count: formatNumber(summary.paid_storage_users) }) }}
              </UBadge>
            </template>
            <template #sub>
              <div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5">
                <span>{{ t('admin.phoneAnalytics.kpi.ordersCount', { count: formatNumber(summary.total_storage_orders) }) }}</span>
                <span class="text-dimmed">
                  {{ t('admin.phoneAnalytics.kpi.rangeRevenue', { amount: formatCny(summary.storage_revenue_range_cents) }) }}
                </span>
              </div>
            </template>
          </DashboardStat>
        </UPageGrid>

        <!-- Trend Chart + Adoption Funnel Row -->
        <div class="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-12">
          <!-- Daily Trend Chart -->
          <DashboardChartCard
            class="lg:col-span-7"
            :title="t('admin.phoneAnalytics.trend.title')"
            :value="trendHeadlineValue"
          >
            <template #subtitle>
              <span class="tabular-nums">
                {{ t('admin.phoneAnalytics.trend.subtitle', { start: startDate, end: endDate }) }}
              </span>
            </template>
            <template #actions>
              <div class="inline-flex flex-wrap items-center gap-0.5 rounded-lg bg-elevated p-0.5 ring-1 ring-inset ring-default">
                <button
                  v-for="tab in trendTabs"
                  :key="tab.key"
                  type="button"
                  class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors"
                  :class="
                    trendMetric === tab.key
                      ? 'bg-default text-highlighted shadow-xs ring-1 ring-default'
                      : 'text-muted hover:text-highlighted'
                  "
                  :data-testid="`phone-trend-tab-${tab.key}`"
                  @click="trendMetric = tab.key"
                >
                  {{ tab.label }}
                </button>
              </div>
            </template>

            <div class="h-72 px-3 pb-4 pt-3 sm:px-5">
              <div
                v-if="overviewLoading && !overview"
                class="h-full w-full animate-pulse motion-reduce:animate-none rounded-lg bg-elevated/60"
              />
              <Line
                v-else-if="trendChartData && hasTrendPoints"
                :data="trendChartData"
                :options="trendChartOptions"
              />
              <div v-else class="flex h-full items-center justify-center text-sm text-muted">
                {{ t('admin.phoneAnalytics.trend.empty') }}
              </div>
            </div>
          </DashboardChartCard>

          <!-- Adoption Funnel + Storage Plan Distribution -->
          <DashboardChartCard
            class="lg:col-span-5"
            :title="t('admin.phoneAnalytics.funnel.title')"
            :value="`${aiConversionRate}%`"
          >
            <template #subtitle>
              <span>{{ t('admin.phoneAnalytics.funnel.subtitle') }}</span>
            </template>

            <div class="flex flex-col gap-5 p-4 sm:p-5">
              <!-- Funnel Bars -->
              <div class="flex flex-col gap-3">
                <div v-for="step in funnelSteps" :key="step.key" class="flex flex-col gap-1.5">
                  <div class="flex items-baseline justify-between gap-2 text-xs">
                    <div class="flex min-w-0 items-center gap-2">
                      <UIcon :name="step.icon" class="size-3.5 shrink-0 text-toned" aria-hidden="true" />
                      <span class="truncate font-medium text-highlighted">{{ step.label }}</span>
                    </div>
                    <div class="flex shrink-0 items-baseline gap-2 tabular-nums">
                      <span class="font-semibold text-highlighted">{{ formatNumber(step.count) }}</span>
                      <span class="w-12 text-right text-muted">{{ step.rate }}%</span>
                    </div>
                  </div>
                  <div class="h-2 w-full overflow-hidden rounded-full bg-elevated">
                    <div
                      class="h-full rounded-full transition-[width] duration-500"
                      :class="step.barClass"
                      :style="{ width: `${step.width}%` }"
                    />
                  </div>
                </div>
              </div>

              <!-- Storage Plans -->
              <div class="border-t border-default pt-4">
                <p class="mb-2.5 text-[11px] font-medium tracking-[0.04em] uppercase text-muted">
                  {{ t('admin.phoneAnalytics.funnel.storagePlansTitle') }}
                </p>
                <div class="grid grid-cols-2 gap-2">
                  <div
                    v-for="plan in normalizedStoragePlans"
                    :key="plan.plan_gb"
                    class="flex items-center justify-between gap-2 rounded-lg bg-elevated/60 px-3 py-2 text-xs ring-1 ring-inset ring-default"
                  >
                    <div class="min-w-0">
                      <p class="font-medium text-highlighted">
                        {{
                          plan.plan_gb === 1
                            ? t('admin.phoneAnalytics.funnel.freePlan', { gb: plan.plan_gb })
                            : t('admin.phoneAnalytics.funnel.paidPlan', { gb: plan.plan_gb })
                        }}
                      </p>
                      <p class="tabular-nums text-dimmed">{{ formatBytes(plan.used_bytes) }}</p>
                    </div>
                    <UBadge :color="plan.plan_gb > 1 && plan.users > 0 ? 'success' : 'neutral'" variant="subtle" size="xs">
                      {{ t('admin.phoneAnalytics.funnel.usersCount', { count: formatNumber(plan.users) }) }}
                    </UBadge>
                  </div>
                </div>
              </div>
            </div>
          </DashboardChartCard>
        </div>

        <!-- Model Usage Breakdown -->
        <DashboardChartCard
          :title="t('admin.phoneAnalytics.models.title')"
          :value="formatNumber(overview?.models.length || 0)"
        >
          <template #subtitle>
            <span>{{ t('admin.phoneAnalytics.models.subtitle') }}</span>
          </template>

          <div v-if="!overview?.models.length" class="px-5 py-10 text-center text-sm text-muted">
            {{ t('admin.phoneAnalytics.models.empty') }}
          </div>
          <div v-else class="overflow-x-auto px-4 pb-4 pt-1 sm:px-5">
            <table class="w-full min-w-[680px] border-separate border-spacing-0 text-left text-xs">
              <thead>
                <tr class="bg-elevated/50 text-[11px] font-medium uppercase tracking-[0.03em] text-muted">
                  <th class="rounded-l-lg border-y border-l border-default px-3 py-2.5">
                    {{ t('admin.phoneAnalytics.models.columns.model') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5">
                    {{ t('admin.phoneAnalytics.models.columns.category') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5 text-right">
                    {{ t('admin.phoneAnalytics.models.columns.users') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5 text-right">
                    {{ t('admin.phoneAnalytics.models.columns.requests') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5 text-right">
                    {{ t('admin.phoneAnalytics.models.columns.tokens') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5 text-right">
                    {{ t('admin.phoneAnalytics.models.columns.cost') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5">
                    {{ t('admin.phoneAnalytics.models.columns.share') }}
                  </th>
                  <th class="rounded-r-lg border-y border-r border-default px-3 py-2.5 text-right">
                    {{ t('admin.phoneAnalytics.models.columns.avgLatency') }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="row in overview.models"
                  :key="`${row.model}-${row.category}`"
                  class="transition-colors hover:bg-muted/40"
                >
                  <td class="border-b border-default px-3 py-2.5 font-mono text-xs font-medium text-highlighted">
                    {{ row.model }}
                  </td>
                  <td class="border-b border-default px-3 py-2.5">
                    <UBadge :color="modelCategoryColor(row.category)" variant="subtle" size="xs">
                      {{ modelCategoryLabel(row.category) }}
                    </UBadge>
                  </td>
                  <td class="border-b border-default px-3 py-2.5 text-right tabular-nums text-toned">
                    {{ formatNumber(row.users) }}
                  </td>
                  <td class="border-b border-default px-3 py-2.5 text-right tabular-nums text-toned">
                    {{ formatNumber(row.requests) }}
                  </td>
                  <td class="border-b border-default px-3 py-2.5 text-right tabular-nums">
                    <div class="font-medium text-highlighted">{{ formatTokens(row.total_tokens) }}</div>
                    <div class="text-[11px] text-dimmed">
                      {{ formatTokens(row.input_tokens) }} / {{ formatTokens(row.output_tokens) }}
                    </div>
                  </td>
                  <td class="border-b border-default px-3 py-2.5 text-right tabular-nums">
                    <div class="font-semibold text-highlighted">${{ formatCost(row.actual_cost) }}</div>
                    <div class="text-[11px] text-dimmed">${{ formatCost(row.total_cost) }}</div>
                  </td>
                  <td class="border-b border-default px-3 py-2.5">
                    <div class="flex items-center gap-2">
                      <span class="h-1.5 w-20 overflow-hidden rounded-full bg-elevated">
                        <span
                          class="block h-full rounded-full bg-primary"
                          :style="{ width: `${modelCostShare(row.actual_cost)}%` }"
                        />
                      </span>
                      <span class="w-10 text-right tabular-nums text-muted">
                        {{ modelCostShare(row.actual_cost).toFixed(1) }}%
                      </span>
                    </div>
                  </td>
                  <td class="border-b border-default px-3 py-2.5 text-right tabular-nums text-muted">
                    {{ row.avg_duration_ms > 0 ? formatDuration(row.avg_duration_ms) : '-' }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </DashboardChartCard>

        <!-- Per-User Detailed Breakdown Table -->
        <UCard
          :ui="{
            root: 'min-w-0 overflow-visible bg-default ring-default dark:shadow-[inset_0_1px_0_rgb(255_255_255/0.035)]',
            header: 'px-4 py-4 sm:px-5',
            body: 'p-0 sm:p-0',
          }"
        >
          <template #header>
            <div class="flex flex-col gap-3">
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div>
                  <div class="flex items-center gap-2">
                    <h2 class="text-sm font-semibold text-highlighted">
                      {{ t('admin.phoneAnalytics.users.title') }}
                    </h2>
                    <UBadge color="neutral" variant="subtle" size="xs">
                      {{ t('admin.phoneAnalytics.users.totalRecords', { count: formatNumber(usersTotal) }) }}
                    </UBadge>
                  </div>
                  <p class="mt-0.5 text-xs text-muted">
                    {{ t('admin.phoneAnalytics.users.subtitle') }}
                  </p>
                </div>

                <!-- Search & Sort Controls -->
                <div class="flex flex-wrap items-center gap-2">
                  <UInput
                    v-model="searchQuery"
                    size="sm"
                    icon="i-lucide-search"
                    :placeholder="t('admin.phoneAnalytics.users.searchPlaceholder')"
                    class="w-56 sm:w-64"
                    data-testid="phone-users-search"
                  >
                    <template v-if="searchQuery" #trailing>
                      <UButton
                        color="neutral"
                        variant="link"
                        size="xs"
                        icon="i-lucide-x"
                        :padded="false"
                        @click="clearSearch"
                      />
                    </template>
                  </UInput>

                  <select
                    v-model="sortBy"
                    aria-label="Sort by"
                    class="h-8 rounded-lg bg-elevated/70 px-2.5 text-xs font-medium text-highlighted ring-1 ring-inset ring-default focus:ring-2 focus:ring-primary focus:outline-none"
                    data-testid="phone-users-sort"
                    @change="onSortControlChange"
                  >
                    <option v-for="opt in sortOptions" :key="opt.value" :value="opt.value">
                      {{ opt.label }}
                    </option>
                  </select>

                  <UButton
                    color="neutral"
                    variant="outline"
                    size="sm"
                    :icon="sortOrder === 'desc' ? 'i-lucide-arrow-down-wide-narrow' : 'i-lucide-arrow-up-narrow-wide'"
                    data-testid="phone-users-sort-dir"
                    @click="toggleSortOrder"
                  />
                </div>
              </div>

              <!-- Stage Filter Pills -->
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  v-for="pill in stageFilterOptions"
                  :key="pill.value"
                  type="button"
                  class="inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium transition-colors ring-1 ring-inset"
                  :class="
                    stageFilter === pill.value
                      ? 'bg-primary/10 text-primary ring-primary/30'
                      : 'bg-elevated/50 text-muted ring-default hover:bg-elevated hover:text-highlighted'
                  "
                  :data-testid="`phone-stage-${pill.value}`"
                  @click="selectStage(pill.value)"
                >
                  <span>{{ pill.label }}</span>
                </button>
              </div>
            </div>
          </template>

          <!-- Users Error -->
          <div v-if="usersError" class="p-4 sm:p-5">
            <UAlert
              role="alert"
              color="error"
              variant="subtle"
              icon="i-lucide-circle-alert"
              :title="t('admin.phoneAnalytics.usersLoadFailed')"
              :description="usersError"
            >
              <template #actions>
                <UButton color="neutral" variant="outline" size="xs" @click="loadUsers">
                  {{ t('admin.phoneAnalytics.retry') }}
                </UButton>
              </template>
            </UAlert>
          </div>

          <!-- Users Table -->
          <div v-else class="relative overflow-x-auto px-4 pb-2 pt-3 sm:px-5">
            <div
              v-if="showUsersLoading"
              class="flex flex-col gap-2 py-2"
              role="status"
              aria-busy="true"
              :aria-label="t('common.loading')"
            >
              <div
                v-for="i in 5"
                :key="i"
                class="h-12 animate-pulse motion-reduce:animate-none rounded-lg bg-elevated/60"
              />
            </div>

            <div
              v-else-if="!userItems.length"
              class="py-12 text-center text-sm text-muted"
              data-testid="phone-users-empty"
            >
              {{ t('admin.phoneAnalytics.users.empty') }}
            </div>

            <table
              v-else
              class="w-full min-w-[980px] border-separate border-spacing-0 text-left text-xs"
              data-testid="phone-users-table"
            >
              <thead>
                <tr class="bg-elevated/50 text-[11px] font-medium uppercase tracking-[0.03em] text-muted">
                  <th class="rounded-l-lg border-y border-l border-default px-3 py-2.5">
                    {{ t('admin.phoneAnalytics.users.columns.user') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5 text-right">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 uppercase hover:text-highlighted"
                      @click="clickColumnSort('total_tokens')"
                    >
                      <span>{{ t('admin.phoneAnalytics.users.columns.tokens') }}</span>
                      <UIcon
                        v-if="sortBy === 'total_tokens'"
                        :name="sortOrder === 'desc' ? 'i-lucide-chevron-down' : 'i-lucide-chevron-up'"
                        class="size-3"
                      />
                    </button>
                  </th>
                  <th class="border-y border-default px-3 py-2.5 text-right">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 uppercase hover:text-highlighted"
                      @click="clickColumnSort('actual_cost')"
                    >
                      <span>{{ t('admin.phoneAnalytics.users.columns.cost') }}</span>
                      <UIcon
                        v-if="sortBy === 'actual_cost'"
                        :name="sortOrder === 'desc' ? 'i-lucide-chevron-down' : 'i-lucide-chevron-up'"
                        class="size-3"
                      />
                    </button>
                  </th>
                  <th class="border-y border-default px-3 py-2.5 text-right">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 uppercase hover:text-highlighted"
                      @click="clickColumnSort('requests')"
                    >
                      <span>{{ t('admin.phoneAnalytics.users.columns.requests') }}</span>
                      <UIcon
                        v-if="sortBy === 'requests'"
                        :name="sortOrder === 'desc' ? 'i-lucide-chevron-down' : 'i-lucide-chevron-up'"
                        class="size-3"
                      />
                    </button>
                  </th>
                  <th class="border-y border-default px-3 py-2.5">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 uppercase hover:text-highlighted"
                      @click="clickColumnSort('used_bytes')"
                    >
                      <span>{{ t('admin.phoneAnalytics.users.columns.storage') }}</span>
                      <UIcon
                        v-if="sortBy === 'used_bytes'"
                        :name="sortOrder === 'desc' ? 'i-lucide-chevron-down' : 'i-lucide-chevron-up'"
                        class="size-3"
                      />
                    </button>
                  </th>
                  <th class="border-y border-default px-3 py-2.5">
                    {{ t('admin.phoneAnalytics.users.columns.models') }}
                  </th>
                  <th class="border-y border-default px-3 py-2.5">
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 uppercase hover:text-highlighted"
                      @click="clickColumnSort('last_call_at')"
                    >
                      <span>{{ t('admin.phoneAnalytics.users.columns.activity') }}</span>
                      <UIcon
                        v-if="sortBy === 'last_call_at'"
                        :name="sortOrder === 'desc' ? 'i-lucide-chevron-down' : 'i-lucide-chevron-up'"
                        class="size-3"
                      />
                    </button>
                  </th>
                  <th class="rounded-r-lg border-y border-r border-default px-3 py-2.5 text-right">
                    {{ t('admin.phoneAnalytics.users.columns.actions') }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="user in userItems"
                  :key="user.user_id"
                  class="transition-colors hover:bg-muted/40"
                  :data-testid="`phone-user-row-${user.user_id}`"
                >
                  <!-- User Info -->
                  <td class="border-b border-default px-3 py-3 align-top">
                    <div class="flex flex-col gap-1">
                      <div class="flex flex-wrap items-center gap-1.5">
                        <span class="font-medium text-highlighted">{{ user.email }}</span>
                        <UBadge v-if="user.role === 'admin'" color="warning" variant="subtle" size="xs">
                          {{ t('admin.phoneAnalytics.users.adminBadge') }}
                        </UBadge>
                        <UBadge :color="stageBadgeColor(user.stage)" variant="subtle" size="xs">
                          {{ t(`admin.phoneAnalytics.users.stageLabels.${user.stage}`) }}
                        </UBadge>
                      </div>
                      <div class="flex flex-wrap items-center gap-x-2 text-[11px] tabular-nums text-dimmed">
                        <span>#{{ user.user_id }}</span>
                        <span v-if="user.username">{{ user.username }}</span>
                        <span>{{ t('admin.phoneAnalytics.users.balancePrefix', { value: formatCost(user.balance) }) }}</span>
                      </div>
                    </div>
                  </td>

                  <!-- Tokens -->
                  <td class="border-b border-default px-3 py-3 text-right align-top tabular-nums">
                    <div class="font-semibold text-highlighted">
                      {{ formatTokens(user.total_tokens) }}
                    </div>
                    <div v-if="user.total_tokens > 0" class="mt-0.5 text-[11px] text-dimmed">
                      {{ t('admin.phoneAnalytics.kpi.inputShort') }} {{ formatTokens(user.input_tokens) }}
                      · {{ t('admin.phoneAnalytics.kpi.outputShort') }} {{ formatTokens(user.output_tokens) }}
                      <template v-if="user.cache_creation_tokens + user.cache_read_tokens > 0">
                        · {{ t('admin.phoneAnalytics.kpi.cacheShort') }}
                        {{ formatTokens(user.cache_creation_tokens + user.cache_read_tokens) }}
                      </template>
                    </div>
                    <div v-else class="mt-0.5 text-[11px] text-dimmed">-</div>
                  </td>

                  <!-- Spend -->
                  <td class="border-b border-default px-3 py-3 text-right align-top tabular-nums">
                    <div
                      class="font-semibold"
                      :class="user.actual_cost > 0 ? 'text-highlighted' : 'text-dimmed'"
                    >
                      ${{ formatCost(user.actual_cost) }}
                    </div>
                    <div v-if="user.total_cost > 0" class="mt-0.5 text-[11px] text-dimmed">
                      {{ t('admin.phoneAnalytics.kpi.standardCost') }} ${{ formatCost(user.total_cost) }}
                    </div>
                    <div v-if="user.storage_spent_cents > 0" class="mt-1">
                      <UBadge color="success" variant="subtle" size="xs">
                        {{ t('admin.phoneAnalytics.users.storageSpent', { amount: formatCny(user.storage_spent_cents) }) }}
                      </UBadge>
                    </div>
                  </td>

                  <!-- Requests & Media -->
                  <td class="border-b border-default px-3 py-3 text-right align-top tabular-nums">
                    <div class="font-medium text-highlighted">{{ formatNumber(user.requests) }}</div>
                    <div class="mt-1 flex flex-wrap justify-end gap-1">
                      <UBadge v-if="user.image_count > 0" color="info" variant="subtle" size="xs">
                        {{ t('admin.phoneAnalytics.kpi.imagesUnit', { count: formatNumber(user.image_count) }) }}
                      </UBadge>
                      <UBadge v-if="user.video_count > 0" color="primary" variant="subtle" size="xs">
                        {{ t('admin.phoneAnalytics.kpi.videosUnit', { count: formatNumber(user.video_count) }) }}
                      </UBadge>
                    </div>
                    <div v-if="user.avg_duration_ms > 0" class="mt-0.5 text-[11px] text-dimmed">
                      {{ formatDuration(user.avg_duration_ms) }}
                    </div>
                  </td>

                  <!-- Storage & Sync -->
                  <td class="border-b border-default px-3 py-3 align-top tabular-nums">
                    <div class="flex items-center justify-between gap-2 text-highlighted">
                      <span class="font-medium">{{ formatBytes(user.used_bytes) }}</span>
                      <span class="text-[11px] text-dimmed">/ {{ user.plan_gb }} GB</span>
                    </div>
                    <div class="mt-1 h-1.5 w-28 overflow-hidden rounded-full bg-elevated">
                      <div
                        class="h-full rounded-full bg-primary/80"
                        :style="{ width: `${userStoragePercent(user.used_bytes, user.plan_gb)}%` }"
                      />
                    </div>
                    <div class="mt-1 flex flex-wrap items-center gap-x-2 text-[11px] text-dimmed">
                      <span>{{ t('admin.phoneAnalytics.users.syncRev', { count: formatNumber(user.revision) }) }}</span>
                      <span v-if="user.paid_until && isFuture(user.paid_until)" class="text-success">
                        {{ t('admin.phoneAnalytics.users.paidUntil', { date: formatDateOnly(user.paid_until) }) }}
                      </span>
                    </div>
                  </td>

                  <!-- Configured Models -->
                  <td class="border-b border-default px-3 py-3 align-top">
                    <div class="flex max-w-[210px] flex-col gap-1">
                      <span
                        v-if="user.chat_model"
                        class="truncate rounded bg-elevated/80 px-1.5 py-0.5 font-mono text-[11px] text-highlighted ring-1 ring-inset ring-default"
                        :title="user.chat_model"
                      >
                        {{ user.chat_model }}
                      </span>
                      <span
                        v-if="user.image_model"
                        class="truncate rounded bg-info/10 px-1.5 py-0.5 font-mono text-[11px] text-info ring-1 ring-inset ring-info/20"
                        :title="user.image_model"
                      >
                        {{ user.image_model }}
                      </span>
                      <span
                        v-if="user.video_model"
                        class="truncate rounded bg-primary/10 px-1.5 py-0.5 font-mono text-[11px] text-primary ring-1 ring-inset ring-primary/20"
                        :title="user.video_model"
                      >
                        {{ user.video_model }}
                      </span>
                      <span
                        v-if="!user.chat_model && !user.image_model && !user.video_model"
                        class="text-[11px] text-dimmed"
                      >
                        {{ t('admin.phoneAnalytics.users.noModel') }}
                      </span>
                    </div>
                  </td>

                  <!-- Activity -->
                  <td class="border-b border-default px-3 py-3 align-top tabular-nums text-[11px]">
                    <div class="text-highlighted">
                      <span class="text-muted">{{ t('admin.phoneAnalytics.users.lastCall') }}:</span>
                      {{ user.last_call_at ? formatDateTime(user.last_call_at) : t('admin.phoneAnalytics.users.neverCalled') }}
                    </div>
                    <div class="mt-0.5 text-dimmed">
                      <span class="text-muted">{{ t('admin.phoneAnalytics.users.lastSeen') }}:</span>
                      {{ formatDateTime(user.last_seen_at) }}
                    </div>
                  </td>

                  <!-- Actions -->
                  <td class="border-b border-default px-3 py-3 text-right align-top">
                    <UButton
                      color="neutral"
                      variant="ghost"
                      size="xs"
                      icon="i-lucide-external-link"
                      @click="goToUserUsage(user.user_id)"
                    >
                      {{ t('admin.phoneAnalytics.users.viewUsageLogs') }}
                    </UButton>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>

          <!-- Pagination Footer -->
          <div
            v-if="usersTotal > 0"
            class="flex flex-wrap items-center justify-between gap-3 border-t border-default px-4 py-3 text-xs text-muted sm:px-5"
          >
            <div class="flex items-center gap-2">
              <select
                v-model.number="pageSize"
                aria-label="Page size"
                class="h-7 rounded-md bg-elevated/70 px-2 text-xs text-highlighted ring-1 ring-inset ring-default focus:outline-none"
                @change="onPageSizeChange"
              >
                <option :value="20">{{ t('admin.phoneAnalytics.users.perPage', { size: 20 }) }}</option>
                <option :value="50">{{ t('admin.phoneAnalytics.users.perPage', { size: 50 }) }}</option>
                <option :value="100">{{ t('admin.phoneAnalytics.users.perPage', { size: 100 }) }}</option>
              </select>
              <span class="tabular-nums">
                {{ t('admin.phoneAnalytics.users.pageInfo', { page, pages: Math.max(usersPages, 1) }) }}
              </span>
            </div>

            <div class="flex items-center gap-1.5">
              <UButton
                color="neutral"
                variant="outline"
                size="xs"
                icon="i-lucide-chevron-left"
                :disabled="page <= 1 || usersLoading"
                @click="goToPage(page - 1)"
              />
              <UButton
                color="neutral"
                variant="outline"
                size="xs"
                icon="i-lucide-chevron-right"
                :disabled="page >= usersPages || usersLoading"
                @click="goToPage(page + 1)"
              />
            </div>
          </div>
        </UCard>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Tooltip,
  Legend,
  Filler,
  type ChartData,
  type ChartOptions,
} from 'chart.js'
import { Line } from 'vue-chartjs'

import AppLayout from '@/components/layout/AppLayout.vue'
import DashboardStat from '@/components/dashboard/DashboardStat.vue'
import DashboardChartCard from '@/components/dashboard/DashboardChartCard.vue'
import { statCorners, statGridClass } from '@/components/dashboard/dashboardUi'
import { chartTooltipStyle, useChartTheme } from '@/components/charts/chartTheme'
import { useDelayedLoading } from '@/composables/useDelayedLoading'
import { getViewCache, setViewCache } from '@/utils/viewCache'
import { adminAPI } from '@/api/admin'
import type {
  PhoneAdminOverview,
  PhoneAdminStoragePlan,
  PhoneAdminUserItem,
  PhoneUserSortBy,
  PhoneUserStage,
  PhoneUserStageFilter,
} from '@/api/admin/phone'

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend, Filler)

type PresetKey = 'today' | '7d' | '30d' | '90d' | '365d' | 'custom'
type TrendMetric = 'cost' | 'tokens' | 'users' | 'requests'

const CACHE_KEY = 'admin.phoneAnalytics.v1'
const PHONE_GB_BYTES = 1_000_000_000

const { t } = useI18n()
const router = useRouter()
const chartTheme = useChartTheme()

function formatLocalISODate(date: Date): string {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

function getDateDaysAgo(days: number): string {
  const d = new Date()
  d.setDate(d.getDate() - days)
  return formatLocalISODate(d)
}

const todayDate = formatLocalISODate(new Date())
const browserTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai'

const activePreset = ref<PresetKey>('30d')
const startDate = ref(getDateDaysAgo(29))
const endDate = ref(todayDate)
const excludeAdmins = ref(false)
const trendMetric = ref<TrendMetric>('cost')

const overview = ref<PhoneAdminOverview | null>(null)
const overviewLoading = ref(false)
const overviewError = ref<string | null>(null)

const userItems = ref<PhoneAdminUserItem[]>([])
const usersTotal = ref(0)
const usersPages = ref(0)
const usersLoading = ref(false)
const usersError = ref<string | null>(null)

const searchQuery = ref('')
const stageFilter = ref<PhoneUserStageFilter>('all')
const sortBy = ref<PhoneUserSortBy>('actual_cost')
const sortOrder = ref<'asc' | 'desc'>('desc')
const page = ref(1)
const pageSize = ref(20)

const showInitialSkeleton = useDelayedLoading(computed(() => overviewLoading.value && !overview.value))
const showUsersLoading = useDelayedLoading(computed(() => usersLoading.value && userItems.value.length === 0))
const isRefreshing = computed(() => overviewLoading.value || usersLoading.value)

let overviewSeq = 0
let usersSeq = 0
let searchDebounceTimer: ReturnType<typeof setTimeout> | null = null

const corner = (index: number) => statCorners(index, 8, 4)

const datePresets = computed(() => [
  { key: 'today' as PresetKey, label: t('admin.phoneAnalytics.presets.today') },
  { key: '7d' as PresetKey, label: t('admin.phoneAnalytics.presets.last7d') },
  { key: '30d' as PresetKey, label: t('admin.phoneAnalytics.presets.last30d') },
  { key: '90d' as PresetKey, label: t('admin.phoneAnalytics.presets.last90d') },
  { key: '365d' as PresetKey, label: t('admin.phoneAnalytics.presets.last365d') },
])

const trendTabs = computed(() => [
  { key: 'cost' as TrendMetric, label: t('admin.phoneAnalytics.trend.tabs.cost') },
  { key: 'tokens' as TrendMetric, label: t('admin.phoneAnalytics.trend.tabs.tokens') },
  { key: 'users' as TrendMetric, label: t('admin.phoneAnalytics.trend.tabs.users') },
  { key: 'requests' as TrendMetric, label: t('admin.phoneAnalytics.trend.tabs.requests') },
])

const stageFilterOptions = computed(() => [
  { value: 'all' as PhoneUserStageFilter, label: t('admin.phoneAnalytics.users.stages.all') },
  { value: 'active_ai' as PhoneUserStageFilter, label: t('admin.phoneAnalytics.users.stages.active_ai') },
  { value: 'engaged' as PhoneUserStageFilter, label: t('admin.phoneAnalytics.users.stages.engaged') },
  { value: 'browsing' as PhoneUserStageFilter, label: t('admin.phoneAnalytics.users.stages.browsing') },
  { value: 'paid_storage' as PhoneUserStageFilter, label: t('admin.phoneAnalytics.users.stages.paid_storage') },
])

const sortOptions = computed(() => [
  { value: 'actual_cost' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.actual_cost') },
  { value: 'total_tokens' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.total_tokens') },
  { value: 'requests' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.requests') },
  { value: 'used_bytes' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.used_bytes') },
  { value: 'revision' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.revision') },
  { value: 'last_call_at' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.last_call_at') },
  { value: 'last_seen_at' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.last_seen_at') },
  { value: 'created_at' as PhoneUserSortBy, label: t('admin.phoneAnalytics.users.sortBy.created_at') },
])

const summary = computed(() => overview.value?.summary ?? null)

const rangeCacheTokens = computed(() => {
  if (!summary.value) return 0
  return summary.value.range_cache_creation_tokens + summary.value.range_cache_read_tokens
})

const aiConversionRate = computed(() => {
  if (!summary.value || summary.value.total_users <= 0) return '0.0'
  return ((summary.value.ai_caller_users / summary.value.total_users) * 100).toFixed(1)
})

const rangeArpu = computed(() => {
  if (!summary.value || summary.value.active_ai_users_in_range <= 0) return 0
  return summary.value.range_actual_cost / summary.value.active_ai_users_in_range
})

const storageUsagePercent = computed(() => {
  if (!summary.value || summary.value.total_quota_bytes <= 0) return 0
  const pct = (summary.value.total_used_bytes / summary.value.total_quota_bytes) * 100
  return Math.min(100, Math.max(pct > 0 ? 2 : 0, pct))
})

const funnelSteps = computed(() => {
  const f = overview.value?.funnel
  if (!f) return []
  const base = Math.max(f.entered_users, 1)
  const items = [
    { key: 'entered', icon: 'i-lucide-door-open', label: t('admin.phoneAnalytics.funnel.steps.entered'), count: f.entered_users, barClass: 'bg-primary' },
    { key: 'edited', icon: 'i-lucide-pencil-line', label: t('admin.phoneAnalytics.funnel.steps.edited'), count: f.edited_users, barClass: 'bg-info' },
    { key: 'boundGroup', icon: 'i-lucide-link-2', label: t('admin.phoneAnalytics.funnel.steps.boundGroup'), count: f.bound_group_users, barClass: 'bg-warning' },
    { key: 'aiCaller', icon: 'i-lucide-sparkles', label: t('admin.phoneAnalytics.funnel.steps.aiCaller'), count: f.ai_caller_users, barClass: 'bg-success' },
    { key: 'paidStorage', icon: 'i-lucide-crown', label: t('admin.phoneAnalytics.funnel.steps.paidStorage'), count: f.paid_storage_users, barClass: 'bg-primary' },
  ]
  return items.map((item) => {
    const rawPct = f.entered_users > 0 ? (item.count / base) * 100 : 0
    return {
      ...item,
      rate: rawPct.toFixed(1),
      width: item.count > 0 ? Math.max(3, Math.min(100, rawPct)) : 0,
    }
  })
})

const normalizedStoragePlans = computed<PhoneAdminStoragePlan[]>(() => {
  const byPlan = new Map<number, PhoneAdminStoragePlan>()
  for (const plan of overview.value?.storage_plans ?? []) {
    byPlan.set(plan.plan_gb, plan)
  }
  return [1, 5, 10, 100].map((gb) => byPlan.get(gb) ?? { plan_gb: gb, users: 0, used_bytes: 0 })
})

const hasTrendPoints = computed(() => (overview.value?.trend?.length ?? 0) > 0)

const trendHeadlineValue = computed(() => {
  if (!summary.value) return '-'
  switch (trendMetric.value) {
    case 'cost':
      return `$${formatCost(summary.value.range_actual_cost)}`
    case 'tokens':
      return formatTokens(summary.value.range_total_tokens)
    case 'users':
      return formatNumber(summary.value.active_ai_users_in_range)
    case 'requests':
    default:
      return formatNumber(summary.value.range_requests)
  }
})

const trendChartData = computed<ChartData<'line'> | null>(() => {
  const points = overview.value?.trend
  if (!points || points.length === 0) return null
  const theme = chartTheme.value
  const labels = points.map((p) => p.date.slice(5))

  if (trendMetric.value === 'cost') {
    return {
      labels,
      datasets: [
        {
          label: t('admin.phoneAnalytics.trend.series.actualCost'),
          data: points.map((p) => Number(p.actual_cost.toFixed(6))),
          borderColor: theme.primary,
          backgroundColor: `${theme.primary}24`,
          fill: true,
          tension: 0.32,
          pointRadius: points.length > 45 ? 0 : 2.5,
          pointHoverRadius: 4,
          borderWidth: 2,
        },
        {
          label: t('admin.phoneAnalytics.trend.series.standardCost'),
          data: points.map((p) => Number(p.total_cost.toFixed(6))),
          borderColor: theme.text,
          backgroundColor: 'transparent',
          borderDash: [4, 4],
          fill: false,
          tension: 0.32,
          pointRadius: 0,
          pointHoverRadius: 3,
          borderWidth: 1.5,
        },
      ],
    }
  }

  if (trendMetric.value === 'tokens') {
    return {
      labels,
      datasets: [
        {
          label: t('admin.phoneAnalytics.trend.series.totalTokens'),
          data: points.map((p) => p.total_tokens),
          borderColor: theme.primary,
          backgroundColor: `${theme.primary}20`,
          fill: true,
          tension: 0.32,
          pointRadius: points.length > 45 ? 0 : 2.5,
          pointHoverRadius: 4,
          borderWidth: 2,
        },
        {
          label: t('admin.phoneAnalytics.trend.series.inputTokens'),
          data: points.map((p) => p.input_tokens),
          borderColor: theme.input,
          backgroundColor: 'transparent',
          fill: false,
          tension: 0.32,
          pointRadius: 0,
          borderWidth: 1.5,
        },
        {
          label: t('admin.phoneAnalytics.trend.series.outputTokens'),
          data: points.map((p) => p.output_tokens),
          borderColor: theme.output,
          backgroundColor: 'transparent',
          fill: false,
          tension: 0.32,
          pointRadius: 0,
          borderWidth: 1.5,
        },
      ],
    }
  }

  if (trendMetric.value === 'users') {
    return {
      labels,
      datasets: [
        {
          label: t('admin.phoneAnalytics.trend.series.activeUsers'),
          data: points.map((p) => p.active_users),
          borderColor: theme.output,
          backgroundColor: `${theme.output}24`,
          fill: true,
          tension: 0.3,
          pointRadius: points.length > 45 ? 0 : 2.5,
          pointHoverRadius: 4,
          borderWidth: 2,
        },
        {
          label: t('admin.phoneAnalytics.trend.series.newUsers'),
          data: points.map((p) => p.new_users),
          borderColor: theme.primary,
          backgroundColor: `${theme.primary}18`,
          fill: true,
          tension: 0.3,
          pointRadius: points.length > 45 ? 0 : 2,
          pointHoverRadius: 4,
          borderWidth: 2,
        },
      ],
    }
  }

  return {
    labels,
    datasets: [
      {
        label: t('admin.phoneAnalytics.trend.series.requests'),
        data: points.map((p) => p.requests),
        borderColor: theme.primary,
        backgroundColor: `${theme.primary}24`,
        fill: true,
        tension: 0.3,
        pointRadius: points.length > 45 ? 0 : 2.5,
        pointHoverRadius: 4,
        borderWidth: 2,
      },
      {
        label: t('admin.phoneAnalytics.trend.series.mediaCount'),
        data: points.map((p) => p.image_count + p.video_count),
        borderColor: theme.cacheCreation,
        backgroundColor: 'transparent',
        fill: false,
        tension: 0.3,
        pointRadius: 0,
        pointHoverRadius: 4,
        borderWidth: 1.8,
      },
    ],
  }
})

const trendChartOptions = computed<ChartOptions<'line'>>(() => {
  const theme = chartTheme.value
  return {
    responsive: true,
    maintainAspectRatio: false,
    interaction: {
      mode: 'index',
      intersect: false,
    },
    plugins: {
      legend: {
        position: 'top',
        align: 'end',
        labels: {
          color: theme.text,
          usePointStyle: true,
          pointStyle: 'circle',
          boxWidth: 6,
          boxHeight: 6,
          font: { size: 11 },
        },
      },
      tooltip: {
        ...chartTooltipStyle(theme),
        callbacks: {
          label: (ctx) => {
            const val = Number(ctx.parsed.y ?? 0)
            if (trendMetric.value === 'cost') {
              return ` ${ctx.dataset.label}: $${formatCost(val)}`
            }
            if (trendMetric.value === 'tokens') {
              return ` ${ctx.dataset.label}: ${formatTokens(val)}`
            }
            return ` ${ctx.dataset.label}: ${formatNumber(val)}`
          },
        },
      },
    },
    scales: {
      x: {
        grid: { display: false },
        ticks: {
          color: theme.text,
          maxTicksLimit: 10,
          font: { size: 11 },
        },
      },
      y: {
        beginAtZero: true,
        grid: { color: theme.grid },
        ticks: {
          color: theme.text,
          font: { size: 11 },
          callback: (value) => {
            const num = Number(value)
            if (trendMetric.value === 'cost') return `$${formatCostCompact(num)}`
            if (trendMetric.value === 'tokens') return formatTokens(num)
            return formatNumber(num)
          },
        },
      },
    },
  }
})

function formatNumber(value: number): string {
  return new Intl.NumberFormat('en-US').format(Math.round(value || 0))
}

function formatTokens(value: number): string {
  const n = Number(value || 0)
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2)}B`
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return formatNumber(n)
}

function formatCost(value: number): string {
  const n = Number(value || 0)
  if (n === 0) return '0.0000'
  if (Math.abs(n) < 0.01) return n.toFixed(4)
  if (Math.abs(n) < 100) return n.toFixed(4)
  return n.toFixed(2)
}

function formatCostCompact(value: number): string {
  const n = Number(value || 0)
  if (n === 0) return '0'
  if (Math.abs(n) < 1) return n.toFixed(3)
  return n.toFixed(2)
}

function formatCny(cents: number): string {
  return (Number(cents || 0) / 100).toFixed(2)
}

function formatBytes(bytes: number): string {
  const n = Number(bytes || 0)
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2)} GB`
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)} MB`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)} KB`
  return `${n} B`
}

function formatDuration(ms: number): string {
  const n = Number(ms || 0)
  if (n >= 1000) return `${(n / 1000).toFixed(2)}s`
  return `${Math.round(n)}ms`
}

function formatDateTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}`
}

function formatDateOnly(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

function formatTimeShort(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`
}

function isFuture(iso: string): boolean {
  const d = new Date(iso)
  return !Number.isNaN(d.getTime()) && d.getTime() > Date.now()
}

function userStoragePercent(usedBytes: number, planGB: number): number {
  const quota = Math.max(planGB, 1) * PHONE_GB_BYTES
  const pct = (usedBytes / quota) * 100
  return Math.min(100, Math.max(usedBytes > 0 ? 3 : 0, pct))
}

function modelCostShare(actualCost: number): number {
  const total = summary.value?.range_actual_cost ?? 0
  if (total <= 0) return 0
  return Math.min(100, Math.max(0, (actualCost / total) * 100))
}

function modelCategoryColor(category: string): 'primary' | 'info' | 'success' | 'neutral' {
  if (category === 'image') return 'info'
  if (category === 'video') return 'primary'
  return 'neutral'
}

function modelCategoryLabel(category: string): string {
  if (category === 'image') return t('admin.phoneAnalytics.models.categories.image')
  if (category === 'video') return t('admin.phoneAnalytics.models.categories.video')
  return t('admin.phoneAnalytics.models.categories.chat')
}

function stageBadgeColor(stage: PhoneUserStage): 'success' | 'primary' | 'info' | 'neutral' {
  switch (stage) {
    case 'paid_storage':
      return 'success'
    case 'active_ai':
      return 'primary'
    case 'engaged':
      return 'info'
    default:
      return 'neutral'
  }
}

async function loadOverview(refresh = false) {
  const seq = ++overviewSeq
  overviewLoading.value = true
  overviewError.value = null
  try {
    const data = await adminAPI.phone.getOverview({
      start_date: startDate.value,
      end_date: endDate.value,
      timezone: browserTimezone,
      exclude_admins: excludeAdmins.value,
      refresh: refresh || undefined,
    })
    if (seq !== overviewSeq) return
    overview.value = data
    setViewCache(CACHE_KEY, {
      startDate: startDate.value,
      endDate: endDate.value,
      excludeAdmins: excludeAdmins.value,
      overview: data,
    })
  } catch (err: any) {
    if (seq !== overviewSeq) return
    overviewError.value = err?.message || t('admin.phoneAnalytics.loadFailed')
  } finally {
    if (seq === overviewSeq) {
      overviewLoading.value = false
    }
  }
}

async function loadUsers() {
  const seq = ++usersSeq
  usersLoading.value = true
  usersError.value = null
  try {
    const res = await adminAPI.phone.listUsers({
      start_date: startDate.value,
      end_date: endDate.value,
      timezone: browserTimezone,
      search: searchQuery.value.trim() || undefined,
      stage: stageFilter.value,
      exclude_admins: excludeAdmins.value,
      sort_by: sortBy.value,
      sort_order: sortOrder.value,
      page: page.value,
      page_size: pageSize.value,
    })
    if (seq !== usersSeq) return
    userItems.value = res.items ?? []
    usersTotal.value = res.total ?? 0
    usersPages.value = res.pages ?? 0
  } catch (err: any) {
    if (seq !== usersSeq) return
    usersError.value = err?.message || t('admin.phoneAnalytics.usersLoadFailed')
  } finally {
    if (seq === usersSeq) {
      usersLoading.value = false
    }
  }
}

function reloadAll(refresh = false) {
  page.value = 1
  void Promise.all([loadOverview(refresh), loadUsers()])
}

function handleRefresh() {
  reloadAll(true)
}

function applyPreset(key: PresetKey) {
  activePreset.value = key
  endDate.value = todayDate
  if (key === 'today') {
    startDate.value = todayDate
  } else if (key === '7d') {
    startDate.value = getDateDaysAgo(6)
  } else if (key === '30d') {
    startDate.value = getDateDaysAgo(29)
  } else if (key === '90d') {
    startDate.value = getDateDaysAgo(89)
  } else if (key === '365d') {
    startDate.value = getDateDaysAgo(364)
  }
  reloadAll(false)
}

function onCustomDateChange() {
  activePreset.value = 'custom'
  if (startDate.value > endDate.value) {
    endDate.value = startDate.value
  }
  reloadAll(false)
}

function selectStage(next: PhoneUserStageFilter) {
  if (stageFilter.value === next) return
  stageFilter.value = next
  page.value = 1
  void loadUsers()
}

function onSortControlChange() {
  page.value = 1
  void loadUsers()
}

function toggleSortOrder() {
  sortOrder.value = sortOrder.value === 'desc' ? 'asc' : 'desc'
  page.value = 1
  void loadUsers()
}

function clickColumnSort(col: PhoneUserSortBy) {
  if (sortBy.value === col) {
    sortOrder.value = sortOrder.value === 'desc' ? 'asc' : 'desc'
  } else {
    sortBy.value = col
    sortOrder.value = 'desc'
  }
  page.value = 1
  void loadUsers()
}

function clearSearch() {
  searchQuery.value = ''
}

function goToPage(nextPage: number) {
  if (nextPage < 1 || nextPage > usersPages.value) return
  page.value = nextPage
  void loadUsers()
}

function onPageSizeChange() {
  page.value = 1
  void loadUsers()
}

function goToUserUsage(userId: number) {
  void router.push({
    path: '/admin/usage',
    query: {
      user_id: String(userId),
      start_date: startDate.value,
      end_date: endDate.value,
    },
  })
}

watch(excludeAdmins, () => {
  reloadAll(false)
})

watch(searchQuery, () => {
  if (searchDebounceTimer) clearTimeout(searchDebounceTimer)
  searchDebounceTimer = setTimeout(() => {
    page.value = 1
    void loadUsers()
  }, 280)
})

onMounted(() => {
  const cached = getViewCache<{
    startDate: string
    endDate: string
    excludeAdmins: boolean
    overview: PhoneAdminOverview
  }>(CACHE_KEY)
  if (
    cached &&
    cached.startDate === startDate.value &&
    cached.endDate === endDate.value &&
    cached.excludeAdmins === excludeAdmins.value
  ) {
    overview.value = cached.overview
  }
  void Promise.all([loadOverview(false), loadUsers()])
})

onBeforeUnmount(() => {
  if (searchDebounceTimer) clearTimeout(searchDebounceTimer)
})
</script>
