<template>
  <dialog ref="dialog" class="phone-settings" aria-labelledby="phone-settings-title" @close="emit('close')" @click.self="close">
    <div class="settings-paper">
      <div class="settings-heading">
        <h2 id="phone-settings-title"><i class="mirage-sticker" :class="panel === 'api' ? 'gear' : 'cloud'" aria-hidden="true"/>{{ panel === 'api' ? 'API 设置' : '云空间' }}</h2>
        <button class="close" aria-label="关闭" @click="close"><UIcon name="i-lucide-x" /></button>
      </div>
      <template v-if="panel === 'api'">
        <div class="settings-switch" role="group" aria-label="设置类别">
          <button :aria-pressed="!images" :disabled="busy" @click="changeTab(false)">聊天</button>
          <button :aria-pressed="images" :disabled="busy" @click="changeTab(true)">角色发图</button>
        </div>
        <template v-if="images">
          <div class="image-note">
            <i class="mirage-sticker camera" aria-hidden="true" />
            <div><strong>生图单独计费，每次一张</strong>
              <p>仅使用站内服务，按生图分组和模型结算。角色主动发图也会产生费用。</p>
            </div>
          </div>
          <label>发图方式
            <select v-model="mode" :disabled="busy" aria-label="发图方式" @change="modeChanged">
              <option value="off">关闭</option>
              <option value="request">仅在我明确要求时发图</option>
              <option value="auto">允许角色主动发图</option>
            </select>
          </label>
          <div class="quota">
            <label class="limit">每日上限
              <input v-model.number="limit" type="number" inputmode="numeric" min="1" max="100" step="1" :disabled="busy" aria-label="每日上限" aria-describedby="image-usage" :aria-invalid="!validLimit"> 次
            </label>
            <p id="image-usage"><strong>今天已提交 {{ state.image_used_today }} 次</strong>，生成失败也计次。所有角色共用上限，每天北京时间零点重置。</p>
            <p v-if="!validLimit" class="hint" role="alert">请输入 1 到 100 之间的整数。</p>
          </div>
          <p v-if="!disabledMode">选组后自动创建或复用专用密钥。切换分组会暂停发图，保存设置后生效。</p>
        </template>
        <p v-else>选择站内分组后自动创建或复用小手机专用密钥。聊天费用按分组和模型结算。</p>
        <label v-if="!disabledMode">{{ images ? '生图分组' : '可用分组' }}
          <select v-model.number="groupID" :aria-label="images ? '生图分组' : '可用分组'" :disabled="busy || !groups.length" @change="selectGroup()">
            <option :value="0" disabled>{{ loading ? '正在加载分组…' : groups.length ? '选择一个分组' : '暂无可用分组' }}</option>
            <option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}</option>
          </select>
        </label>
        <button v-if="disabledMode" class="primary" :disabled="busy || !validLimit" @click="save">保存设置</button>
        <template v-else-if="factors">
          <KeyFactorVerification ref="verification" :factors="factors" mode="create" />
          <button class="primary" :disabled="busy" @click="verify">验证并创建密钥</button>
        </template>
        <template v-else-if="groupID && savedGroup === groupID">
          <label>{{ images ? '图像模型' : '聊天模型' }}
            <select v-model="model" :aria-label="images ? '图像模型' : '聊天模型'" :disabled="busy || !models.length">
              <option value="" disabled>{{ busy ? '正在加载…' : models.length ? '选择模型' : '当前分组没有可用模型' }}</option>
              <option v-for="name in models" :key="name" :value="name">{{ name }}</option>
            </select>
          </label>
          <label v-if="!images" class="temperature">回复随机性 <span>{{ temperature.toFixed(2) }}</span>
            <input v-model.number="temperature" type="range" min="0" max="2" step="0.05">
          </label>
          <button v-if="!models.length" class="secondary" :disabled="busy" @click="reloadModels">重新加载模型</button>
          <button class="primary" :disabled="busy || !model || !models.includes(model) || (images && !validLimit)" @click="save">保存设置</button>
        </template>
        <button v-else-if="groupID" class="primary" :disabled="busy" @click="selectGroup()">{{ busy ? '正在配置…' : '重试' }}</button>
        <template v-else-if="!groups.length && !loading">
          <p v-if="images && !error">当前账号没有可用的生图分组。请确认站内分组已开启图片生成。</p>
          <button class="secondary" :disabled="busy" @click="loadGroups">重新加载分组</button>
        </template>
      </template>
      <template v-else>
        <div class="usage"><strong>{{ prettySize(state.used_bytes) }}</strong> / {{ state.plan_gb }} GB</div>
        <progress :value="state.used_bytes" :max="state.plan_gb * 1e9"></progress>
        <p>{{ state.plan_gb === 1 ? '每个账号有 1 GB 免费空间。' : `有效期至 ${expiry}。` }} 同一有效期内仅可升档，每档限购一次。到期不自动扣费，超额仍可读取和清理。</p>
        <p>站内余额 <b>{{ Number(auth.user?.balance || 0).toFixed(2) }}</b> · 1 元对应 1 余额</p>
        <button v-if="quoteUnavailable" class="primary" :disabled="busy" @click="refreshQuote">{{ busy ? '正在读取报价…' : '重新加载报价' }}</button>
        <template v-else-if="!purchase">
          <button v-for="plan in state.plans.filter(p => p.gb > 1)" :key="plan.gb" class="plan" :disabled="busy || !plan.due_cents" @click="choose(plan)">
            <b>{{ plan.gb }} GB</b><span>{{ money(plan.cents / 100) }} / 月</span>
            <strong>{{ plan.gb === state.plan_gb ? '使用中' : plan.due_cents > 0 ? '升级' : '已包含' }}</strong>
          </button>
        </template>
        <template v-else>
          <div class="review">
            <b>{{ purchase.plan.gb }} GB · {{ money(purchase.plan.due_cents / 100) }}</b>
            <p v-if="state.plan_gb > 1 && purchase.plan.gb !== state.plan_gb">本次只补月费差价，容量不叠加，有效期仍至 {{ expiry }}。</p>
            <p v-else>付款后立即生效，有效期一个月。</p>
          </div>
          <button class="primary" :disabled="busy" @click="pay">{{ busy ? '正在处理…' : `确认从余额支付 ${money(purchase.plan.due_cents / 100)}` }}</button>
          <button class="secondary" :disabled="busy" @click="purchase = null">取消</button>
        </template>
        <button class="secondary" :disabled="busy" @click="emit('manage')">管理小手机数据</button>
      </template>
      <p v-if="error" class="hint" role="alert">{{ error }}</p>
      <p v-if="notice" class="notice" role="status">{{ notice }}</p>
    </div>
  </dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { phoneAPI, PhoneState, PhonePlan } from '@/api/phone'
import { useAuthStore } from '@/stores'
import type { Group, ApiKeyVerificationFactors, ApiKeyVerificationPayload } from '@/types'
import KeyFactorVerification from '@/components/keys/KeyFactorVerification.vue'

const props = defineProps<{ api: ReturnType<typeof phoneAPI>; state: PhoneState; panel: 'api' | 'storage' }>()
const emit = defineEmits<{ close: []; updated: [state: PhoneState]; manage: []; purchased: [] }>()
const auth = useAuthStore()
const dialog = ref<HTMLDialogElement>()
const available = ref<Group[]>([])
const images = ref(false)
const groups = computed(() => images.value
  ? available.value.filter(g => g.allow_image_generation && ['openai', 'grok', 'composite'].includes(g.platform))
  : available.value)
const mode = ref(props.state.image_mode)
const limit = ref(props.state.image_daily_limit)
const validLimit = computed(() => Number.isInteger(limit.value) && limit.value >= 1 && limit.value <= 100)
const disabledMode = computed(() => images.value && mode.value === 'off')
const savedGroup = computed(() => images.value ? props.state.image_group_id : props.state.group_id)
const models = ref<string[]>([])
const factors = ref<ApiKeyVerificationFactors | null>(null)
const verification = ref<InstanceType<typeof KeyFactorVerification>>()
const error = ref('')
const notice = ref('')
const busy = ref(false)
const loading = ref(false)
const groupID = ref(props.state.group_id)
const model = ref(props.state.model)
const temperature = ref(props.state.temperature)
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
  if (!images.value || localSwitch) return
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
  const error = e as { message?: string; reason?: string }
  const messages: Record<string, string> = {
    PHONE_IMAGE_LIMIT: '已达到每日生图次数上限，将于北京时间零点重置。',
    PHONE_IMAGE_DUPLICATE: '这张图片请求已提交，请勿重复发送。',
    PHONE_IMAGE_DISABLED: '角色发图已关闭，请先在设置中开启。',
    PHONE_IMAGE_MODEL: '当前分组或图像模型不可用，请重新选择。',
    PHONE_IMAGE_GATEWAY: '站内生图服务暂时无法完成请求，请检查分组和账户余额。',
  }
  return messages[error.reason || ''] || error.message || '请求失败，请稍后重试。'
}
async function loadModels(current: string) {
  models.value = images.value ? await props.api.imageModels() : await props.api.models()
  model.value = models.value.includes(current) ? current : models.value[0] || ''
}
function changeTab(image: boolean) {
  if (busy.value || images.value === image) return
  images.value = image
  factors.value = null
  error.value = ''
  models.value = []
  model.value = ''
  groupID.value = groups.value.some(g => g.id === savedGroup.value) ? savedGroup.value : 0
  if (groupID.value && !disabledMode.value) void reloadModels()
}
function modeChanged() {
  error.value = ''
  if (disabledMode.value) {
    factors.value = null
    groupID.value = groups.value.some(g => g.id === savedGroup.value) ? savedGroup.value : 0
  } else if (groupID.value && !models.value.length && !factors.value) void reloadModels()
}
async function reloadModels() {
  busy.value = true
  error.value = ''
  try { await loadModels(images.value ? props.state.image_model : props.state.model) }
  catch (e) { error.value = text(e) } finally { busy.value = false }
}
async function loadGroups() {
  busy.value = loading.value = true
  error.value = ''
  try {
    available.value = await props.api.groups()
    groupID.value = groups.value.some(g => g.id === savedGroup.value) ? savedGroup.value : 0
    if (groupID.value && !disabledMode.value) await loadModels(images.value ? props.state.image_model : props.state.model)
  } catch (e) { error.value = text(e) } finally { busy.value = loading.value = false }
}
async function selectGroup(proof?: ApiKeyVerificationPayload) {
  if (!groupID.value || busy.value) return
  busy.value = true
  error.value = ''
  models.value = []
  model.value = ''
  factors.value = null
  try {
    const next = images.value
      ? await props.api.selectImageGroup(groupID.value, proof)
      : await props.api.select(groupID.value, proof)
    // Changing groups pauses generation on the server. Keep the user's draft until Save.
    if (images.value) switchingTo = next.image_group_id
    emit('updated', next)
    await loadModels(images.value ? next.image_model : next.model)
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
  if (busy.value || (images.value && !validLimit.value)) return
  if (!disabledMode.value && (!groupID.value || groupID.value !== savedGroup.value || !models.value.includes(model.value))) return
  if (images.value && imageConflict.value) {
    const labels = { off: '关闭', request: '仅按要求发图', auto: '允许角色主动发图' }
    const current = `其他设备已更新发图设置。云端为“${labels[props.state.image_mode]}”，每天最多 ${props.state.image_daily_limit} 次。`
    if (!window.confirm(`${current}\n确认改为“${labels[mode.value]}”，每天最多 ${limit.value} 次吗？`)) return
  }
  busy.value = true
  error.value = ''
  try {
    const next = images.value
      ? await props.api.imageSettings({
        group_id: savedGroup.value, model: disabledMode.value ? '' : model.value,
        mode: mode.value, daily_limit: limit.value,
      })
      : await props.api.model(groupID.value, model.value, temperature.value)
    emit('updated', next)
    emit('close')
  } catch (e) { error.value = text(e) } finally { busy.value = false }
}
function choose(plan: PhonePlan) {
  purchase.value = { plan, id: crypto.randomUUID(), version: props.state.plan_version }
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
    if ((e as {reason?: string}).reason === 'PHONE_CONFLICT') {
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
.phone-settings{position:fixed;inset:0;margin:auto;width:min(460px,calc(100% - 28px));max-height:calc(100dvh - 28px);overflow:auto;overscroll-behavior:contain;border:0;border-radius:24px;background:var(--ui-bg,#fff);color:var(--ui-text-highlighted,#1b2441);box-shadow:0 20px 80px #0c183448;padding:0}
.phone-settings::backdrop{background:#0a133672;backdrop-filter:blur(6px)}
.settings-paper{display:flex;flex-direction:column;padding:25px;gap:15px}
.settings-heading h2{display:flex;gap:12px;align-items:center;--sticker-size:42px}
.settings-heading,.plan,.temperature{display:flex;align-items:center;justify-content:space-between;gap:10px}
h2{font-weight:650;font-size:21px}.close{font-size:21px;display:grid;place-items:center;width:34px;height:34px;border-radius:50%;background:var(--ui-bg-elevated,#f3f6fa)}
p,.secondary{font-size:14px;line-height:1.6;color:var(--ui-text,#405a70)}
label{font-size:14px;font-weight:550}.temperature{flex-wrap:wrap}input,progress{width:100%;accent-color:#5867c8}progress{height:9px}
select,.primary,.plan{border:1px solid var(--ui-border,#dce1ef);border-radius:13px;width:100%;padding:12px;font-size:14px}select{margin-top:7px;background:var(--ui-bg,#fff)}
button{cursor:pointer}button:disabled{cursor:default;opacity:.65}
.phone-settings .settings-paper button.primary{background:#135fbe;color:#fff;font-weight:650;font-size:15px;line-height:1.5;border:0;min-height:46px}
.phone-settings .settings-paper button.primary:enabled:hover{background:#1053b9}
.phone-settings .settings-paper button.primary:disabled{background:#dae7f4;color:#445e75;opacity:1}
.plan:hover:not(:disabled),.review{background:#7987d91c}.plan strong{color:#1c66d4}.usage strong{font-size:25px}.review{border-radius:12px;padding:14px}.hint{color:#d54545}.notice{color:#15926d}
.settings-switch{display:flex;padding:4px;border-radius:16px;background:var(--ui-bg-elevated,#edf4fc)}
.settings-switch button{flex:1;border-radius:12px;padding:9px 5px;font-size:14px;font-weight:650}
.settings-switch button[aria-pressed=true]{background:var(--ui-bg,#fff);color:var(--ui-primary,#176ab8);box-shadow:0 2px 6px #0c345619}
.image-note{display:flex;align-items:center;gap:12px;background:#519efd12;border-radius:17px;padding:13px;font-size:14px;--sticker-size:48px}
.image-note p,.limit+p{margin-top:5px}
.quota{padding-block:12px;border-block:1px solid var(--ui-border,#dce1ef)}
.quota strong{color:var(--ui-text-highlighted,#173f63);white-space:nowrap;font-variant-numeric:tabular-nums}
.limit{display:flex;align-items:center;gap:9px}
.limit input{margin-left:auto;width:90px;border:1px solid var(--ui-border,#dce1ef);border-radius:12px;padding:9px 11px;background:var(--ui-bg,#fff)}
.limit input[aria-invalid=true]{border-color:#d54545}
.settings-paper>*{min-width:0}
.settings-paper select{display:block;height:46px;max-width:100%;padding-block:8px}
@media(max-width:500px){
  .settings-paper{padding:18px;gap:12px}
  .settings-paper select,.limit input{font-size:16px}
  .limit input{min-height:44px}
  .image-note{--sticker-size:39px}
}
</style>
