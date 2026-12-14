<template>
  <div class="mirage" :class="{ 'in-application': screen !== 'home' }">
    <header class="phone-bar">
      <RouterLink class="phone-exit" :to="auth.isAdmin ? '/admin/dashboard' : '/dashboard'" aria-label="返回控制台" title="返回控制台"><UIcon name="i-lucide-arrow-left" /></RouterLink>
      <button class="phone-brand" @click="home('inbox')">
        <svg width="34" height="34" viewBox="0 0 36 36" aria-hidden="true"><rect width="36" height="36" rx="12" fill="#2269e1"/><path d="M7 24L13 11l5 10 5-10 6 13" fill="none" stroke="#fff" stroke-width="2.8" stroke-linecap="round" stroke-linejoin="round"/><path d="M26 3.5l1.2 3.3 3.3 1.1-3.3 1.2-1.2 3.4-1.1-3.4-3.4-1.2 3.4-1.1Z" fill="#a3ebff"/></svg>
        <span>幻境 <b>MirageAI</b></span><small>小手机</small>
      </button>
      <nav class="phone-navigation" aria-label="小手机导航">
        <button v-for="item in tabs" :key="item.id" :aria-current="tab === item.id ? 'page' : undefined" :class="{ chosen: tab === item.id }" @click="home(item.id)"><i class="mirage-sticker" :class="item.icon" aria-hidden="true" />{{ item.label }}</button>
      </nav>
      <div class="tools">
        <button class="sync" :class="{ warning: needsAttention }" @click="panel = 'storage'" :title="syncLabel" aria-label="云空间"><UIcon v-if="needsAttention" name="i-lucide-cloud-alert"/><i v-else class="mirage-sticker cloud" aria-hidden="true"/><span>{{ syncLabel }}</span></button>
        <button @click="panel = 'api'" aria-label="API 设置" title="API 设置"><i class="mirage-sticker gear" aria-hidden="true"/><span>API 设置</span></button>
      </div>
    </header>
    <div v-if="failure || !ready" class="stage-status" role="status">
      <UIcon :name="failure ? 'i-lucide-cloud-alert' : 'i-lucide-loader-circle'" :class="{ 'animate-spin': !failure }" />
      <p>{{ failure || '正在读取你的云端记录…' }}</p>
      <button v-if="failure" @click="ready ? reload() : emit('restart')">重新连接</button>
    </div>
    <template v-if="ready">
      <div v-if="needsAttention || remoteChange" class="sync-alert" role="status">
        <span>{{ statusMessage }}</span>
        <button v-if="status === 'quota'" @click="panel = 'storage'">管理空间</button>
        <button v-if="status === 'conflict'" @click="resolveConflict">备份本机修改并读取云端</button>
        <button v-else-if="needsAttention" @click="retry">重试同步</button>
        <button v-else @click="reload">立即同步</button>
      </div>
    </template>
    <div class="phone-desk" :inert="busy" :class="{ 'is-loading': !ready }">
      <aside class="people">
        <div class="people-head"><h2>{{ tab === 'roles' ? '我的角色' : '消息' }}</h2><button aria-label="新建角色" title="新建角色" @click="navigate('new')"><UIcon name="i-lucide-square-pen"/></button></div>
        <label class="search"><UIcon name="i-lucide-search"/><input v-model.trim="query" aria-label="搜索角色或最近的消息" placeholder="搜索角色或最近的消息"></label>
        <div class="people-list">
          <button v-for="person in results" :key="person.id" class="person" :class="{ selected: active === person.id && screen === 'api-chat-screen' }" @click="navigate(tab === 'roles' && !person.group ? 'edit' : 'chat',person.id)">
            <span class="avatar"><img v-if="safeAvatar(person.avatar)" :src="person.avatar" alt=""><template v-else>{{ person.name.slice(0, 1) }}</template></span>
            <span class="person-body"><span><b>{{ person.name }}</b><time>{{ lastTime(person.date) }}</time></span><small>{{ tab === 'roles' ? person.bio || '编辑角色设定' : person.last || person.bio || '开始聊天' }}</small></span>
          </button>
          <p v-if="query && !results.length" class="people-empty">没有找到相关角色或消息</p>
          <template v-if="!query && !inbox.length">
            <div class="inbox-empty"><i class="mirage-sticker letter" aria-hidden="true"/><b>还没有会话</b><span>选择一位伙伴或创建自己的角色</span></div>
            <button class="add-person" @click="navigate('new')"><UIcon name="i-lucide-plus"/>新建角色</button>
          </template>
        </div>
        <div class="aside-actions">
          <button @click="navigate('group')"><i class="mirage-sticker chicks" aria-hidden="true"/>发起群聊</button>
          <button @click="navigate('tab','profile-page')"><i class="mirage-sticker bunny" aria-hidden="true"/>我的面具</button>
        </div>
        <button class="usage" @click="panel = 'storage'"><span><UIcon name="i-lucide-cloud"/>云空间 <small>{{ used }} / {{ state?.plan_gb }} GB</small></span><progress :value="state?.used_bytes || 0" :max="(state?.plan_gb || 1)*1e9"/></button>
      </aside>
      <main class="workspace">
        <div v-show="screen === 'home'" class="home-body" :class="`tab-${tab}`">
          <section v-if="tab === 'inbox'" class="sky">
            <div class="sky-text"><div class="sky-eyebrow"><span></span>幻境 MirageAI</div><h1>小手机</h1><div class="sky-date">{{ dateText }}<i></i>{{ timeText }}</div></div>
          </section>
          <div v-if="tab === 'roles'" class="page-title"><h1><i class="mirage-sticker cat" aria-hidden="true"/>角色</h1><button @click="navigate('new')"><UIcon name="i-lucide-plus"/>新建角色</button></div>
          <section v-if="tab !== 'explore' && tab !== 'me' && (inbox.length || tab === 'roles')" class="recent">
            <div class="section-heading"><h2>{{ tab === 'roles' ? '我的角色' : '最近聊天' }}</h2><button v-if="tab === 'inbox'" @click="navigate('new')"><UIcon name="i-lucide-square-pen"/>新建角色</button></div>
            <div class="recent-list">
              <div v-for="person in inbox" :key="person.id" class="recent-person">
                <button class="person" @click="navigate('chat',person.id)">
                  <span class="avatar"><img v-if="safeAvatar(person.avatar)" :src="person.avatar" alt=""><template v-else>{{ person.name.slice(0, 1) }}</template></span>
                  <span class="person-body"><span><b>{{ person.name }}</b><time v-if="tab !== 'roles'">{{ lastTime(person.date) }}</time></span><small>{{ tab === 'roles' ? person.bio || '开始聊天' : person.last || '开始聊天' }}</small></span>
                </button>
                <button v-if="tab === 'roles' && !person.group" class="edit-role" :aria-label="`编辑角色 ${person.name}`" @click="navigate('edit',person.id)">
                  <UIcon name="i-lucide-pencil"/>
                </button>
              </div>
              <button v-if="!inbox.length" class="add-person" @click="navigate('new')">填写角色设定，开始第一段对话</button>
            </div>
          </section>
          <section v-if="tab === 'inbox' || tab === 'roles'" class="suggestions">
            <div class="section-heading"><h2>遇见新伙伴</h2><button v-if="tab === 'inbox'" @click="navigate('new')"><UIcon name="i-lucide-plus"/>自定义角色</button></div>
            <div class="gallery">
              <button v-for="(person, index) in companions" :key="person.id" class="companion" @click="meet(index)">
                <div class="portrait" :class="`face-${index}`"></div>
                <div class="identity"><b>{{ person.name }}</b><span>{{ person.title }}</span></div><UIcon name="i-lucide-arrow-up-right"/>
              </button>
            </div>
          </section>
          <section v-if="tab !== 'me' && tab !== 'roles'" class="explore">
            <div class="section-heading"><h2><i v-if="tab === 'explore'" class="mirage-sticker compass" aria-hidden="true"/>{{ tab === 'explore' ? '探索' : '常用应用' }}</h2><button v-if="tab === 'inbox'" @click="home('explore')">全部应用<UIcon name="i-lucide-chevron-right"/></button></div>
            <div class="app-grid">
              <button v-for="item in tab === 'explore' ? apps : apps.slice(0,4)" :key="item.label" :aria-label="item.label" @click="navigate(item.type,item.id)">
                <i class="mirage-sticker" :class="item.icon" aria-hidden="true"/>
                <b>{{ item.label }}</b><small v-if="tab === 'explore'">{{ item.hint }}</small>
              </button>
            </div>
          </section>
          <section v-if="tab === 'me'" class="mine">
            <h1><i class="mirage-sticker bunny" aria-hidden="true"/>我的</h1>
            <div class="profile-card"><span class="avatar">{{ (auth.user?.username || '幻').slice(0,1) }}</span><div><b>{{ auth.user?.username || '幻境 MirageAI' }}</b><p>{{ state?.model || '选择站内分组和模型后即可聊天' }}</p></div></div>
            <button @click="panel = 'api'"><i class="mirage-sticker gear" aria-hidden="true"/>API 设置<small>{{ state?.model || '未设置' }}</small><UIcon name="i-lucide-chevron-right"/></button>
            <button @click="panel = 'storage'"><i class="mirage-sticker cloud" aria-hidden="true"/>云空间<small>{{ used }} / {{ state?.plan_gb }} GB</small><UIcon name="i-lucide-chevron-right"/></button>
            <button v-for="item in personal" :key="item.id" @click="navigate(item.type,item.id)"><i class="mirage-sticker" :class="item.icon" aria-hidden="true"/>{{ item.label }}<UIcon name="i-lucide-chevron-right"/></button>
            <button @click="backupFile?.click()"><i class="mirage-sticker cloud" aria-hidden="true"/>恢复本机冲突备份<UIcon name="i-lucide-chevron-right"/></button>
            <input ref="backupFile" hidden type="file" accept=".json,application/json" @change="importBackup">
          </section>
        </div>
        <iframe ref="frame" title="幻境小手机应用" class="application" :class="{ 'application-open': screen !== 'home' }" src="/phone.html" sandbox="allow-scripts allow-downloads allow-modals" referrerpolicy="no-referrer" @load="connect" />
      </main>
    </div>
    <PhoneSettings v-if="state && panel" :key="panel" :api="api" :state="state" :panel="panel" @updated="update" @close="panel = null" @purchased="retry" @manage="panel = null; navigate('screen','data-management-screen')"/>
  </div>
</template>

<script setup lang="ts">
import {computed, onBeforeUnmount, onMounted, ref} from 'vue'
import { useAuthStore } from '@/stores'
import { phoneAPI, type PhoneState } from '@/api/phone'
import { PhoneCloud, type CloudStatus, type Row } from './cloud'
import { companions, portrait } from './characters'
import PhoneSettings from './PhoneSettings.vue'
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
const apps = [
  { id: 'worldbook-screen', icon: 'book', label: '世界书', type: 'screen', hint: '写下故事背景' },
  { id: 'moments-page', icon: 'camera', label: '动态', type: 'tab', hint: '分享今天的瞬间' },
  { id: 'anniversary-screen', icon: 'date', label: '纪念日', type: 'screen', hint: '记录日子与约定' },
  { id: 'memory-viewer-screen', icon: 'jar', label: '记忆', type: 'screen', hint: '翻看角色的记忆' },
  { id: 'forum-screen', icon: 'friends', label: '论坛', type: 'screen', hint: '创建话题社区' },
  { id: 'messages-screen', icon: 'letter', label: '短信', type: 'screen', hint: '给角色写条短信' },
  { id: 'favorites', icon: 'star', label: '收藏', type: 'favorites', hint: '重读喜欢的消息' },
  { id: 'group', icon: 'chicks', label: '群聊', type: 'group', hint: '邀请伙伴一起聊' },
]
const personal = [
  { id: 'profile-page', label: '面具与个人资料', icon: 'bunny', type: 'tab' },
  { id: 'appearance-screen', label: '外观与主题', icon: 'paint', type: 'screen' },
  { id: 'data-management-screen', label: '数据管理', icon: 'jar', type: 'screen' },
  { id: 'settings-screen', label: '更多设置', icon: 'compass', type: 'screen' },
]
interface Conversation { id: string; name: string; avatar?: string; bio?: string; last: string; group: boolean; pinned: boolean; date: number }
const inbox = ref<Conversation[]>([])
const query = ref('')
const results = computed(() => inbox.value.filter(item => `${item.name} ${item.last}`.toLowerCase().includes(query.value.toLowerCase())))
const frame = ref<HTMLIFrameElement>()
const panel = ref<'api'|'storage'|null>(null)
const tab = ref('inbox')
const screen = ref('home')
const active = ref('')
const ready = ref(false)
const busy = ref(false)
const backupFile = ref<HTMLInputElement>()
const failure = ref('')
const now = ref(new Date())
const timeText = computed(() => now.value.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false }))
const dateText = computed(() => now.value.toLocaleDateString('zh-CN', {month:'long',day:'numeric',weekday:'long'}))
const lastTime = (date: number) => date ? new Date(date).toLocaleString('zh-CN', new Date(date).toDateString() === now.value.toDateString() ? { hour:'2-digit',minute:'2-digit',hour12:false } : {month:'short', day:'numeric'}) : ''
const safeAvatar = (value?:string) => !!value && /^data:image\/(png|jpeg|gif|webp);base64,/.test(value)
const state = ref<PhoneState>()
const used = computed(() => { const size = state.value?.used_bytes || 0; return size < 1e6 ? `${(size/1e3).toFixed(1)} KB` : size < 1e9 ? `${(size/1e6).toFixed(1)} MB` : `${(size/1e9).toFixed(2)} GB` })
const status = ref<CloudStatus>('loading')
const remoteChange = ref(false)
const syncLabel = computed(() => ({loading:'同步中',saving:'保存中',synced:'已同步',pending:'待同步',conflict:'存在冲突',quota:'空间不足',capacity:'云端空间紧张',failed:'本地写入失败'})[status.value])
const needsAttention = computed(() => !['loading','saving','synced'].includes(status.value))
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
let port: MessagePort | undefined
let restored: (() => void) | undefined
let timer: ReturnType<typeof setInterval>
let startup: ReturnType<typeof setTimeout>
let latest = 0
let waiting: { id: string; finish: (error?: string) => void } | undefined
function post(type: string, payload?: unknown) { port?.postMessage({ type, payload }) }
function phoneConfig(next: PhoneState) {
  return {
    group_id: next.group_id, model: next.model, temperature: next.temperature,
    image_group_id: next.image_group_id, image_model: next.image_model, image_mode: next.image_mode,
    image_daily_limit: next.image_daily_limit, image_used_today: next.image_used_today,
  }
}
function update(next: PhoneState) {
  state.value = next
  post('config', phoneConfig(next))
}
const cloud = new PhoneCloud(props.userId,api,value => {status.value = value}, next => {
  if (!state.value) return
  if (next.revision > latest + Object.keys((next as PhoneState & { written: object }).written).length) remoteChange.value = true
  latest = next.revision
  state.value = { ...state.value, revision: next.revision, used_bytes: next.used_bytes, plan_gb: next.plan_gb, paid_until: next.paid_until, plan_version: next.plan_version, plans: next.plans }
})
async function restore(rows: Row[]) {
  return new Promise<void>(resolve => { restored = resolve; post('restore', rows) })
}
async function connect() {
  if (!frame.value?.contentWindow || controller.signal.aborted) return
  if (port) { ready.value = false; failure.value = '小手机页面已重新载入，请重新连接。'; return }
  const channel = new MessageChannel()
  port = channel.port1
  port.onmessage = async ({data: {type, payload}}) => {
    if (controller.signal.aborted || props.userId !== auth.user?.id) return
    if (type === 'connected') {
      try {
        const initial = await api.state()
        latest = initial.revision
        state.value = initial
        await cloud.open(restore)
        if (controller.signal.aborted || props.userId !== auth.user?.id || !state.value) return
        post('start', phoneConfig(state.value))
      } catch { failure.value = '未能读取云端数据，请检查网络后重试。' }
    } else if (type === 'restored') { restored?.(); restored = undefined }
    else if (type === 'flushed' && waiting && payload?.id === waiting.id) waiting.finish(payload.error)
    else if (type === 'ready') { ready.value = true; failure.value = ''; clearTimeout(startup) }
    else if (type === 'error') failure.value = String(payload)
    else if (type === 'changes' && Array.isArray(payload)) cloud.enqueue(payload)
    else if (type === 'settings') panel.value = 'api'
    else if (type === 'storage') panel.value = 'storage'
    else if (type === 'reload') void reload()
    else if (type === 'active') active.value = payload
    else if (type === 'inbox-tab') tab.value = 'inbox'
    else if (type === 'screen') screen.value = payload.screen
    else if (type === 'inbox' && Array.isArray(payload)) {
      inbox.value = payload.sort((a,b) => Number(b.pinned) - Number(a.pinned) || b.date - a.date)
    } else if (type === 'read-photo' && state.value) {
      try {
        const data = await cloud.photo(payload.name)
        post('answer', { id: payload.id, data })
      } catch {
        post('answer', { id: payload.id, error: '无法读取这张图片，请检查网络或重新同步。' })
      }
    } else if (type === 'image' && ready.value) {
      try {
        await cloud.flush()
        if (needsAttention.value || !state.value) throw new Error('请先完成云端同步')
        const current = state.value
        if (current.used_bytes >= current.plan_gb * 1e9) throw new Error('空间已满，请先清理或升级后再发图。')
        if (current.image_mode === 'off' || payload.group_id !== current.image_group_id ||
          payload.model !== current.image_model || (current.image_mode === 'request' && payload.trigger !== 'request')) {
          throw new Error('发图设置已更改，本次已取消。')
        }
        const data = await api.image(payload)
        post('answer', {id: payload.id, data})
      } catch (err) {
        post('answer', {id: payload.id, error: (err as {message?: string}).message || '图片没有生成成功，文字消息已保留。'})
      } finally {
        // A submitted generation counts even if the upstream model could not finish.
        void checkUpdates(true)
      }
    } else if (type === 'chat' && ready.value) {
      try {
        await cloud.flush()
        if (needsAttention.value) throw new Error('请先完成云端同步')
        const data = await api.chat(payload)
        post('answer', {id: payload.id, data})
      } catch (err) {
        const reason = (err as {reason?:string}).reason
        if (reason === 'PHONE_KEY_UNAVAILABLE' || reason === 'PHONE_CONFLICT') panel.value = 'api'
        post('answer', {id: payload.id, error: (err as {message?:string}).message || '暂时无法回复，请稍后重试'})
      }
    }
  }
  // The child has a unique opaque origin. Transfer exactly one dedicated port
  // to our own frame; the account session and billing methods stay in the host.
  frame.value.contentWindow.postMessage('mirage-phone','*',[channel.port2])
}
function navigate(type: string,id?: string) { post('navigate',{type,id}) }
function home(destination: string) {
  tab.value = destination
  if (screen.value !== 'home') navigate('home')
}
async function meet(index: number) {
  const person = companions[index]
  if (inbox.value.some(c => c.id === person.id)) return navigate('chat',person.id)
  const avatar = await portrait(index)
  post('navigate',{ type:'preset', ...person, avatar })
}
async function retry() { await cloud.retry() }
function currentAccount() { return !controller.signal.aborted && props.userId === auth.user?.id }
function flushFrame() {
  return new Promise<void>((resolve, reject) => {
    if (!ready.value || !currentAccount()) return reject(new Error('小手机尚未连接'))
    const id = crypto.randomUUID()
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
    link.href = URL.createObjectURL(new Blob([JSON.stringify(data)], {type:'application/json'}))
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
  startup = setTimeout(() => { if (!ready.value) failure.value = '小手机连接超时，请重试。' }, 60000)
  timer = setInterval(checkUpdates,30000)
  window.addEventListener('online',online)
  window.addEventListener('pagehide',flush)
  document.addEventListener('visibilitychange',whenVisible)
})
onBeforeUnmount(() => {
  clearInterval(timer); clearTimeout(startup)
  window.removeEventListener('online',online)
  window.removeEventListener('pagehide',flush)
  document.removeEventListener('visibilitychange',whenVisible)
  controller.abort()
  waiting?.finish('已退出小手机')
  restored?.(); port?.close(); void cloud.close()
})
</script>

<style scoped src="./workspace.css"></style>
