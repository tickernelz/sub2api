import type {
  ComboEffort,
  ComboEndpoint,
  ComboForcedTarget,
  ComboModel,
  ComboPayload,
  ComboPreviewRequest,
  ComboStatus,
  ComboTargetInput,
  ComboTargetRef
} from '@/api/admin/combos'

export const COMBO_EFFORTS: ComboEffort[] = ['minimal', 'low', 'medium', 'high', 'xhigh', 'max']
export const COMBO_TARGET_LIMIT = 50

const COMBO_KEY_PATTERN = /^[a-z0-9][a-z0-9._-]{1,99}$/

export type ComboMediaInput = 'text' | 'image' | 'video' | 'image_video'

export interface ComboForm {
  comboKey: string
  displayName: string
  description: string
  status: ComboStatus
  defaultEffort: ComboEffort | ''
  allowVision: boolean
  allowVideoRead: boolean
  systemInstruction: string
  scopeAllGroups: boolean
  accessGroupIds: number[]
  targets: ComboTargetInput[]
  forcedTarget: ComboTargetRef | null
}

export interface ComboPreviewOptions {
  endpoint: ComboEndpoint
  media: ComboMediaInput
  tools: boolean
  requestedEffort: ComboEffort | ''
}

export type ComboFormField = 'comboKey' | 'targets' | 'access'
export type ComboFormErrors = Partial<Record<ComboFormField, string>>

export function emptyComboForm(): ComboForm {
  return {
    comboKey: '',
    displayName: '',
    description: '',
    status: 'draft',
    defaultEffort: '',
    allowVision: true,
    allowVideoRead: false,
    systemInstruction: '',
    scopeAllGroups: true,
    accessGroupIds: [],
    targets: [],
    forcedTarget: null
  }
}

export function comboFormFrom(combo: ComboModel): ComboForm {
  return {
    comboKey: combo.combo_key,
    displayName: combo.display_name,
    description: combo.description,
    status: combo.status,
    defaultEffort: combo.default_effort,
    allowVision: combo.allow_vision,
    allowVideoRead: combo.allow_video_read,
    systemInstruction: combo.system_instruction,
    scopeAllGroups: combo.scope_all_groups,
    accessGroupIds: [...(combo.access_group_ids ?? [])],
    targets: (combo.targets ?? []).map(comboTargetInput),
    forcedTarget: combo.forced_group_id ? { group_id: combo.forced_group_id, model_id: combo.forced_model_id } : null
  }
}

export function comboPayloadFrom(form: ComboForm, revision?: number): ComboPayload {
  return {
    combo_key: form.comboKey.trim().toLowerCase(),
    display_name: form.displayName.trim(),
    description: form.description.trim(),
    status: form.status,
    default_effort: form.defaultEffort,
    allow_vision: form.allowVision,
    allow_video_read: form.allowVideoRead,
    system_instruction: form.systemInstruction,
    scope_all_groups: form.scopeAllGroups,
    access_group_ids: form.scopeAllGroups ? [] : [...form.accessGroupIds],
    targets: form.targets.map(comboTargetInput),
    ...forcedFields(form),
    ...(revision === undefined ? {} : { revision })
  }
}

export function comboPreviewRequestFrom(form: ComboForm, options: ComboPreviewOptions): ComboPreviewRequest {
  const scopeAllGroups = form.scopeAllGroups || form.accessGroupIds.length === 0
  return {
    default_effort: form.defaultEffort,
    allow_vision: form.allowVision,
    allow_video_read: form.allowVideoRead,
    scope_all_groups: scopeAllGroups,
    access_group_ids: scopeAllGroups ? [] : [...form.accessGroupIds],
    targets: form.targets.map(comboTargetInput),
    ...forcedFields(form),
    endpoint: options.endpoint,
    has_image: options.media === 'image' || options.media === 'image_video',
    has_video: options.media === 'video' || options.media === 'image_video',
    has_tools: options.tools,
    requested_effort: options.requestedEffort
  }
}

export function isComboTarget(target: ComboTargetRef, other: ComboTargetRef | null): boolean {
  return other !== null && comboTargetKey(target) === comboTargetKey(other)
}

function forcedFields(form: ComboForm): ComboForcedTarget {
  const forced = form.targets.find((target) => isComboTarget(target, form.forcedTarget))
  return { forced_group_id: forced?.group_id ?? 0, forced_model_id: forced?.model_id ?? '' }
}

export function comboTargetInput({
  group_id,
  model_id,
  vision_mode,
  video_mode,
  registry_model,
  effort_levels,
  effort_override,
  excluded_account_ids
}: ComboTargetInput): ComboTargetInput {
  return { group_id, model_id, vision_mode, video_mode, registry_model, effort_levels, effort_override, excluded_account_ids: [...excluded_account_ids] }
}

export function comboTargetKey(target: ComboTargetRef): string {
  return `${target.group_id}|${target.model_id.trim().toLowerCase()}`
}

export function suggestComboKey(name: string): string {
  return name
    .normalize('NFKD')
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^[^a-z0-9]+|-+$/g, '')
    .slice(0, 100)
}

export function validateComboForm(form: ComboForm): ComboFormErrors {
  const errors: ComboFormErrors = {}
  const key = form.comboKey.trim().toLowerCase()
  if (!key) {
    errors.comboKey = 'keyRequired'
  } else if (!COMBO_KEY_PATTERN.test(key)) {
    errors.comboKey = 'keyFormat'
  } else if (form.targets.some((target) => target.model_id.trim().toLowerCase() === key)) {
    errors.comboKey = 'keySelfReference'
  }
  if (form.targets.length === 0) {
    errors.targets = 'targetsRequired'
  }
  if (!form.scopeAllGroups && form.accessGroupIds.length === 0) {
    errors.access = 'accessRequired'
  }
  return errors
}

export function moveComboTarget(targets: ComboTargetInput[], from: number, to: number): ComboTargetInput[] {
  if (from === to || from < 0 || to < 0 || from >= targets.length || to >= targets.length) {
    return targets
  }
  const next = [...targets]
  const [moved] = next.splice(from, 1)
  next.splice(to, 0, moved)
  return next
}

export function formatComboRate(rate: number | null): string {
  return rate === null ? '–' : `${(rate * 100).toFixed(rate === 1 || rate === 0 ? 0 : 1)}%`
}

export function formatComboDuration(milliseconds: number | null): string {
  if (milliseconds === null) return '–'
  return milliseconds < 1000 ? `${Math.round(milliseconds)} ms` : `${(milliseconds / 1000).toFixed(1)} s`
}
