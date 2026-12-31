import { apiClient } from '../client'
import type { GroupPlatform } from '@/types'

export type ComboStatus = 'draft' | 'active' | 'disabled'
export type ComboEffort = 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
export type ComboEndpoint = 'messages' | 'count_tokens' | 'chat_completions' | 'responses'

export type ComboCapabilityMode = 'auto' | 'yes' | 'no'

export interface ComboTargetRef {
  group_id: number
  model_id: string
}

export interface ComboTargetInput extends ComboTargetRef {
  vision_mode: ComboCapabilityMode
  video_mode: ComboCapabilityMode
  registry_model: string
  effort_levels: ComboEffort[] | null
  effort_override: ComboEffort | ''
  excluded_account_ids: number[]
}

export interface ComboForcedTarget {
  forced_group_id: number
  forced_model_id: string
}

export interface ComboTarget extends ComboTargetInput {
  id: number
  combo_id: number
  position: number
}

export interface ComboSummary extends ComboForcedTarget {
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

export interface ComboModel extends ComboForcedTarget {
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

export interface ComboPayload extends ComboForcedTarget {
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

export interface ComboPreviewRequest extends ComboForcedTarget {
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
  has_tools: boolean
  requested_effort: ComboEffort | ''
}

export interface ComboPreviewRow extends ComboTargetRef {
  position: number
  platform: string
  state: 'selected' | 'fallback' | 'skipped'
  order: number
  skip_reason?: string
  ready_accounts: number
  total_accounts: number
  excluded_accounts: number
  supports_vision: boolean
  supports_video_read: boolean
  video_endpoints: ComboEndpoint[]
  video_paths: ComboEndpoint[]
  effort_levels: ComboEffort[]
  effort_known: boolean
  vision_known: boolean
  registry_models: string[]
  unmatched_models: string[]
  target_effort: string
  effective_effort: string
  effort_omitted: boolean
  effort_forced: boolean
  forced: boolean
  resting_until?: string
}

export interface ComboPreview {
  endpoint: ComboEndpoint
  rejected: boolean
  reason?: string
  media: string[] | null
  rows: ComboPreviewRow[]
}

export type ComboDiagnosticsPeriod = '1h' | '24h' | '7d'

export interface ComboTargetMetrics extends ComboTargetRef {
  position: number
  excluded_accounts: number
  attempts: number
  successes: number
  canceled: number
  success_rate: number | null
  latency_p50_ms: number | null
  latency_p95_ms: number | null
  first_token_p50_ms: number | null
  first_token_p95_ms: number | null
  fallback_in: number
  fallback_out: number
  errors: Record<string, number>
  last_error_class?: string
  last_error_at?: string
  advice?: 'errors' | 'latency'
}

export interface ComboAttemptError extends ComboTargetRef {
  id: number
  error_class: string
  duration_ms: number
  created_at: string
}

export interface ComboDiagnostics {
  totals: { requests: number; succeeded: number; canceled: number; fallbacks: number }
  targets: ComboTargetMetrics[]
  trend: Array<{ at: string; requests: number; failed: number }>
  recent_errors: ComboAttemptError[]
}

export type ComboAccountStatus = 'ready' | 'paused' | 'expired' | 'rate_limited' | 'cooling_down' | 'quota_exceeded'

export interface ComboModelAccount {
  id: number
  name: string
  platform: GroupPlatform
  upstream_model: string
  status: ComboAccountStatus
}

export interface ComboGroupModel {
  model_id: string
  ready_accounts: number
  accounts: ComboModelAccount[]
}

export async function groupModels(groupId: number, model?: string): Promise<ComboGroupModel[]> {
  const { data } = await apiClient.get<ComboGroupModel[]>('/admin/combos/models', { params: { group_id: groupId, model } })
  return data
}

export interface ComboRegistryModel {
  id: string
  name: string
  effort_known: boolean
  effort_levels: ComboEffort[]
  image: boolean | null
  video: boolean | null
}

export async function searchRegistry(query: string): Promise<{ updated_at: string | null; models: ComboRegistryModel[] }> {
  const { data } = await apiClient.get<{ updated_at: string | null; models: ComboRegistryModel[] }>('/admin/combos/registry', {
    params: { q: query }
  })
  return data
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

export async function forceTarget(id: number, target: ComboTargetRef | null, revision: number): Promise<ComboModel> {
  const { data } = await apiClient.patch<ComboModel>(`/admin/combos/${id}/force`, {
    group_id: target?.group_id ?? 0,
    model_id: target?.model_id ?? '',
    revision
  })
  return data
}

export async function duplicate(id: number): Promise<ComboModel> {
  const { data } = await apiClient.post<ComboModel>(`/admin/combos/${id}/duplicate`)
  return data
}

export type ComboTestEndpoint = Exclude<ComboEndpoint, 'count_tokens'>

export interface ComboTestAttempt extends ComboTargetRef {
  upstream_model: string
  account_id: number
  account_name: string
  effort: ComboEffort | 'none' | ''
  success: boolean
  status_code: number
  error_class: string
  message: string
  duration_ms: number
}

export interface ComboTestResult {
  success: boolean
  answer: string
  truncated: boolean
  status_code: number
  error: string
  api_key_name: string
  duration_ms: number
  attempts: ComboTestAttempt[]
}

const TEST_TIMEOUT_MS = 100_000

export async function test(id: number, endpoint: ComboTestEndpoint, prompt: string, signal?: AbortSignal): Promise<ComboTestResult> {
  const { data } = await apiClient.post<ComboTestResult>(`/admin/combos/${id}/test`, { endpoint, prompt }, { signal, timeout: TEST_TIMEOUT_MS })
  return data
}

export async function remove(id: number): Promise<void> {
  await apiClient.delete(`/admin/combos/${id}`)
}

export async function preview(payload: ComboPreviewRequest, signal?: AbortSignal): Promise<ComboPreview> {
  const { data } = await apiClient.post<ComboPreview>('/admin/combos/preview', payload, { signal })
  return data
}

export async function diagnostics(
  id: number,
  period: ComboDiagnosticsPeriod,
  endpoint: ComboEndpoint | '' = '',
  signal?: AbortSignal
): Promise<ComboDiagnostics> {
  const { data } = await apiClient.get<ComboDiagnostics>(`/admin/combos/${id}/diagnostics`, {
    params: { period, endpoint: endpoint || undefined },
    signal
  })
  return data
}

export default { list, get, create, update, setStatus, forceTarget, duplicate, test, remove, preview, diagnostics, groupModels, searchRegistry }
