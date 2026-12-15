import apiClient from './client'
import type { ApiKeyVerificationPayload, ApiKeyVerificationFactors, Group } from '@/types'

export interface PhonePlan { gb: number; cents: number; due_cents: number }
export type PhoneImageMode = 'off' | 'request' | 'auto'
export interface PhoneImageSettings {
  group_id: number
  model: string
  mode: PhoneImageMode
  daily_limit: number
}
export interface PhoneImageRequest {
  group_id: number
  model: string
  prompt: string
  request_id: string
  trigger: Exclude<PhoneImageMode, 'off'>
  reference_images?: string[]
}
export interface PhoneVideoSettings {
  group_id: number
  model: string
}
export interface PhoneVideoRequest {
  group_id: number
  model: string
  prompt: string
  resolution: string
  duration: number
  aspect_ratio?: string
  reference_images?: string[]
}
export interface PhoneVideoTask {
  task_id: string
  status: 'queued' | 'running' | 'succeeded' | 'failed'
  progress?: number
  duration?: number
  resolution?: string
  error?: string
}
export interface PhoneState {
  used_bytes: number
  revision: number
  plan_gb: number
  paid_until: string | null
  plan_version: number
  plans: PhonePlan[]
  group_id: number
  model: string
  temperature: number
  image_group_id: number
  image_model: string
  image_mode: PhoneImageMode
  image_daily_limit: number
  image_used_today: number
  video_group_id?: number
  video_model?: string
}
export interface ManifestEntry { name: string; revision: number; size: number }
export interface RecordChange { name: string; revision: number; value: string | null }
export interface PhoneTurn { group_id: number; model: string; messages: unknown[] }

export function phoneAPI(userID: number, signal: AbortSignal) {
  // A captured owner id prevents an old tab from publishing to a newly logged-in user.
  const options = { headers: { 'X-Phone-Owner': String(userID) }, signal, baseURL: '/api/v1' }
  return {
    async groups() { return (await apiClient.get<Group[]>('/groups/available', options)).data },
    async verificationFactors() {
      return (await apiClient.get<ApiKeyVerificationFactors>('/user/security/verification-factors', options)).data
    },
    async state() { return (await apiClient.get<PhoneState>('/phone/state', options)).data },
    async manifest(after: number) {
      return (await apiClient.get<ManifestEntry[]>('/phone/manifest', { ...options, params: { after } })).data
    },
    async read(names: string[]) {
      return (await apiClient.post<RecordChange[]>('/phone/read', { names }, options)).data
    },
    async save(changes: RecordChange[]) {
      // The largest 8 MiB batch already needs 34 seconds at 2 Mbit/s.
      return (await apiClient.put<PhoneState & { written: Record<string, number> }>('/phone/data', { changes }, { ...options, timeout: 180000 })).data
    },
    async purchase(plan: PhonePlan, version: number, id: string) {
      return (await apiClient.post<PhoneState>('/phone/storage', {
        order_id: id, gb: plan.gb, cents: plan.due_cents, plan_version: version,
      }, options)).data
    },
    async select(groupID: number, verification?: ApiKeyVerificationPayload) {
      return (await apiClient.post<PhoneState>('/phone/group', { group_id: groupID, verification }, options)).data
    },
    async models() {
      const { data } = await apiClient.get<{ data: { id: string }[] }>('/phone/models', options)
      return [...new Set(data.data.map(item => item.id).filter(Boolean))]
    },
    async model(groupID: number, model: string, temperature: number) {
      return (await apiClient.put<PhoneState>('/phone/model', { group_id: groupID, model, temperature }, options)).data
    },
    async selectImageGroup(groupID: number, verification?: ApiKeyVerificationPayload) {
      return (await apiClient.post<PhoneState>('/phone/image-group', { group_id: groupID, verification }, options)).data
    },
    async imageModels() {
      return (await apiClient.get<{ models: string[] }>('/phone/image-models', options)).data.models
    },
    async imageSettings(settings: PhoneImageSettings) {
      return (await apiClient.put<PhoneState>('/phone/image-settings', settings, options)).data
    },
    async image({ group_id, model, prompt, request_id, trigger, reference_images }: PhoneImageRequest) {
      const body: Record<string, unknown> = { group_id, model, prompt, request_id, trigger }
      if (Array.isArray(reference_images) && reference_images.length > 0) {
        body.reference_images = reference_images
      }
      return (await apiClient.post<{ image: string }>('/phone/image', body, { ...options, timeout: 360000 })).data
    },
    async selectVideoGroup(groupID: number, verification?: ApiKeyVerificationPayload) {
      return (await apiClient.post<PhoneState>('/phone/video-group', { group_id: groupID, verification }, options)).data
    },
    async videoModels() {
      return (await apiClient.get<{ models: string[] }>('/phone/video-models', options)).data.models
    },
    async videoSettings(settings: PhoneVideoSettings) {
      return (await apiClient.put<PhoneState>('/phone/video-settings', settings, options)).data
    },
    async createVideo(request: PhoneVideoRequest) {
      const body: Record<string, unknown> = {
        group_id: request.group_id,
        model: request.model,
        prompt: request.prompt,
        resolution: request.resolution,
        duration: request.duration,
      }
      if (request.aspect_ratio) body.aspect_ratio = request.aspect_ratio
      if (Array.isArray(request.reference_images) && request.reference_images.length > 0) {
        body.reference_images = request.reference_images
      }
      return (await apiClient.post<PhoneVideoTask>('/phone/video', body, { ...options, timeout: 180000 })).data
    },
    async videoStatus(taskID: string) {
      return (await apiClient.get<PhoneVideoTask>(`/phone/video/${encodeURIComponent(taskID)}`, { ...options, timeout: 60000 })).data
    },
    async videoContent(taskID: string) {
      const resp = await apiClient.get<ArrayBuffer>(`/phone/video/${encodeURIComponent(taskID)}/content`, {
        ...options,
        responseType: 'arraybuffer',
        timeout: 360000,
      })
      const contentType = String(resp.headers?.['content-type'] || 'video/mp4').split(';')[0].trim() || 'video/mp4'
      return { buffer: resp.data, type: contentType }
    },
    async chat({ group_id, model, messages }: PhoneTurn) {
      return (await apiClient.post('/phone/chat', { group_id, model, messages }, { ...options, timeout: 180000 })).data
    },
  }
}
