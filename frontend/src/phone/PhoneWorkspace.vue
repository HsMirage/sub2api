<template>
  <div class="mirage" :class="{ 'in-application': screen !== 'home' }">
    <header class="phone-bar">
      <div class="bar-left">
        <RouterLink class="phone-exit" :to="auth.isAdmin ? '/admin/dashboard' : '/dashboard'" aria-label="返回控制台" title="返回控制台">
          <UIcon name="i-lucide-arrow-left" />
        </RouterLink>
        <button class="phone-brand" type="button" @click="home('inbox')">
          <svg width="32" height="32" viewBox="0 0 36 36" aria-hidden="true">
            <rect width="36" height="36" rx="12" fill="url(#mirage-logo-bg)" />
            <defs>
              <linearGradient id="mirage-logo-bg" x1="0" y1="0" x2="36" y2="36" gradientUnits="userSpaceOnUse">
                <stop stop-color="#2b7df0" />
                <stop offset="1" stop-color="#1557c0" />
              </linearGradient>
            </defs>
            <path d="M7 24L13 11l5 10 5-10 6 13" fill="none" stroke="#fff" stroke-width="2.8" stroke-linecap="round" stroke-linejoin="round" />
            <path d="M26 3.5l1.2 3.3 3.3 1.1-3.3 1.2-1.2 3.4-1.1-3.4-3.4-1.2 3.4-1.1Z" fill="#a3ebff" />
          </svg>
          <span class="brand-name">幻境 <b>MirageAI</b></span>
          <small class="brand-pill">幻境空间</small>
        </button>
      </div>

      <nav class="phone-navigation" aria-label="幻境空间导航">
        <button
          v-for="item in tabs"
          :key="item.id"
          type="button"
          :aria-current="tab === item.id && screen === 'home' ? 'page' : undefined"
          :class="{ chosen: tab === item.id }"
          @click="home(item.id)"
        >
          <i class="mirage-sticker" :class="item.icon" aria-hidden="true" />
          <span>{{ item.label }}</span>
        </button>
      </nav>

      <div class="tools">
        <button
          type="button"
          class="sync"
          :class="{ warning: needsAttention, active: status === 'loading' || status === 'saving' }"
          :title="syncLabel"
          aria-label="云空间"
          @click="panel = 'storage'"
        >
          <UIcon v-if="needsAttention" name="i-lucide-cloud-alert" />
          <span v-else class="sync-dot" :class="status" aria-hidden="true" />
          <span>{{ syncLabel }}</span>
        </button>
        <button
          type="button"
          class="model-chip"
          :class="{ unconfigured: !state?.model }"
          aria-label="API 设置"
          :title="state?.model ? `当前模型：${state.model}` : 'API 设置'"
          @click="openSettings('chat')"
        >
          <i class="mirage-sticker gear" aria-hidden="true" />
          <span>{{ state?.model || 'API 设置' }}</span>
        </button>
      </div>
    </header>

    <div v-if="failure || !ready" class="stage-status" role="status">
      <div class="stage-card">
        <UIcon :name="failure ? 'i-lucide-cloud-alert' : 'i-lucide-loader-circle'" :class="{ 'animate-spin': !failure }" />
        <p>{{ failure || '正在读取你的云端记录…' }}</p>
        <button v-if="failure" type="button" @click="ready ? reload() : emit('restart')">重新连接</button>
      </div>
    </div>

    <template v-if="ready">
      <div v-if="needsAttention || remoteChange" class="sync-alert" :class="{ danger: status === 'failed' || status === 'quota' }" role="status">
        <UIcon :name="status === 'failed' || status === 'quota' ? 'i-lucide-alert-triangle' : 'i-lucide-cloud-alert'" />
        <span>{{ statusMessage }}</span>
        <button v-if="status === 'quota'" type="button" @click="panel = 'storage'">管理空间</button>
        <button v-if="status === 'conflict'" type="button" @click="resolveConflict">备份本机修改并读取云端</button>
        <button v-else-if="needsAttention" type="button" @click="retry">重试同步</button>
        <button v-else type="button" @click="reload">立即同步</button>
      </div>
    </template>

    <div class="phone-desk" :inert="busy" :class="{ 'is-loading': !ready }">
      <aside class="people">
        <div class="people-head">
          <div class="people-title">
            <h2>{{ tab === 'roles' ? '我的角色' : '消息' }}</h2>
            <span v-if="inbox.length" class="count-badge">{{ inbox.length }}</span>
          </div>
          <div class="people-head-actions">
            <button type="button" class="icon-btn" aria-label="发起群聊" title="发起群聊" @click="navigate('group')">
              <UIcon name="i-lucide-users" />
            </button>
            <button type="button" class="icon-btn accent" aria-label="新建角色" title="新建角色" @click="navigate('new')">
              <UIcon name="i-lucide-square-pen" />
            </button>
          </div>
        </div>

        <label class="search">
          <UIcon name="i-lucide-search" />
          <input v-model.trim="query" aria-label="搜索角色或最近的消息" placeholder="搜索角色或最近的消息">
          <button v-if="query" type="button" class="search-clear" aria-label="清除搜索" @click="query = ''">
            <UIcon name="i-lucide-x" />
          </button>
        </label>

        <div v-if="hasGroups" class="scope-filter" role="group" aria-label="会话筛选">
          <button type="button" :class="{ active: scope === 'all' }" @click="scope = 'all'">全部</button>
          <button type="button" :class="{ active: scope === 'single' }" @click="scope = 'single'">单聊</button>
          <button type="button" :class="{ active: scope === 'group' }" @click="scope = 'group'">群聊</button>
        </div>

        <div class="people-list">
          <button
            v-for="person in results"
            :key="person.id"
            type="button"
            class="person"
            :class="{ selected: active === person.id && screen === 'api-chat-screen' }"
            @click="navigate(tab === 'roles' && !person.group ? 'edit' : 'chat', person.id)"
          >
            <span class="avatar" :class="{ 'is-group': person.group }">
              <img v-if="safeAvatar(person.avatar)" :src="person.avatar" alt="">
              <template v-else>{{ person.name.slice(0, 1) }}</template>
            </span>
            <span class="person-body">
              <span class="person-top">
                <b>{{ person.name }}</b>
                <span v-if="person.pinned" class="pin-dot" title="已置顶" aria-hidden="true" />
                <time>{{ lastTime(person.date) }}</time>
              </span>
              <small>{{ tab === 'roles' ? person.bio || '编辑角色设定' : person.last || person.bio || '开始聊天' }}</small>
            </span>
          </button>

          <p v-if="(query || scope !== 'all') && !results.length" class="people-empty">没有找到相关角色或消息</p>

          <template v-if="!query && !inbox.length">
            <div class="inbox-empty">
              <i class="mirage-sticker letter" aria-hidden="true" />
              <b>还没有会话</b>
              <span>选择右侧伙伴或创建自己的角色</span>
            </div>
            <button type="button" class="add-person" @click="navigate('new')">
              <UIcon name="i-lucide-plus" />新建角色
            </button>
          </template>
        </div>

        <div class="aside-footer">
          <div class="aside-actions">
            <button type="button" @click="navigate('tab', 'profile-page')">
              <i class="mirage-sticker bunny" aria-hidden="true" />我的面具
            </button>
            <button type="button" @click="navigate('screen', 'appearance-screen')">
              <i class="mirage-sticker paint" aria-hidden="true" />外观主题
            </button>
          </div>
          <button type="button" class="usage" @click="panel = 'storage'">
            <span>
              <UIcon name="i-lucide-cloud" />
              <b>云空间</b>
              <small>{{ used }} / {{ state?.plan_gb }} GB</small>
            </span>
            <progress :class="usageTone" :value="state?.used_bytes || 0" :max="(state?.plan_gb || 1) * 1e9" />
          </button>
        </div>
      </aside>

      <main class="workspace">
        <div v-show="screen === 'home'" class="home-body" :class="`tab-${tab}`">
          <!-- 消息 / 首页 -->
          <section v-if="tab === 'inbox'" class="sky">
            <div class="sky-text">
              <div class="sky-eyebrow"><span />幻境 MirageAI</div>
              <h1>幻境空间</h1>
              <div class="sky-date">{{ dateText }}<i />{{ timeText }}</div>
            </div>
            <div class="sky-actions">
              <button type="button" class="sky-cta primary" @click="navigate('new')">
                <UIcon name="i-lucide-plus" />新建角色
              </button>
              <button type="button" class="sky-cta glass" @click="navigate('group')">
                <UIcon name="i-lucide-users" />发起群聊
              </button>
              <button type="button" class="sky-cta glass model" @click="openSettings('chat')">
                <UIcon name="i-lucide-sparkles" />{{ state?.model || '选择聊天模型' }}
              </button>
            </div>
          </section>

          <!-- 角色页顶栏 -->
          <div v-if="tab === 'roles'" class="page-title">
            <div class="page-title-main">
              <h1><i class="mirage-sticker cat" aria-hidden="true" />我的角色</h1>
              <p>管理你创建的角色与群聊，或开启一段新的对话</p>
            </div>
            <div class="page-title-actions">
              <button type="button" class="btn-soft" @click="navigate('group')">
                <UIcon name="i-lucide-users" />发起群聊
              </button>
              <button type="button" class="btn-solid" @click="navigate('new')">
                <UIcon name="i-lucide-plus" />新建角色
              </button>
            </div>
          </div>

          <!-- 最近聊天 (移动端首页) / 我的角色列表 (角色页) -->
          <section v-if="tab !== 'explore' && tab !== 'me' && (inbox.length || tab === 'roles')" class="recent">
            <div class="section-heading">
              <h2>{{ tab === 'roles' ? '已创建角色与群聊' : '最近聊天' }}</h2>
              <button v-if="tab === 'inbox'" type="button" @click="navigate('new')">
                <UIcon name="i-lucide-square-pen" />新建角色
              </button>
            </div>
            <div class="recent-list">
              <div v-for="person in inbox" :key="person.id" class="recent-person">
                <button type="button" class="person" @click="navigate('chat', person.id)">
                  <span class="avatar" :class="{ 'is-group': person.group }">
                    <img v-if="safeAvatar(person.avatar)" :src="person.avatar" alt="">
                    <template v-else>{{ person.name.slice(0, 1) }}</template>
                  </span>
                  <span class="person-body">
                    <span class="person-top">
                      <b>{{ person.name }}</b>
                      <span v-if="person.group" class="role-tag">群聊</span>
                      <time v-if="tab !== 'roles'">{{ lastTime(person.date) }}</time>
                    </span>
                    <small>{{ tab === 'roles' ? person.bio || '开始聊天' : person.last || '开始聊天' }}</small>
                  </span>
                </button>
                <button
                  v-if="tab === 'roles' && !person.group"
                  type="button"
                  class="edit-role"
                  :aria-label="`编辑角色 ${person.name}`"
                  title="编辑角色设定"
                  @click="navigate('edit', person.id)"
                >
                  <UIcon name="i-lucide-pencil" />
                </button>
              </div>
              <button v-if="!inbox.length" type="button" class="add-person" @click="navigate('new')">
                <UIcon name="i-lucide-plus" />填写角色设定，开始第一段对话
              </button>
            </div>
          </section>

          <!-- 遇见新伙伴 -->
          <section v-if="tab === 'inbox' || tab === 'roles'" class="suggestions">
            <div class="section-heading">
              <div>
                <h2>遇见新伙伴</h2>
                <p class="section-sub">点击即可开始对话，也可以完全自定义你的专属角色</p>
              </div>
              <button v-if="tab === 'inbox'" type="button" @click="navigate('new')">
                <UIcon name="i-lucide-plus" />自定义角色
              </button>
            </div>
            <div class="gallery">
              <button v-for="(person, index) in companions" :key="person.id" type="button" class="companion" @click="meet(index)">
                <div class="portrait" :class="`face-${index}`" />
                <div class="identity">
                  <b>{{ person.name }}</b>
                  <span>{{ person.title }}</span>
                </div>
                <span class="companion-go" aria-hidden="true">
                  <UIcon name="i-lucide-arrow-up-right" />
                </span>
              </button>
            </div>
          </section>

          <!-- 首页常用应用 -->
          <section v-if="tab === 'inbox'" class="explore">
            <div class="section-heading">
              <div>
                <h2>常用应用</h2>
                <p class="section-sub">故事世界书、动态广场与角色记忆</p>
              </div>
              <button type="button" @click="home('explore')">
                全部应用<UIcon name="i-lucide-chevron-right" />
              </button>
            </div>
            <div class="app-grid">
              <button v-for="item in quickApps" :key="item.label" type="button" :aria-label="item.label" @click="navigate(item.type, item.id)">
                <span class="app-icon-wrap" :class="item.tone">
                  <i class="mirage-sticker" :class="item.icon" aria-hidden="true" />
                </span>
                <span class="app-copy">
                  <b>{{ item.label }}</b>
                  <small>{{ item.hint }}</small>
                </span>
              </button>
            </div>
          </section>

          <!-- 探索页：按功能分区展示全部应用 -->
          <section v-if="tab === 'explore'" class="explore-hub">
            <div class="page-title">
              <div class="page-title-main">
                <h1><i class="mirage-sticker compass" aria-hidden="true" />探索应用</h1>
                <p>所有剧情创作、社交互动与日常陪伴工具都在这里</p>
              </div>
            </div>
            <div v-for="group in exploreGroups" :key="group.title" class="explore-group">
              <div class="section-heading">
                <div>
                  <h2>{{ group.title }}</h2>
                  <p class="section-sub">{{ group.desc }}</p>
                </div>
              </div>
              <div class="app-grid">
                <button
                  v-for="item in group.items"
                  :key="item.label"
                  type="button"
                  :class="item.tone"
                  :aria-label="item.label"
                  @click="navigate(item.type, item.id)"
                >
                  <i class="mirage-sticker" :class="item.icon" aria-hidden="true" />
                  <b>{{ item.label }}</b>
                  <small>{{ item.hint }}</small>
                </button>
              </div>
            </div>
          </section>

          <!-- 我的页 -->
          <section v-if="tab === 'me'" class="mine">
            <div class="page-title">
              <div class="page-title-main">
                <h1><i class="mirage-sticker bunny" aria-hidden="true" />我的</h1>
                <p>模型配置、云端同步、身份面具与界面外观</p>
              </div>
            </div>

            <div class="profile-card">
              <span class="avatar">{{ (auth.user?.username || '幻').slice(0, 1) }}</span>
              <div class="profile-meta">
                <b>{{ auth.user?.username || '幻境 MirageAI' }}</b>
                <p>{{ state?.model ? `当前聊天模型：${state.model}` : '选择站内分组和模型后即可聊天' }}</p>
                <div class="profile-tags">
                  <span class="tag">{{ imageModeLabel }}</span>
                  <span class="tag">{{ used }} / {{ state?.plan_gb }} GB</span>
                </div>
              </div>
              <button type="button" class="profile-action" @click="openSettings('chat')">
                <UIcon name="i-lucide-sliders-horizontal" />配置模型
              </button>
            </div>

            <div class="mine-grid">
              <div class="mine-group">
                <h3>模型与云端</h3>
                <div class="mine-card">
                  <button type="button" @click="openSettings('chat')">
                    <i class="mirage-sticker gear" aria-hidden="true" />
                    <span class="mine-label"><b>API 设置</b><small>分组、对话模型、发图与剧情视频</small></span>
                    <em class="mine-val">{{ state?.model || '未设置' }}</em>
                    <UIcon name="i-lucide-chevron-right" />
                  </button>
                  <button type="button" @click="panel = 'storage'">
                    <i class="mirage-sticker cloud" aria-hidden="true" />
                    <span class="mine-label"><b>云空间</b><small>跨设备同步状态与扩容套餐</small></span>
                    <em class="mine-val">{{ used }} / {{ state?.plan_gb }} GB</em>
                    <UIcon name="i-lucide-chevron-right" />
                  </button>
                  <button type="button" @click="navigate('screen', 'data-management-screen')">
                    <i class="mirage-sticker jar" aria-hidden="true" />
                    <span class="mine-label"><b>数据管理</b><small>查看分类占用、导出备份与清理</small></span>
                    <UIcon name="i-lucide-chevron-right" />
                  </button>
                  <button type="button" @click="backupFile?.click()">
                    <i class="mirage-sticker letter" aria-hidden="true" />
                    <span class="mine-label"><b>恢复本机冲突备份</b><small>导入此前下载的 JSON 冲突备份</small></span>
                    <UIcon name="i-lucide-chevron-right" />
                  </button>
                </div>
              </div>

              <div class="mine-group">
                <h3>身份与外观</h3>
                <div class="mine-card">
                  <button v-for="item in personal" :key="item.id" type="button" @click="navigate(item.type, item.id)">
                    <i class="mirage-sticker" :class="item.icon" aria-hidden="true" />
                    <span class="mine-label"><b>{{ item.label }}</b><small>{{ item.hint }}</small></span>
                    <UIcon name="i-lucide-chevron-right" />
                  </button>
                </div>
              </div>
            </div>
            <input ref="backupFile" hidden type="file" accept=".json,application/json" @change="importBackup">
          </section>
        </div>

        <iframe
          ref="frame"
          title="幻境空间应用"
          class="application"
          :class="{ 'application-open': screen !== 'home' }"
          src="/phone.html"
          sandbox="allow-scripts allow-downloads allow-modals"
          referrerpolicy="no-referrer"
          @load="connect"
        />
      </main>
    </div>

    <PhoneSettings
      v-if="state && panel"
      :key="`${panel}-${settingsTab}`"
      :api="api"
      :state="state"
      :panel="panel"
      :initial-tab="settingsTab"
      @updated="update"
      @close="panel = null"
      @purchased="retry"
      @manage="panel = null; navigate('screen', 'data-management-screen')"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useAuthStore } from '@/stores'
import { phoneAPI, type PhoneState } from '@/api/phone'
import { PhoneCloud, type CloudStatus, type Row } from './cloud'
import {
  abortUserPhotoJobs,
  attachPhonePhotoWorkspace,
  buildDetachedPhotoRow,
  detachPhonePhotoWorkspace,
  getFailedPhotoSaves,
  getPendingPhotoChatIds,
  persistQueuedPhotoResults,
  retryFailedPhotoSaves,
  submitPhonePhotoJob,
  waitForPendingPhotoSaves,
  type PhonePhotoJobPayload,
  type PhonePhotoWorkspaceSink,
} from './photoJobs'
import { companions, portrait } from './characters'
import { phoneUUID } from './uuid'
import PhoneSettings, { type SettingsTab } from './PhoneSettings.vue'
import '../../phone/stickers.css'

const props = defineProps<{ userId: number }>()
const emit = defineEmits<{ restart: [] }>()
const auth = useAuthStore()

const tabs = [
  { id: 'inbox', icon: 'bubble', label: '消息' },
  { id: 'roles', icon: 'cat', label: '角色' },
  { id: 'explore', icon: 'compass', label: '探索' },
  { id: 'me', icon: 'bunny', label: '我的' },
]

const quickApps = [
  { id: 'worldbook-screen', icon: 'book', label: '世界书', type: 'screen', hint: '写下故事背景', tone: 'tone-mint' },
  { id: 'moments-page', icon: 'camera', label: '动态', type: 'tab', hint: '分享今天的瞬间', tone: 'tone-lilac' },
  { id: 'anniversary-screen', icon: 'date', label: '纪念日', type: 'screen', hint: '记录日子与约定', tone: 'tone-peach' },
  { id: 'memory-viewer-screen', icon: 'jar', label: '记忆', type: 'screen', hint: '翻看角色的记忆', tone: 'tone-sky' },
]

const exploreGroups = [
  {
    title: '故事与记忆',
    desc: '构建世界观设定、珍藏角色核心记忆与重要纪念日',
    items: [
      { id: 'worldbook-screen', icon: 'book', label: '世界书', type: 'screen', hint: '写下故事背景与规则', tone: 'tone-mint' },
      { id: 'memory-viewer-screen', icon: 'jar', label: '记忆瓶', type: 'screen', hint: '翻看与整理角色记忆', tone: 'tone-sky' },
      { id: 'anniversary-screen', icon: 'date', label: '纪念日', type: 'screen', hint: '记录日子与重要约定', tone: 'tone-peach' },
    ],
  },
  {
    title: '社交与互动',
    desc: '和伙伴们刷动态、逛话题论坛、互发短信或开启群聊',
    items: [
      { id: 'moments-page', icon: 'camera', label: '动态', type: 'tab', hint: '分享今天的瞬间', tone: 'tone-lilac' },
      { id: 'forum-screen', icon: 'friends', label: '论坛', type: 'screen', hint: '创建角色话题社区', tone: 'tone-mint' },
      { id: 'messages-screen', icon: 'letter', label: '短信', type: 'screen', hint: '给角色写一封短信', tone: 'tone-sky' },
      { id: 'group', icon: 'chicks', label: '群聊', type: 'group', hint: '邀请多位伙伴一起聊', tone: 'tone-peach' },
    ],
  },
  {
    title: '收藏与生活',
    desc: '重温收藏消息、一起阅读电子书、管理小金库与陪伴记录',
    items: [
      { id: 'favorites', icon: 'star', label: '收藏', type: 'favorites', hint: '重读喜欢的聊天片段', tone: 'tone-peach' },
      { id: 'bookshelf-screen', icon: 'book', label: '书架', type: 'screen', hint: '和角色一起共读好书', tone: 'tone-sky' },
      { id: 'wallet-screen', icon: 'letter', label: '钱包', type: 'screen', hint: '查看转账与虚拟余额', tone: 'tone-mint' },
      { id: 'companion-stats-screen', icon: 'date', label: 'Ta 的陪伴', type: 'screen', hint: '回顾陪伴时长与日历', tone: 'tone-lilac' },
    ],
  },
]

const personal = [
  { id: 'profile-page', label: '面具与个人资料', hint: '身份面具、表情包库与个人空间', icon: 'bunny', type: 'tab' },
  { id: 'appearance-screen', label: '外观与主题', hint: '晴空蓝、蜜桃粉、深夜蓝与装扮', icon: 'paint', type: 'screen' },
  { id: 'display-screen', label: '字体与字号', hint: '调节全局阅读字号与字距', icon: 'book', type: 'screen' },
  { id: 'sound-settings-screen', label: '提示音设置', hint: '自定义消息与来电本地音效', icon: 'letter', type: 'screen' },
  { id: 'settings-screen', label: '更多设置', hint: '全部幻境空间偏好入口', icon: 'compass', type: 'screen' },
]

interface Conversation {
  id: string
  name: string
  avatar?: string
  bio?: string
  last: string
  group: boolean
  pinned: boolean
  date: number
}

const inbox = ref<Conversation[]>([])
const query = ref('')
const scope = ref<'all' | 'single' | 'group'>('all')
const hasGroups = computed(() => inbox.value.some(item => item.group))
const results = computed(() => inbox.value.filter(item => {
  if (scope.value === 'single' && item.group) return false
  if (scope.value === 'group' && !item.group) return false
  if (!query.value) return true
  return `${item.name} ${item.last} ${item.bio || ''}`.toLowerCase().includes(query.value.toLowerCase())
}))

const frame = ref<HTMLIFrameElement>()
const panel = ref<'api' | 'storage' | null>(null)
const settingsTab = ref<SettingsTab>('chat')
function openSettings(tabName: SettingsTab = 'chat') {
  settingsTab.value = tabName
  panel.value = 'api'
}
const tab = ref('inbox')
const screen = ref('home')
const active = ref('')
const ready = ref(false)
const busy = ref(false)
const backupFile = ref<HTMLInputElement>()
const failure = ref('')
const now = ref(new Date())
const timeText = computed(() => now.value.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false }))
const dateText = computed(() => now.value.toLocaleDateString('zh-CN', { month: 'long', day: 'numeric', weekday: 'long' }))
const lastTime = (date: number) => date
  ? new Date(date).toLocaleString('zh-CN', new Date(date).toDateString() === now.value.toDateString()
    ? { hour: '2-digit', minute: '2-digit', hour12: false }
    : { month: 'short', day: 'numeric' })
  : ''
const safeAvatar = (value?: string) => !!value && /^data:image\/(png|jpeg|gif|webp);base64,/.test(value)

const state = ref<PhoneState>()
const used = computed(() => {
  const size = state.value?.used_bytes || 0
  return size < 1e6 ? `${(size / 1e3).toFixed(1)} KB` : size < 1e9 ? `${(size / 1e6).toFixed(1)} MB` : `${(size / 1e9).toFixed(2)} GB`
})
const usageTone = computed(() => {
  const ratio = (state.value?.used_bytes || 0) / ((state.value?.plan_gb || 1) * 1e9)
  if (ratio >= 0.95) return 'danger'
  if (ratio >= 0.8) return 'warn'
  return ''
})
const imageModeLabel = computed(() => {
  const mode = state.value?.image_mode
  if (mode === 'auto') return '发图：允许主动发图'
  if (mode === 'request') return '发图：按要求发图'
  return '发图：已关闭'
})

const status = ref<CloudStatus>('loading')
const remoteChange = ref(false)
const syncLabel = computed(() => ({
  loading: '同步中',
  saving: '保存中',
  synced: '已同步',
  pending: '待同步',
  conflict: '存在冲突',
  quota: '空间不足',
  capacity: '云端空间紧张',
  failed: '本地写入失败',
})[status.value])
const needsAttention = computed(() => !['loading', 'saving', 'synced'].includes(status.value))
const statusMessage = computed(() => {
  if (status.value === 'conflict') return '另一台设备也修改了这条记录。云端原文已保留，本机修改等待处理。'
  if (status.value === 'quota') return '云空间已满，本机新内容还未上传。请清理或升级后重试。'
  if (status.value === 'capacity') return '服务器剩余空间不足，新增内容暂存在本机。无需升级个人套餐，请稍后重试。'
  if (status.value === 'failed') return '无法保存更改，请保留此页面并检查设备存储空间。'
  if (status.value === 'pending') return '修改保留在本机，恢复连接后将继续同步。'
  return '其他设备已更新记录。'
})

const controller = new AbortController()
const api = phoneAPI(props.userId, controller.signal)
const photoDeliveryKey = (chatId: string, requestId: string) => JSON.stringify([chatId, `photo-${requestId}`])
const pendingPhotoDeliveries = new Map<string, { job: PhonePhotoJobPayload; image: string; sent: boolean; persisted: boolean }>()
async function persistHostPhotoCopy(job: PhonePhotoJobPayload, image: string): Promise<boolean> {
  if (!job.chat_id || !job.request_id || !/^data:image\/(?:png|jpeg|webp);base64,/.test(image)) return false
  try {
    return await cloud.persistRowLocallyIfAbsent(buildDetachedPhotoRow(job, image))
  } catch {
    return false
  }
}
const photoWorkspaceSink: PhonePhotoWorkspaceSink = {
  onPendingChange(chatIds) {
    if (ready.value && !controller.signal.aborted) post('pending-photos', chatIds)
  },
  onDetachedResult(job, image) {
    if (controller.signal.aborted) return
    const key = photoDeliveryKey(job.chat_id, job.request_id)
    const entry = { job, image, sent: false, persisted: false }
    // Persist immediately to host IndexedDB before/alongside iframe delivery so page reload never loses the photo.
    pendingPhotoDeliveries.set(key, entry)
    void persistHostPhotoCopy(job, image).then(saved => {
      if (saved) entry.persisted = true
      if (controller.signal.aborted) return
      if (ready.value && !entry.sent) {
        entry.sent = true
        post('photo-result', {
          chat_id: job.chat_id,
          request_id: job.request_id,
          prompt: job.prompt,
          image,
        })
      }
      if (entry.persisted && entry.sent) pendingPhotoDeliveries.delete(key)
    })
  },
  onSettled() {
    if (ready.value && !controller.signal.aborted) void checkUpdates(true)
  },
  onSaveFailed(message) {
    if (!controller.signal.aborted) failure.value = message
  },
}
let port: MessagePort | undefined
let restored: (() => void) | undefined
let timer: ReturnType<typeof setInterval>
let startup: ReturnType<typeof setTimeout>
let latest = 0
let waiting: { id: string; finish: (error?: string) => void } | undefined

function post(type: string, payload?: unknown, transfer?: ArrayBuffer[]) {
  if (transfer?.length) port?.postMessage({ type, payload }, transfer)
  else port?.postMessage({ type, payload })
}
function phoneConfig(next: PhoneState) {
  return {
    group_id: next.group_id, model: next.model, temperature: next.temperature,
    image_group_id: next.image_group_id, image_model: next.image_model, image_mode: next.image_mode,
    image_daily_limit: next.image_daily_limit, image_used_today: next.image_used_today,
    video_group_id: next.video_group_id || 0, video_model: next.video_model || '',
  }
}
function update(next: PhoneState) {
  state.value = next
  post('config', phoneConfig(next))
}

const cloud = new PhoneCloud(props.userId, api, value => { status.value = value }, next => {
  if (!state.value) return
  if (next.revision > latest + Object.keys((next as PhoneState & { written: object }).written).length) remoteChange.value = true
  latest = next.revision
  state.value = {
    ...state.value,
    revision: next.revision,
    used_bytes: next.used_bytes,
    plan_gb: next.plan_gb,
    paid_until: next.paid_until,
    plan_version: next.plan_version,
    plans: next.plans,
  }
})

async function restore(rows: Row[]) {
  return new Promise<void>(resolve => { restored = resolve; post('restore', rows) })
}

async function connect() {
  if (!frame.value?.contentWindow || controller.signal.aborted) return
  if (port) { ready.value = false; failure.value = '幻境空间页面已重新载入，请重新连接。'; return }
  const channel = new MessageChannel()
  port = channel.port1
  port.onmessage = async ({ data: { type, payload } }) => {
    if (controller.signal.aborted || props.userId !== auth.user?.id) return
    if (type === 'connected') {
      try {
        await waitForPendingPhotoSaves(props.userId)
        const remainingFailed = await retryFailedPhotoSaves(props.userId)
        if (controller.signal.aborted || props.userId !== auth.user?.id) return
        if (remainingFailed.length > 0) {
          failure.value = `有 ${remainingFailed.length} 张后台生成的图片尚未保存到本机，请清理存储空间后重试。`
        }
        attachPhonePhotoWorkspace(props.userId, photoWorkspaceSink)
        const initial = await api.state()
        latest = initial.revision
        state.value = initial
        await cloud.open(restore)
        if (controller.signal.aborted || props.userId !== auth.user?.id || !state.value) return
        post('start', phoneConfig(state.value))
      } catch { failure.value = '未能读取云端数据，请检查网络后重试。' }
    } else if (type === 'restored') { restored?.(); restored = undefined }
    else if (type === 'flushed' && waiting && payload?.id === waiting.id) waiting.finish(payload.error)
    else if (type === 'ready') {
      ready.value = true
      if (!getFailedPhotoSaves(props.userId).length) failure.value = ''
      clearTimeout(startup)
      post('pending-photos', getPendingPhotoChatIds(props.userId))
      for (const [key, entry] of [...pendingPhotoDeliveries.entries()]) {
        if (!entry.sent) {
          entry.sent = true
          post('photo-result', {
            chat_id: entry.job.chat_id,
            request_id: entry.job.request_id,
            prompt: entry.job.prompt,
            image: entry.image,
          })
        }
        if (entry.persisted && entry.sent) pendingPhotoDeliveries.delete(key)
      }
    }
    else if (type === 'error') failure.value = String(payload)
    else if (type === 'changes' && Array.isArray(payload)) {
      const confirmedKeys = payload
        .filter((row: Row) => row[0] === 'chatMessages' && typeof row[1] === 'string' && row[2] != null && pendingPhotoDeliveries.has(row[1]))
        .map((row: Row) => row[1] as string)
      const persisted = cloud.enqueue(payload)
      if (confirmedKeys.length > 0) {
        void persisted.then(ok => {
          if (!ok) return
          for (const key of confirmedKeys) pendingPhotoDeliveries.delete(key)
        })
      }
    }
    else if (type === 'settings') openSettings(payload?.tab === 'image' || payload?.tab === 'video' ? payload.tab : 'chat')
    else if (type === 'storage') panel.value = 'storage'
    else if (type === 'reload') void reload()
    else if (type === 'active') active.value = payload
    else if (type === 'inbox-tab') tab.value = 'inbox'
    else if (type === 'screen') {
      screen.value = payload.screen
      if (payload.screen === 'api-chat-screen') tab.value = 'inbox'
    } else if (type === 'inbox' && Array.isArray(payload)) {
      inbox.value = payload.sort((a, b) => Number(b.pinned) - Number(a.pinned) || b.date - a.date)
    } else if (type === 'read-photo' && state.value) {
      try {
        const data = await cloud.photo(payload.name)
        post('answer', { id: payload.id, data })
      } catch {
        post('answer', { id: payload.id, error: '无法读取这张图片，请检查网络或重新同步。' })
      }
    } else if (type === 'image' && ready.value) {
      try {
        const snapshot = state.value
        if (!snapshot || ['conflict', 'quota', 'capacity', 'failed'].includes(status.value)) {
          throw new Error('请先完成云端同步')
        }
        await cloud.flush()
        const current = state.value ?? snapshot
        if (!controller.signal.aborted && needsAttention.value) throw new Error('请先完成云端同步')
        if (props.userId !== auth.user?.id) return
        if (current.used_bytes >= current.plan_gb * 1e9) throw new Error('空间已满，请先清理或升级后再发图。')
        if (current.image_mode === 'off' || payload.group_id !== current.image_group_id ||
          payload.model !== current.image_model || (current.image_mode === 'request' && payload.trigger !== 'request')) {
          throw new Error('发图设置已更改，本次已取消。')
        }
        const result = await submitPhonePhotoJob({
          userId: props.userId,
          payload: {
            ...payload,
            chat_group_id: current.group_id,
            chat_model: current.model,
          },
          callerSink: photoWorkspaceSink,
          isSameAccount: () => props.userId === auth.user?.id,
        })
        if (!result.handledByDetachedSink && !controller.signal.aborted) {
          if (!result.skipped && result.image && payload.chat_id && payload.request_id) {
            const deliveredJob = { ...payload, prompt: result.prompt || payload.prompt }
            const key = photoDeliveryKey(payload.chat_id, payload.request_id)
            const entry = { job: deliveredJob, image: result.image, sent: false, persisted: false }
            pendingPhotoDeliveries.set(key, entry)
            const saved = await persistHostPhotoCopy(deliveredJob, result.image)
            if (saved) entry.persisted = true
            if (controller.signal.aborted) return
            entry.sent = true
            if (entry.persisted) pendingPhotoDeliveries.delete(key)
          }
          post('answer', {
            id: payload.id,
            data: { image: result.image, prompt: result.prompt, skipped: result.skipped },
          })
        }
      } catch (err) {
        if (!controller.signal.aborted) {
          post('answer', { id: payload.id, error: (err as { message?: string }).message || '图片没有生成成功，文字消息已保留。' })
        }
      }
    } else if (type === 'video-models' && ready.value) {
      try {
        const models = await api.videoModels()
        post('answer', { id: payload.id, data: { models } })
      } catch (err) {
        post('answer', { id: payload.id, error: (err as { message?: string }).message || '无法拉取视频模型，请检查视频分组设置。' })
      }
    } else if (type === 'video-create' && ready.value) {
      try {
        await cloud.flush()
        if (needsAttention.value || !state.value) throw new Error('请先完成云端同步')
        const current = state.value
        if (!current.video_group_id || payload.group_id !== current.video_group_id) {
          throw new Error('请先在 API 设置的“剧情视频”中选择视频分组和模型。')
        }
        const data = await api.createVideo(payload)
        post('answer', { id: payload.id, data })
      } catch (err) {
        const reason = (err as { reason?: string }).reason
        if (reason === 'PHONE_KEY_UNAVAILABLE' || reason === 'PHONE_VIDEO_MODEL' || reason === 'PHONE_CONFLICT') openSettings('video')
        post('answer', { id: payload.id, error: (err as { message?: string }).message || '视频生成任务提交失败，请稍后重试。' })
      }
    } else if (type === 'video-status' && ready.value) {
      try {
        const data = await api.videoStatus(payload.task_id)
        post('answer', { id: payload.id, data })
      } catch (err) {
        post('answer', { id: payload.id, error: (err as { message?: string }).message || '查询视频进度失败，请稍后重试。' })
      }
    } else if (type === 'video-content' && ready.value) {
      try {
        const { buffer, type: mimeType } = await api.videoContent(payload.task_id)
        post('answer', { id: payload.id, data: { buffer, type: mimeType } }, [buffer])
      } catch (err) {
        post('answer', { id: payload.id, error: (err as { message?: string }).message || '加载生成的视频失败，请稍后重试。' })
      }
    } else if (type === 'chat' && ready.value) {
      try {
        await cloud.flush()
        if (needsAttention.value) throw new Error('请先完成云端同步')
        const data = await api.chat(payload)
        post('answer', { id: payload.id, data })
      } catch (err) {
        const reason = (err as { reason?: string }).reason
        if (reason === 'PHONE_KEY_UNAVAILABLE' || reason === 'PHONE_CONFLICT') openSettings('chat')
        post('answer', { id: payload.id, error: (err as { message?: string }).message || '暂时无法回复，请稍后重试' })
      }
    }
  }
  // The child has a unique opaque origin. Transfer exactly one dedicated port
  // to our own frame; the account session and billing methods stay in the host.
  frame.value.contentWindow.postMessage('mirage-phone', '*', [channel.port2])
}

function navigate(type: string, id?: string) { post('navigate', { type, id }) }
function home(destination: string) {
  tab.value = destination
  if (screen.value !== 'home') navigate('home')
}
async function meet(index: number) {
  const person = companions[index]
  if (inbox.value.some(c => c.id === person.id)) return navigate('chat', person.id)
  const avatar = await portrait(index)
  post('navigate', { type: 'preset', ...person, avatar })
}
async function retry() { await cloud.retry() }
function currentAccount() { return !controller.signal.aborted && props.userId === auth.user?.id }
function flushFrame() {
  return new Promise<void>((resolve, reject) => {
    if (!ready.value || !currentAccount()) return reject(new Error('幻境空间尚未连接'))
    const id = phoneUUID()
    function finish(error?: string) {
      clearTimeout(timeout)
      waiting = undefined
      if (error) reject(new Error(error))
      else resolve()
    }
    const timeout = setTimeout(() => finish('等待本机保存超时，请保留页面并重试。'), 15000)
    waiting = { id, finish }
    post('flush', { id })
  })
}
async function restartAfter(action: () => Promise<boolean>) {
  if (busy.value || !currentAccount()) return
  busy.value = true
  try {
    await flushFrame()
    if (await action() && currentAccount()) emit('restart')
  } catch (error) {
    if (currentAccount()) window.alert(error instanceof Error ? error.message : '同步未完成，请保留页面并重试。')
  } finally {
    busy.value = false
  }
}
function reload() {
  return restartAfter(async () => {
    await cloud.flush()
    return status.value === 'synced'
  })
}
function resolveConflict() {
  return restartAfter(async () => {
    const data = await cloud.backupPending()
    const link = document.createElement('a')
    link.href = URL.createObjectURL(new Blob([JSON.stringify(data)], { type: 'application/json' }))
    link.download = `MirageAI-local-${Date.now()}.json`
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 20000)
    if (!window.confirm('请确认备份已下载，之后可在「我的 → 恢复本机冲突备份」中恢复。继续将放弃已备份的本机修改，读取最新云端记录。')) return false
    await flushFrame()
    await cloud.discardPending()
    return true
  })
}
function importBackup(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  return restartAfter(async () => {
    let data: unknown
    try { data = JSON.parse(await file.text()) }
    catch { throw new Error('无法读取文件，请选择下载的冲突备份。') }
    await cloud.flush()
    if (status.value !== 'synced' || !currentAccount()) throw new Error('请先完成本机同步。')
    if (!window.confirm('恢复会覆盖相同记录，并执行备份中的删除操作。其他记录将保留。继续恢复吗？')) return false
    await cloud.restorePending(data)
    return status.value === 'synced'
  })
}
async function checkUpdates(force = false) {
  now.value = new Date()
  if (!ready.value || (!force && (document.hidden || status.value !== 'synced'))) return
  try {
    const before = state.value
    const next = await api.state()
    if (controller.signal.aborted || !before || before !== state.value || next.revision < before.revision) return
    if (next.revision > latest && status.value === 'synced') remoteChange.value = true
    state.value = next
    if (JSON.stringify(phoneConfig(next)) !== JSON.stringify(phoneConfig(before))) post('config', phoneConfig(next))
  } catch { /* Keep the open conversation while the next explicit write reports sync issues. */ }
}
function whenVisible() { void checkUpdates() }
function online() { if (status.value === 'pending') void retry() }
function flush() { void cloud.flush() }

onMounted(() => {
  startup = setTimeout(() => { if (!ready.value) failure.value = '幻境空间连接超时，请重试。' }, 60000)
  timer = setInterval(checkUpdates, 30000)
  window.addEventListener('online', online)
  window.addEventListener('pagehide', flush)
  document.addEventListener('visibilitychange', whenVisible)
})
onBeforeUnmount(() => {
  clearInterval(timer)
  clearTimeout(startup)
  window.removeEventListener('online', online)
  window.removeEventListener('pagehide', flush)
  document.removeEventListener('visibilitychange', whenVisible)
  detachPhonePhotoWorkspace(props.userId, photoWorkspaceSink)
  if (props.userId !== auth.user?.id) {
    abortUserPhotoJobs(props.userId)
    pendingPhotoDeliveries.clear()
  } else if (pendingPhotoDeliveries.size > 0) {
    const unconfirmed = [...pendingPhotoDeliveries.values()]
      .filter(entry => !entry.persisted)
      .map(({ job, image }) => ({ job, image }))
    pendingPhotoDeliveries.clear()
    if (unconfirmed.length > 0) persistQueuedPhotoResults(props.userId, unconfirmed)
  }
  controller.abort()
  waiting?.finish('已退出幻境空间')
  restored?.()
  port?.close()
  void cloud.close()
})
</script>

<style scoped src="./workspace.css"></style>
