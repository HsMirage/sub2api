/**
 * Admin Mirage Space (Phone) Analytics API endpoints
 * Strictly administrator-only aggregated usage, token, cost, and storage metrics.
 */

import { apiClient } from '../client'

export type PhoneUserStage = 'browsing' | 'engaged' | 'active_ai' | 'paid_storage'
export type PhoneUserStageFilter = 'all' | PhoneUserStage
export type PhoneUserSortBy =
  | 'actual_cost'
  | 'total_tokens'
  | 'requests'
  | 'used_bytes'
  | 'revision'
  | 'last_call_at'
  | 'last_seen_at'
  | 'created_at'

export interface PhoneAdminSummary {
  total_users: number
  new_users_today: number
  new_users_in_range: number
  active_seen_users_in_range: number
  active_ai_users_in_range: number
  dau_ai: number
  wau_ai: number
  mau_ai: number
  browsing_only_users: number
  engaged_users: number
  ai_caller_users: number
  chat_bound_users: number
  image_bound_users: number
  video_bound_users: number
  paid_storage_users: number
  total_storage_orders: number
  storage_revenue_cents: number
  storage_revenue_range_cents: number
  total_used_bytes: number
  total_quota_bytes: number
  range_requests: number
  range_chat_requests: number
  range_image_count: number
  range_video_count: number
  range_input_tokens: number
  range_output_tokens: number
  range_cache_creation_tokens: number
  range_cache_read_tokens: number
  range_total_tokens: number
  range_actual_cost: number
  range_total_cost: number
  range_account_cost: number
  range_avg_duration_ms: number
  all_time_requests: number
  all_time_total_tokens: number
  all_time_actual_cost: number
  all_time_total_cost: number
  all_time_account_cost: number
  all_time_image_count: number
  all_time_video_count: number
}

export interface PhoneAdminFunnel {
  entered_users: number
  edited_users: number
  bound_group_users: number
  ai_caller_users: number
  paid_storage_users: number
}

export interface PhoneAdminTrendPoint {
  date: string
  new_users: number
  active_users: number
  requests: number
  input_tokens: number
  output_tokens: number
  cache_tokens: number
  total_tokens: number
  actual_cost: number
  total_cost: number
  image_count: number
  video_count: number
}

export interface PhoneAdminModelBreakdown {
  model: string
  category: 'chat' | 'image' | 'video' | string
  users: number
  requests: number
  input_tokens: number
  output_tokens: number
  cache_tokens: number
  total_tokens: number
  actual_cost: number
  total_cost: number
  image_count: number
  video_count: number
  avg_duration_ms: number
}

export interface PhoneAdminStoragePlan {
  plan_gb: number
  users: number
  used_bytes: number
}

export interface PhoneAdminOverview {
  summary: PhoneAdminSummary
  funnel: PhoneAdminFunnel
  trend: PhoneAdminTrendPoint[]
  models: PhoneAdminModelBreakdown[]
  storage_plans: PhoneAdminStoragePlan[]
  generated_at: string
}

export interface PhoneAdminUserItem {
  user_id: number
  email: string
  username: string
  role: string
  status: string
  balance: number
  stage: PhoneUserStage
  revision: number
  used_bytes: number
  plan_gb: number
  paid_until: string | null
  storage_orders_count: number
  storage_spent_cents: number
  chat_model: string
  image_model: string
  image_mode: string
  video_model: string
  group_id: number
  image_group_id: number
  video_group_id: number
  requests: number
  input_tokens: number
  output_tokens: number
  cache_creation_tokens: number
  cache_read_tokens: number
  total_tokens: number
  actual_cost: number
  total_cost: number
  account_cost: number
  image_count: number
  video_count: number
  avg_duration_ms: number
  last_call_at: string | null
  last_seen_at: string
  created_at: string
}

export interface PhoneAdminUsersResult {
  items: PhoneAdminUserItem[]
  total: number
  page: number
  page_size: number
  pages: number
}

export interface PhoneOverviewParams {
  start_date?: string
  end_date?: string
  timezone?: string
  exclude_admins?: boolean
  refresh?: boolean
}

export interface PhoneUsersParams {
  start_date?: string
  end_date?: string
  timezone?: string
  search?: string
  stage?: PhoneUserStageFilter
  exclude_admins?: boolean
  sort_by?: PhoneUserSortBy
  sort_order?: 'asc' | 'desc'
  page?: number
  page_size?: number
}

export async function getOverview(params?: PhoneOverviewParams): Promise<PhoneAdminOverview> {
  const { data } = await apiClient.get<PhoneAdminOverview>('/admin/phone/overview', { params })
  return data
}

export async function listUsers(params?: PhoneUsersParams): Promise<PhoneAdminUsersResult> {
  const { data } = await apiClient.get<PhoneAdminUsersResult>('/admin/phone/users', { params })
  return data
}

export default {
  getOverview,
  listUsers
}
