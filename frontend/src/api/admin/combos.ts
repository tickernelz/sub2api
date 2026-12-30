import { apiClient } from '../client'

export type ComboStatus = 'draft' | 'active' | 'disabled'
export type ComboEffort = 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
export type ComboEndpoint = 'messages' | 'count_tokens' | 'chat_completions' | 'responses'

export interface ComboTargetInput {
  group_id: number
  model_id: string
}

export interface ComboTarget extends ComboTargetInput {
  id: number
  combo_id: number
  position: number
}

export interface ComboSummary {
  id: number
  combo_key: string
  display_name: string
  status: ComboStatus
  revision: number
  default_effort: ComboEffort | ''
  allow_vision: boolean
  allow_video_read: boolean
  scope_all_groups: boolean
  target_count: number
  first_target?: ComboTarget
  updated_at: string
}

export interface ComboModel {
  id: number
  combo_key: string
  display_name: string
  description: string
  status: ComboStatus
  revision: number
  default_effort: ComboEffort | ''
  allow_vision: boolean
  allow_video_read: boolean
  system_instruction: string
  scope_all_groups: boolean
  access_group_ids: number[] | null
  targets: ComboTarget[] | null
  updated_at: string
}

export interface ComboPayload {
  combo_key: string
  display_name: string
  description: string
  status: ComboStatus
  default_effort: ComboEffort | ''
  allow_vision: boolean
  allow_video_read: boolean
  system_instruction: string
  scope_all_groups: boolean
  access_group_ids: number[]
  targets: ComboTargetInput[]
  revision?: number
}

export interface ComboPreviewRequest {
  default_effort: ComboEffort | ''
  allow_vision: boolean
  allow_video_read: boolean
  scope_all_groups: boolean
  access_group_ids: number[]
  targets: ComboTargetInput[]
  endpoint: ComboEndpoint
  access_group_id?: number
  has_image: boolean
  has_video: boolean
  requested_effort: ComboEffort | ''
}

export interface ComboPreviewRow {
  position: number
  group_id: number
  model_id: string
  platform: string
  state: 'selected' | 'fallback' | 'skipped'
  order: number
  skip_reason?: string
  ready_accounts: number
  total_accounts: number
  supports_vision: boolean
  supports_video_read: boolean
  effort_levels: string[]
  target_effort: string
  effective_effort: string
  effort_omitted: boolean
  resting_until?: string
}

export interface ComboPreview {
  endpoint: ComboEndpoint
  rejected: boolean
  reason?: string
  media: string[] | null
  rows: ComboPreviewRow[]
}

export async function list(): Promise<ComboSummary[]> {
  const { data } = await apiClient.get<ComboSummary[] | null>('/admin/combos', {
    params: { include_inactive: true }
  })
  return data ?? []
}

export async function get(id: number): Promise<ComboModel> {
  const { data } = await apiClient.get<ComboModel>(`/admin/combos/${id}`)
  return data
}

export async function create(payload: ComboPayload): Promise<ComboModel> {
  const { data } = await apiClient.post<ComboModel>('/admin/combos', payload)
  return data
}

export async function update(id: number, payload: ComboPayload): Promise<ComboModel> {
  const { data } = await apiClient.put<ComboModel>(`/admin/combos/${id}`, payload)
  return data
}

export async function setStatus(id: number, status: ComboStatus, revision: number): Promise<ComboModel> {
  const { data } = await apiClient.patch<ComboModel>(`/admin/combos/${id}/status`, { status, revision })
  return data
}

export async function remove(id: number): Promise<void> {
  await apiClient.delete(`/admin/combos/${id}`)
}

export async function preview(payload: ComboPreviewRequest, signal?: AbortSignal): Promise<ComboPreview> {
  const { data } = await apiClient.post<ComboPreview>('/admin/combos/preview', payload, { signal })
  return data
}

export default { list, get, create, update, setStatus, remove, preview }
