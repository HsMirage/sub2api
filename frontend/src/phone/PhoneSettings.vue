<template>
  <dialog ref="dialog" class="phone-settings" aria-labelledby="phone-settings-title" @close="emit('close')" @click.self="close">
    <div class="settings-shell">
      <header class="settings-heading">
        <div class="heading-main">
          <i class="mirage-sticker" :class="panel === 'api' ? 'gear' : 'cloud'" aria-hidden="true" />
          <div>
            <h2 id="phone-settings-title">{{ panel === 'api' ? 'API 设置' : '云空间' }}</h2>
            <p class="heading-sub">{{ panel === 'api' ? '选择站内分组、对话模型、角色发图与剧情视频' : '查看跨设备云同步占用与容量套餐' }}</p>
          </div>
        </div>
        <button type="button" class="close" aria-label="关闭" @click="close">
          <UIcon name="i-lucide-x" />
        </button>
      </header>

      <div class="settings-paper">
        <template v-if="panel === 'api'">
          <div class="settings-switch" role="group" aria-label="设置类别">
            <button type="button" :aria-pressed="activeTab === 'chat'" :disabled="busy" @click="changeTab('chat')">聊天</button>
            <button type="button" :aria-pressed="activeTab === 'image'" :disabled="busy" @click="changeTab('image')">角色发图</button>
            <button type="button" :aria-pressed="activeTab === 'video'" :disabled="busy" @click="changeTab('video')">剧情视频</button>
          </div>

          <template v-if="activeTab === 'image'">
            <div class="image-note">
              <i class="mirage-sticker camera" aria-hidden="true" />
              <div>
                <strong>生图单独计费，每次一张</strong>
                <p>仅使用站内服务，按生图分组和模型结算。角色主动发图也会产生费用。</p>
              </div>
            </div>

            <div class="form-card">
              <label class="field">
                <span class="field-label">发图方式</span>
                <select v-model="mode" :disabled="busy" aria-label="发图方式" @change="modeChanged">
                  <option value="off">关闭</option>
                  <option value="request">仅在我明确要求时发图</option>
                  <option value="auto">允许角色主动发图</option>
                </select>
              </label>

              <div class="quota">
                <label class="limit">
                  <span class="field-label">每日上限</span>
                  <span class="limit-input-wrap">
                    <input
                      v-model.number="limit"
                      type="number"
                      inputmode="numeric"
                      min="1"
                      max="100"
                      step="1"
                      :disabled="busy"
                      aria-label="每日上限"
                      aria-describedby="image-usage"
                      :aria-invalid="!validLimit"
                    >
                    <span>次</span>
                  </span>
                </label>
                <p id="image-usage">
                  <strong>今天已提交 {{ state.image_used_today }} 次</strong>，生成失败也计次。所有角色共用上限，每天北京时间零点重置。
                </p>
                <p v-if="!validLimit" class="hint" role="alert">请输入 1 到 100 之间的整数。</p>
              </div>

              <p v-if="!disabledMode" class="helper-note">选组后自动创建或复用专用密钥。切换分组会暂停发图，保存设置后生效。</p>
            </div>
          </template>

          <div v-else-if="activeTab === 'video'" class="image-note">
            <i class="mirage-sticker camera" aria-hidden="true" />
            <div>
              <strong>线下剧情视频单独计费</strong>
              <p>选择支持视频生成的站内分组和模型，在线下剧情模式中可直接将剧情生成视频。</p>
            </div>
          </div>

          <div v-else class="info-banner">
            <UIcon name="i-lucide-sparkles" />
            <p>选择站内分组后自动创建或复用幻境空间专用密钥。聊天费用按分组和模型结算。</p>
          </div>

          <div v-if="!disabledMode" class="form-card">
            <label class="field">
              <span class="field-label">{{ groupFieldLabel }}</span>
              <select
                v-model.number="groupID"
                :aria-label="groupFieldLabel"
                :disabled="busy || !groups.length"
                @change="selectGroup()"
              >
                <option :value="0" disabled>{{ loading ? '正在加载分组…' : groups.length ? '选择一个分组' : '暂无可用分组' }}</option>
                <option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}</option>
              </select>
            </label>

            <template v-if="factors">
              <div class="verify-box">
                <KeyFactorVerification ref="verification" :factors="factors" mode="create" />
              </div>
            </template>

            <template v-else-if="groupID && savedGroup === groupID">
              <div class="field">
                <div class="field-head">
                  <span class="field-label">{{ modelFieldLabel }}</span>
                  <button
                    type="button"
                    class="fetch-models-btn"
                    :disabled="busy"
                    @click="fetchModels"
                  >
                    <UIcon name="i-lucide-refresh-cw" :class="{ 'animate-spin': fetchingModels }" />
                    {{ fetchingModels ? '拉取中…' : '拉取模型' }}
                  </button>
                </div>
                <select v-model="model" :aria-label="modelFieldLabel" :disabled="busy || !models.length">
                  <option value="" disabled>{{ busy ? '正在加载…' : models.length ? '选择模型' : '当前分组没有可用模型' }}</option>
                  <option v-for="name in models" :key="name" :value="name">{{ name }}</option>
                </select>
              </div>

              <label v-if="activeTab === 'chat'" class="temperature">
                <span class="temp-head">
                  <span class="field-label">回复随机性</span>
                  <span class="temp-badge">{{ temperature.toFixed(2) }} · {{ temperatureMood }}</span>
                </span>
                <input v-model.number="temperature" type="range" min="0" max="2" step="0.05">
                <span class="temp-scale"><span>0.0 严谨</span><span>1.0 均衡</span><span>2.0 灵动</span></span>
              </label>
            </template>
          </div>

          <div class="actions-stack">
            <button v-if="disabledMode" type="button" class="primary" :disabled="busy || !validLimit" @click="save">保存设置</button>
            <button v-else-if="factors" type="button" class="primary" :disabled="busy" @click="verify">验证并创建密钥</button>
            <template v-else-if="groupID && savedGroup === groupID">
              <button v-if="!models.length" type="button" class="secondary-btn" :disabled="busy" @click="fetchModels">重新加载模型</button>
              <button
                type="button"
                class="primary"
                :disabled="busy || !model || !models.includes(model) || (activeTab === 'image' && !validLimit)"
                @click="save"
              >保存设置</button>
            </template>
            <button v-else-if="groupID" type="button" class="primary" :disabled="busy" @click="selectGroup()">{{ busy ? '正在配置…' : '重试' }}</button>
            <template v-else-if="!groups.length && !loading">
              <p v-if="activeTab === 'image' && !error" class="helper-note">当前账号没有可用的生图分组。请确认站内分组已开启图片生成。</p>
              <p v-else-if="activeTab === 'video' && !error" class="helper-note">当前账号没有可用的视频分组。请确认站内已开通支持视频模型的分组。</p>
              <button type="button" class="secondary-btn" :disabled="busy" @click="loadGroups">重新加载分组</button>
            </template>
          </div>
        </template>

        <template v-else>
          <div class="storage-hero">
            <div class="usage-row">
              <div class="usage"><strong>{{ prettySize(state.used_bytes) }}</strong> <span>/ {{ state.plan_gb }} GB</span></div>
              <span class="usage-pct">{{ usagePercent }}%</span>
            </div>
            <progress :value="state.used_bytes" :max="state.plan_gb * 1e9" />
            <p class="storage-desc">
              {{ state.plan_gb === 1 ? '每个账号有 1 GB 免费空间。' : `有效期至 ${expiry}。` }}
              同一有效期内仅可升档，每档限购一次。到期不自动扣费，超额仍可读取和清理。
            </p>
            <div class="balance-pill">
              <UIcon name="i-lucide-wallet" />
              <span>站内余额 <b>{{ Number(auth.user?.balance || 0).toFixed(2) }}</b> · 1 元对应 1 余额</span>
            </div>
          </div>

          <button v-if="quoteUnavailable" type="button" class="primary" :disabled="busy" @click="refreshQuote">
            {{ busy ? '正在读取报价…' : '重新加载报价' }}
          </button>

          <div v-else-if="!purchase" class="plan-list">
            <button
              v-for="plan in state.plans.filter(p => p.gb > 1)"
              :key="plan.gb"
              type="button"
              class="plan"
              :class="{ current: plan.gb === state.plan_gb }"
              :disabled="busy || !plan.due_cents"
              @click="choose(plan)"
            >
              <span class="plan-left">
                <b>{{ plan.gb }} GB</b>
                <span>{{ money(plan.cents / 100) }} / 月</span>
              </span>
              <strong class="plan-badge">{{ plan.gb === state.plan_gb ? '使用中' : plan.due_cents > 0 ? '升级' : '已包含' }}</strong>
            </button>
          </div>

          <template v-else>
            <div class="review">
              <b>{{ purchase.plan.gb }} GB · {{ money(purchase.plan.due_cents / 100) }}</b>
              <p v-if="state.plan_gb > 1 && purchase.plan.gb !== state.plan_gb">本次只补月费差价，容量不叠加，有效期仍至 {{ expiry }}。</p>
              <p v-else>付款后立即生效，有效期一个月。</p>
            </div>
            <div class="actions-stack">
              <button type="button" class="primary" :disabled="busy" @click="pay">
                {{ busy ? '正在处理…' : `确认从余额支付 ${money(purchase.plan.due_cents / 100)}` }}
              </button>
              <button type="button" class="secondary-btn" :disabled="busy" @click="purchase = null">取消</button>
            </div>
          </template>

          <button type="button" class="manage-link" :disabled="busy" @click="emit('manage')">
            <UIcon name="i-lucide-hard-drive" />管理幻境空间数据
          </button>
        </template>

        <p v-if="error" class="hint" role="alert">{{ error }}</p>
        <p v-if="notice" class="notice" role="status">{{ notice }}</p>
      </div>
    </div>
  </dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { phoneAPI, PhoneState, PhonePlan } from '@/api/phone'
import { useAuthStore } from '@/stores'
import type { Group, ApiKeyVerificationFactors, ApiKeyVerificationPayload } from '@/types'
import KeyFactorVerification from '@/components/keys/KeyFactorVerification.vue'
import { phoneUUID } from './uuid'

export type SettingsTab = 'chat' | 'image' | 'video'

const props = defineProps<{
  api: ReturnType<typeof phoneAPI>
  state: PhoneState
  panel: 'api' | 'storage'
  initialTab?: SettingsTab
}>()
const emit = defineEmits<{ close: []; updated: [state: PhoneState]; manage: []; purchased: [] }>()
const auth = useAuthStore()
const dialog = ref<HTMLDialogElement>()
const available = ref<Group[]>([])
const activeTab = ref<SettingsTab>(props.initialTab || 'chat')
const groups = computed(() => {
  if (activeTab.value === 'image') {
    return available.value.filter(g => g.allow_image_generation && ['openai', 'grok', 'composite'].includes(g.platform))
  }
  if (activeTab.value === 'video') {
    return available.value.filter(g =>
      (g.platform === 'grok' && g.allow_image_generation) || ['minimax', 'openai', 'composite'].includes(g.platform),
    )
  }
  return available.value
})
const groupFieldLabel = computed(() => activeTab.value === 'image' ? '生图分组' : activeTab.value === 'video' ? '视频分组' : '可用分组')
const modelFieldLabel = computed(() => activeTab.value === 'image' ? '图像模型' : activeTab.value === 'video' ? '视频模型' : '聊天模型')
const mode = ref(props.state.image_mode)
const limit = ref(props.state.image_daily_limit)
const validLimit = computed(() => Number.isInteger(limit.value) && limit.value >= 1 && limit.value <= 100)
const disabledMode = computed(() => activeTab.value === 'image' && mode.value === 'off')
const savedGroup = computed(() => activeTab.value === 'image'
  ? props.state.image_group_id
  : activeTab.value === 'video'
    ? (props.state.video_group_id || 0)
    : props.state.group_id)
const savedModel = computed(() => activeTab.value === 'image'
  ? props.state.image_model
  : activeTab.value === 'video'
    ? (props.state.video_model || '')
    : props.state.model)
const models = ref<string[]>([])
const factors = ref<ApiKeyVerificationFactors | null>(null)
const verification = ref<InstanceType<typeof KeyFactorVerification>>()
const error = ref('')
const notice = ref('')
const busy = ref(false)
const loading = ref(false)
const fetchingModels = ref(false)
const groupID = ref(savedGroup.value)
const model = ref(savedModel.value)
const temperature = ref(props.state.temperature)
const temperatureMood = computed(() => temperature.value <= 0.4 ? '严谨' : temperature.value <= 1.0 ? '均衡' : '灵动')
const usagePercent = computed(() => Math.min(100, Math.round(((props.state.used_bytes || 0) / ((props.state.plan_gb || 1) * 1e9)) * 100)))
const imageConflict = ref(false)
let switchingTo: number | undefined

watch([
  () => props.state.image_mode, () => props.state.image_daily_limit,
  () => props.state.image_group_id, () => props.state.image_model,
], ([nextMode, nextLimit, nextGroup, nextModel], [oldMode, oldLimit, oldGroup, oldModel]) => {
  const localSwitch = nextGroup === switchingTo && nextMode === 'off'
  switchingTo = undefined
  if (!localSwitch && oldMode !== nextMode) {
    if (mode.value === oldMode) mode.value = nextMode
    else if (mode.value !== nextMode) imageConflict.value = true
  }
  if (oldLimit !== nextLimit) {
    if (limit.value === oldLimit) limit.value = nextLimit
    else if (limit.value !== nextLimit) imageConflict.value = true
  }
  if (activeTab.value !== 'image' || localSwitch) return
  if (oldGroup !== nextGroup) {
    factors.value = null
    groupID.value = groups.value.some(g => g.id === nextGroup) ? nextGroup : 0
    models.value = []
    model.value = ''
    if (mode.value !== nextMode) imageConflict.value = true
  } else if (oldModel !== nextModel && nextModel) {
    if (model.value === oldModel || !model.value) model.value = nextModel
    else if (model.value !== nextModel) imageConflict.value = true
  }
  if (!busy.value && !disabledMode.value && groupID.value && !models.value.includes(model.value)) void reloadModels()
})

const purchase = ref<{ plan: PhonePlan; id: string; version: number } | null>(null)
const quoteUnavailable = ref(true)
const expiry = computed(() => props.state.paid_until ? new Date(props.state.paid_until).toLocaleString('zh-CN', { hour12: false }) : '')
const money = (amount: number) => `¥${Number.isInteger(amount) ? amount : amount.toFixed(2)}`
function prettySize(n: number) {
  if (n < 1000) return `${n} B`
  if (n < 1e6) return `${(n / 1e3).toFixed(1)} KB`
  if (n < 1e9) return `${(n / 1e6).toFixed(1)} MB`
  return `${(n / 1e9).toFixed(2)} GB`
}
function close() { if (!busy.value) dialog.value?.close() }
function text(e: unknown) {
  const err = e as { message?: string; reason?: string }
  const messages: Record<string, string> = {
    PHONE_IMAGE_LIMIT: '已达到每日生图次数上限，将于北京时间零点重置。',
    PHONE_IMAGE_DUPLICATE: '这张图片请求已提交，请勿重复发送。',
    PHONE_IMAGE_DISABLED: '角色发图已关闭，请先在设置中开启。',
    PHONE_IMAGE_MODEL: '当前分组或图像模型不可用，请重新选择。',
    PHONE_IMAGE_GATEWAY: '站内生图服务暂时无法完成请求，请检查分组和账户余额。',
    PHONE_VIDEO_MODEL: '当前分组或视频模型不可用，请重新选择。',
    PHONE_VIDEO_GATEWAY: '站内视频生成服务暂时无法完成请求，请检查分组和账户余额。',
  }
  return messages[err.reason || ''] || err.message || '请求失败，请稍后重试。'
}
async function loadModels(current: string) {
  const list = activeTab.value === 'image'
    ? await props.api.imageModels()
    : activeTab.value === 'video'
      ? await props.api.videoModels()
      : await props.api.models()
  models.value = [...new Set((list || []).filter(Boolean))]
  model.value = models.value.includes(current) ? current : models.value[0] || ''
}
function changeTab(nextTab: SettingsTab) {
  if (busy.value || activeTab.value === nextTab) return
  activeTab.value = nextTab
  factors.value = null
  error.value = ''
  notice.value = ''
  models.value = []
  model.value = ''
  groupID.value = groups.value.some(g => g.id === savedGroup.value) ? savedGroup.value : 0
  if (groupID.value && !disabledMode.value) void reloadModels()
}
function modeChanged() {
  error.value = ''
  notice.value = ''
  if (disabledMode.value) {
    factors.value = null
    groupID.value = groups.value.some(g => g.id === savedGroup.value) ? savedGroup.value : 0
  } else if (groupID.value && !models.value.length && !factors.value) void reloadModels()
}
async function reloadModels(showFeedback = false) {
  busy.value = true
  fetchingModels.value = true
  error.value = ''
  if (showFeedback) notice.value = ''
  try {
    await loadModels(model.value || savedModel.value)
    if (showFeedback) {
      notice.value = models.value.length ? `已拉取 ${models.value.length} 个可用模型` : '当前分组暂无可用模型'
    }
  } catch (e) { error.value = text(e) } finally {
    busy.value = false
    fetchingModels.value = false
  }
}
function fetchModels() {
  return reloadModels(true)
}
async function loadGroups() {
  busy.value = loading.value = true
  error.value = ''
  notice.value = ''
  try {
    available.value = await props.api.groups()
    groupID.value = groups.value.some(g => g.id === savedGroup.value) ? savedGroup.value : 0
    if (groupID.value && !disabledMode.value) await loadModels(savedModel.value)
  } catch (e) { error.value = text(e) } finally { busy.value = loading.value = false }
}
async function selectGroup(proof?: ApiKeyVerificationPayload) {
  if (!groupID.value || busy.value) return
  busy.value = true
  error.value = ''
  notice.value = ''
  models.value = []
  model.value = ''
  factors.value = null
  try {
    const next = activeTab.value === 'image'
      ? await props.api.selectImageGroup(groupID.value, proof)
      : activeTab.value === 'video'
        ? await props.api.selectVideoGroup(groupID.value, proof)
        : await props.api.select(groupID.value, proof)
    // Changing groups pauses generation on the server. Keep the user's draft until Save.
    if (activeTab.value === 'image') switchingTo = next.image_group_id
    emit('updated', next)
    const nextModel = activeTab.value === 'image'
      ? next.image_model
      : activeTab.value === 'video'
        ? (next.video_model || '')
        : next.model
    await loadModels(nextModel)
  } catch (e) {
    const reason = (e as { reason?: string }).reason
    if (reason?.startsWith('VERIFY_')) {
      try { factors.value = await props.api.verificationFactors() } catch (failure) { error.value = text(failure) }
      if (proof && factors.value) error.value = (e as { message?: string }).message || '身份验证未通过，请重新验证。'
    } else error.value = text(e)
  } finally { busy.value = false }
}
function verify() {
  const proof = verification.value?.buildVerification()
  if (proof) void selectGroup(proof)
}
async function save() {
  if (busy.value || (activeTab.value === 'image' && !validLimit.value)) return
  if (!disabledMode.value && (!groupID.value || groupID.value !== savedGroup.value || !models.value.includes(model.value))) return
  if (activeTab.value === 'image' && imageConflict.value) {
    const labels = { off: '关闭', request: '仅按要求发图', auto: '允许角色主动发图' }
    const current = `其他设备已更新发图设置。云端为“${labels[props.state.image_mode]}”，每天最多 ${props.state.image_daily_limit} 次。`
    if (!window.confirm(`${current}\n确认改为“${labels[mode.value]}”，每天最多 ${limit.value} 次吗？`)) return
  }
  busy.value = true
  error.value = ''
  try {
    const next = activeTab.value === 'image'
      ? await props.api.imageSettings({
        group_id: savedGroup.value, model: disabledMode.value ? '' : model.value,
        mode: mode.value, daily_limit: limit.value,
      })
      : activeTab.value === 'video'
        ? await props.api.videoSettings({ group_id: savedGroup.value, model: model.value })
        : await props.api.model(groupID.value, model.value, temperature.value)
    emit('updated', next)
    emit('close')
  } catch (e) { error.value = text(e) } finally { busy.value = false }
}
function choose(plan: PhonePlan) {
  purchase.value = { plan, id: phoneUUID(), version: props.state.plan_version }
  notice.value = error.value = ''
}
async function refreshQuote() {
  busy.value = quoteUnavailable.value = true
  purchase.value = null
  error.value = ''
  try {
    emit('updated', await props.api.state())
    quoteUnavailable.value = false
  } catch (e) {
    error.value = `无法获取最新报价。${text(e)}`
  } finally { busy.value = false }
}
async function pay() {
  if (busy.value || !purchase.value) return
  const { plan, version, id } = purchase.value
  busy.value = true
  error.value = ''
  try {
    const next = await props.api.purchase(plan, version, id)
    emit('updated', next)
    purchase.value = null
    notice.value = `${next.plan_gb} GB 云空间已生效。`
    emit('purchased')
    void auth.refreshUser({ force: true, bypassInflight: true }).catch(() => {})
  } catch (e) {
    error.value = text(e)
    if ((e as { reason?: string }).reason === 'PHONE_CONFLICT') {
      notice.value = '报价已变更，请重新选择容量并确认金额。'
      await refreshQuote()
    }
  } finally { busy.value = false }
}
onMounted(async () => {
  dialog.value?.showModal()
  if (props.panel === 'api') return loadGroups()
  await refreshQuote()
})
</script>

<style scoped>
.phone-settings {
  position: fixed;
  inset: 0;
  margin: auto;
  width: min(500px, calc(100% - 28px));
  max-height: calc(100dvh - 32px);
  overflow: auto;
  overscroll-behavior: contain;
  border: 1px solid #d6e5f5;
  border-radius: 26px;
  background: #f8fbff;
  color: #153454;
  box-shadow: 0 24px 72px rgba(10, 35, 72, .32);
  padding: 0;
}
.phone-settings::backdrop {
  background: rgba(10, 26, 52, .54);
  backdrop-filter: none;
}
.settings-shell { display: flex; flex-direction: column; }
.settings-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 20px 14px;
  background: linear-gradient(135deg, #e7f3ff 0%, #ffffff 78%);
  border-bottom: 1px solid #e1ecf8;
}
.heading-main { display: flex; align-items: center; gap: 11px; min-width: 0; --sticker-size: 38px; }
.heading-main h2 { font-weight: 740; font-size: 18.5px; line-height: 1.25; color: #153454; margin: 0; }
.heading-sub { font-size: 12px; color: #5b7592; margin: 2px 0 0; line-height: 1.4; }
.close {
  flex: none;
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: 12px;
  background: rgba(255, 255, 255, .9);
  border: 1px solid #dce8f5;
  color: #5b7592;
  font-size: 18px;
}
.close:hover { background: #edf5fd; color: #153454; }

.settings-paper { display: flex; flex-direction: column; padding: 14px 20px 18px; gap: 11px; }
.settings-paper > * { min-width: 0; }
button { cursor: pointer; transition: background-color .16s ease, border-color .16s ease, transform .16s ease, box-shadow .16s ease; }
button:disabled { cursor: default; opacity: .6; }

/* Segmented Switch */
.settings-switch {
  display: flex;
  padding: 4px;
  border-radius: 15px;
  background: #eaf2fb;
  border: 1px solid #dbe8f6;
  gap: 4px;
}
.settings-switch button {
  flex: 1;
  border-radius: 11px;
  padding: 9px 8px;
  font-size: 14px;
  font-weight: 660;
  color: #56708c;
}
.settings-switch button[aria-pressed='true'] {
  background: #ffffff;
  color: #1668cc;
  box-shadow: 0 2px 8px rgba(18, 67, 130, .12);
}

/* Info & Notice Callouts */
.info-banner, .image-note {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 13px;
  border-radius: 15px;
  font-size: 12.5px;
  line-height: 1.5;
  color: #395775;
}
.info-banner { background: #edf5fe; border: 1px solid #d5e7fa; }
.info-banner :deep(.iconify) { font-size: 18px; color: #186bd1; flex: none; margin-top: 2px; }
.image-note { background: linear-gradient(135deg, #eef6ff, #fff9f2); border: 1px solid #d8e7f8; --sticker-size: 36px; align-items: center; }
.image-note strong { display: block; color: #153454; font-size: 13.5px; }
.image-note p { margin: 2px 0 0; font-size: 12px; color: #54708c; }

/* Form Card */
.form-card {
  display: flex;
  flex-direction: column;
  gap: 11px;
  padding: 13px 14px;
  border-radius: 16px;
  background: #ffffff;
  border: 1px solid #deeaf6;
  box-shadow: 0 2px 10px rgba(20, 62, 114, .05);
}
.field { display: flex; flex-direction: column; gap: 5px; }
.field-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.field-label { font-size: 13px; font-weight: 650; color: #1a3b5c; }
.fetch-models-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid #cfe1f5;
  background: #f0f7ff;
  color: #1668cc;
  font-size: 12px;
  font-weight: 640;
}
.fetch-models-btn:hover:not(:disabled) { background: #e3f0fe; border-color: #9dc5f6; }
.fetch-models-btn :deep(.iconify) { font-size: 13px; }
.settings-paper select {
  display: inline-block;
  appearance: none;
  -webkit-appearance: none;
  width: 100%;
  max-width: 100%;
  height: 42px;
  line-height: normal;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 0 36px 0 12px;
  font-size: 14px;
  color: #153454;
  background-color: #f5f9fe;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='%235b7592' stroke-width='2.2' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='m6 9 6 6 6-6'/%3E%3C/svg%3E");
  background-repeat: no-repeat;
  background-position: right 12px center;
  background-size: 16px 16px;
  border: 1px solid #d4e3f3;
  border-radius: 12px;
  cursor: pointer;
}
.settings-paper select:focus { outline: none; border-color: #3b89e6; background: #fff; box-shadow: 0 0 0 3px #186bd117; }
.helper-note { font-size: 12.5px; line-height: 1.55; color: #5c7693; margin: 0; }

/* Temperature Slider */
.temperature { display: flex; flex-direction: column; gap: 8px; padding-top: 4px; }
.temp-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.temp-badge {
  font-size: 12px;
  font-weight: 650;
  color: #1668cc;
  background: #eaf3fe;
  padding: 3px 9px;
  border-radius: 999px;
  font-variant-numeric: tabular-nums;
}
.temperature input[type='range'] { width: 100%; accent-color: #186bd1; margin: 0; }
.temp-scale { display: flex; justify-content: space-between; font-size: 11.5px; color: #748da8; }

/* Quota Block */
.quota { padding-top: 12px; border-top: 1px solid #ebf2fa; display: flex; flex-direction: column; gap: 6px; }
.limit { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.limit-input-wrap { display: inline-flex; align-items: center; gap: 8px; font-size: 13.5px; font-weight: 600; color: #4f6b87; }
.limit input {
  width: 88px;
  height: 40px;
  border: 1px solid #d4e3f3;
  border-radius: 11px;
  padding: 0 10px;
  background: #f5f9fe;
  color: #153454;
  font-weight: 650;
  text-align: center;
}
.limit input:focus { outline: none; border-color: #3b89e6; background: #fff; }
.limit input[aria-invalid='true'] { border-color: #d54545; background: #fff5f5; }
.quota p { font-size: 12.5px; line-height: 1.55; color: #597390; margin: 0; }
.quota strong { color: #163d63; white-space: nowrap; font-variant-numeric: tabular-nums; }
.verify-box { padding: 4px 0; }

/* Storage Hero & Plans */
.storage-hero {
  display: flex;
  flex-direction: column;
  gap: 11px;
  padding: 18px;
  border-radius: 20px;
  background: #ffffff;
  border: 1px solid #dce9f7;
  box-shadow: 0 3px 12px rgba(20, 62, 114, .06);
}
.usage-row { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; }
.usage strong { font-size: 26px; font-weight: 760; color: #153454; font-variant-numeric: tabular-nums; }
.usage span { font-size: 14px; color: #5f7a96; font-weight: 550; }
.usage-pct {
  font-size: 12px;
  font-weight: 700;
  color: #1668cc;
  background: #e9f3fe;
  padding: 3px 9px;
  border-radius: 999px;
  font-variant-numeric: tabular-nums;
}
.storage-hero progress {
  appearance: none;
  width: 100%;
  height: 8px;
  border-radius: 999px;
  overflow: hidden;
  background: #e4eef9;
}
.storage-hero progress::-webkit-progress-bar { background: #e4eef9; }
.storage-hero progress::-webkit-progress-value { background: linear-gradient(90deg, #257be8, #38bdf8); border-radius: 999px; }
.storage-hero progress::-moz-progress-bar { background: #257be8; border-radius: 999px; }
.storage-desc { font-size: 12.5px; line-height: 1.6; color: #58728f; margin: 0; }
.balance-pill {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 8px 12px;
  border-radius: 12px;
  background: #f2f8fe;
  border: 1px solid #dcebf9;
  font-size: 13px;
  color: #365574;
}
.balance-pill :deep(.iconify) { font-size: 16px; color: #186bd1; }
.balance-pill b { color: #153454; font-variant-numeric: tabular-nums; }

.plan-list { display: flex; flex-direction: column; gap: 9px; }
.plan {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  padding: 14px 16px;
  border-radius: 16px;
  background: #ffffff;
  border: 1px solid #dbe7f5;
  text-align: left;
}
.plan:hover:not(:disabled) { border-color: #7eb5f7; background: #f3f9ff; transform: translateY(-1px); }
.plan.current { border-color: #9dc5f6; background: #edf5fe; }
.plan-left { display: flex; align-items: baseline; gap: 10px; }
.plan-left b { font-size: 16px; font-weight: 720; color: #153454; }
.plan-left span { font-size: 13px; color: #5c7693; }
.plan-badge {
  font-size: 12.5px;
  font-weight: 700;
  color: #1668cc;
  background: #eaf3fe;
  padding: 5px 12px;
  border-radius: 999px;
}
.plan:disabled .plan-badge { color: #67809b; background: #eef3f8; }

.review {
  border-radius: 16px;
  padding: 15px 16px;
  background: #edf5fe;
  border: 1px solid #cde2fa;
}
.review b { display: block; font-size: 16px; color: #153454; }
.review p { margin: 5px 0 0; font-size: 13px; color: #476584; line-height: 1.55; }

/* Action Buttons */
.actions-stack { display: flex; flex-direction: column; gap: 9px; }
.phone-settings .settings-paper button.primary {
  width: 100%;
  min-height: 46px;
  border-radius: 14px;
  border: 0;
  background: linear-gradient(180deg, #257be8, #145fc4);
  color: #fff;
  font-weight: 680;
  font-size: 15px;
  box-shadow: 0 6px 18px rgba(20, 95, 196, .24);
}
.phone-settings .settings-paper button.primary:enabled:hover { filter: brightness(1.04); transform: translateY(-1px); }
.phone-settings .settings-paper button.primary:disabled { background: #dae6f3; color: #5c7692; box-shadow: none; opacity: 1; }
.secondary-btn {
  width: 100%;
  min-height: 42px;
  border-radius: 13px;
  border: 1px solid #d5e3f2;
  background: #fff;
  color: #365574;
  font-weight: 620;
  font-size: 14px;
}
.secondary-btn:hover:not(:disabled) { background: #f2f7fd; border-color: #bdd6f2; }
.manage-link {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  width: 100%;
  padding: 10px 12px;
  border-radius: 12px;
  font-size: 13.5px;
  font-weight: 620;
  color: #466687;
  background: transparent;
}
.manage-link:hover { background: #eaf3fc; color: #1668cc; }

.hint {
  margin: 0;
  padding: 10px 13px;
  border-radius: 12px;
  background: #fff1f2;
  border: 1px solid #f7cdd2;
  color: #be2b3c;
  font-size: 13px;
  line-height: 1.5;
}
.notice {
  margin: 0;
  padding: 10px 13px;
  border-radius: 12px;
  background: #edfaf4;
  border: 1px solid #c5ecd9;
  color: #147c5b;
  font-size: 13px;
  line-height: 1.5;
}

@media (max-width: 500px) {
  .settings-heading { padding: 16px 16px 14px; }
  .settings-paper { padding: 14px 16px 18px; gap: 12px; }
  .settings-paper select, .limit input { font-size: 16px; }
  .limit input { min-height: 44px; }
  .image-note { --sticker-size: 36px; }
}
</style>
