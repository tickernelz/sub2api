import { apiClient } from '../client'

export interface MLAILoginStartRequest {
  proxy_id?: number
  label?: string
  base_url?: string
}

export interface MLAILoginStartResponse {
  login_id: string
  authorize_url: string
  state: string
  expires_in: number
}

export interface MLAILoginCompleteRequest {
  login_id: string
  callback?: string
  code?: string
  name?: string
  notes?: string
  proxy_id?: number
  base_url?: string
  group_ids?: number[]
  credentials?: Record<string, unknown>
  extra?: Record<string, unknown>
  concurrency?: number
  priority?: number
  rate_multiplier?: number | null
  load_factor?: number
  expires_at?: number | null
  auto_pause_on_expired?: boolean
}

export interface MLAILoginCompleteResponse {
  account: Record<string, unknown>
  email?: string
  name?: string
}

export interface MLAILoginAccountOptions {
  name?: string
  notes?: string
  concurrency?: number
  priority?: number
  group_ids?: number[]
  rate_multiplier?: number
  load_factor?: number
  expires_at?: number | null
  auto_pause_on_expired?: boolean
  credentials?: Record<string, unknown>
  extra?: Record<string, unknown>
}

export async function startLogin(payload: MLAILoginStartRequest = {}): Promise<MLAILoginStartResponse> {
  const { data } = await apiClient.post<MLAILoginStartResponse>('/admin/mlai/oauth/login/start', payload)
  return data
}

export async function completeLogin(payload: MLAILoginCompleteRequest): Promise<MLAILoginCompleteResponse> {
  const { data } = await apiClient.post<MLAILoginCompleteResponse>('/admin/mlai/oauth/login/complete', payload)
  return data
}

export default {
  startLogin,
  completeLogin,
}
