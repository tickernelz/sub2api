<template>
  <BaseDialog
    :show="show"
    :title="comboId ? t('admin.combos.editor.editTitle') : t('admin.combos.editor.createTitle')"
    width="full"
    @close="requestClose"
  >
    <div v-if="loading" class="flex justify-center py-16"><LoadingSpinner /></div>
    <div v-else-if="loadError" class="py-10 text-center">
      <p class="text-sm text-red-600 dark:text-red-400">{{ loadError }}</p>
      <button type="button" class="btn btn-secondary mt-4" @click="load">{{ t('admin.combos.retry') }}</button>
    </div>
    <form v-else id="combo-form" class="grid gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]" novalidate @submit.prevent="save">
      <div class="min-w-0 space-y-6">
        <div
          v-if="conflict"
          role="alert"
          class="rounded-xl border border-amber-300 bg-amber-50 p-4 text-sm text-amber-900 dark:border-amber-700 dark:bg-amber-900/20 dark:text-amber-200"
        >
          <p>{{ t('admin.combos.editor.conflict') }}</p>
          <div class="mt-3 flex flex-wrap gap-2">
            <button type="button" class="btn btn-secondary btn-sm" @click="load">{{ t('admin.combos.editor.conflictReload') }}</button>
            <button type="button" class="btn btn-secondary btn-sm" @click="keepDraft">{{ t('admin.combos.editor.conflictKeep') }}</button>
          </div>
        </div>
        <p v-if="saveError" role="alert" class="rounded-xl bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/30 dark:text-red-300">
          {{ saveError }}
        </p>

        <section class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label" for="combo-name">{{ t('admin.combos.editor.name') }}</label>
            <input
              id="combo-name"
              v-model="form.displayName"
              class="input"
              autocomplete="off"
              :placeholder="t('admin.combos.editor.namePlaceholder')"
              @input="syncKey"
            />
          </div>
          <div>
            <label class="input-label" for="combo-key">{{ t('admin.combos.editor.key') }}</label>
            <input
              id="combo-key"
              v-model="form.comboKey"
              class="input font-mono"
              :class="visibleErrors.comboKey ? 'input-error' : ''"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
              :aria-invalid="Boolean(visibleErrors.comboKey)"
              aria-describedby="combo-key-hint"
              @input="keyEdited = true"
            />
            <p id="combo-key-hint" class="mt-1 text-xs" :class="hintClass(visibleErrors.comboKey)">
              {{ visibleErrors.comboKey ? t(`admin.combos.validation.${visibleErrors.comboKey}`) : t('admin.combos.editor.keyHint') }}
            </p>
          </div>
        </section>

        <section>
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.combos.editor.models') }}</h4>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.editor.modelsHint') }}</p>
          <div class="mt-3 grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] sm:items-end">
            <div>
              <label class="input-label" for="combo-add-group">{{ t('admin.combos.editor.group') }}</label>
              <Select
                id="combo-add-group"
                v-model="pickedGroupId"
                :options="targetGroupOptions"
                searchable
                :placeholder="t('admin.combos.editor.groupPlaceholder')"
              />
            </div>
            <div>
              <label class="input-label" for="combo-add-model">{{ t('admin.combos.editor.model') }}</label>
              <Select
                id="combo-add-model"
                v-model="pickedModel"
                :options="modelOptions"
                searchable
                creatable
                :creatable-prefix="t('admin.combos.editor.useModel')"
                :disabled="!pickedGroupId"
                :loading="modelsLoading"
                :placeholder="modelsLoading ? t('admin.combos.preview.loading') : t('admin.combos.editor.modelPlaceholder')"
              >
                <template #option="{ option, selected }">
                  <span v-if="option._creatable" class="select-option-label italic text-gray-500 dark:text-dark-300">{{ option.label }}</span>
                  <ComboModelOption v-else :model="option.model as ComboGroupModel" :selected="selected" />
                </template>
              </Select>
            </div>
            <button type="button" class="btn btn-secondary" :disabled="!canAdd" data-test="combo-add-target" @click="addTarget">
              <Icon name="plus" size="sm" class="mr-1" />{{ t('admin.combos.editor.add') }}
            </button>
          </div>
          <p v-if="modelsError" class="mt-2 text-xs text-red-600 dark:text-red-400">{{ modelsError }}</p>
          <p v-else-if="pickedDuplicate" class="mt-2 text-xs text-amber-700 dark:text-amber-400">{{ t('admin.combos.editor.duplicate') }}</p>
          <ComboModelAccounts v-if="pickedEntry" :model="pickedEntry" />
          <p v-if="visibleErrors.targets" class="mt-2 text-xs text-red-600 dark:text-red-400">
            {{ t(`admin.combos.validation.${visibleErrors.targets}`) }}
          </p>
          <ComboTargetList v-if="form.targets.length" v-model="form.targets" v-model:forced="form.forcedTarget" class="mt-3" :groups="groups" :preview-rows="preview?.rows ?? []" :metrics="metrics" />
          <p
            v-else
            class="mt-3 rounded-xl border border-dashed border-gray-300 p-6 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-gray-400"
          >
            {{ t('admin.combos.editor.targetsEmpty') }}
          </p>
        </section>

        <section>
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.combos.editor.behavior') }}</h4>
          <div class="mt-3 space-y-4">
            <div class="flex items-start justify-between gap-4">
              <div>
                <p class="text-sm text-gray-900 dark:text-gray-100">{{ t('admin.combos.editor.allowVision') }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.editor.allowVisionHint') }}</p>
              </div>
              <Toggle v-model="form.allowVision" :aria-label="t('admin.combos.editor.allowVision')" />
            </div>
            <div class="flex items-start justify-between gap-4">
              <div>
                <p class="text-sm text-gray-900 dark:text-gray-100">{{ t('admin.combos.editor.allowVideo') }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.editor.allowVideoHint') }}</p>
              </div>
              <Toggle v-model="form.allowVideoRead" :aria-label="t('admin.combos.editor.allowVideo')" />
            </div>
            <div class="sm:max-w-sm">
              <label class="input-label" for="combo-effort">{{ t('admin.combos.editor.defaultEffort') }}</label>
              <Select id="combo-effort" v-model="form.defaultEffort" :options="effortOptions" />
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.editor.defaultEffortHint') }}</p>
            </div>
            <div>
              <label class="input-label" for="combo-instruction">{{ t('admin.combos.editor.instruction') }}</label>
              <textarea id="combo-instruction" v-model="form.systemInstruction" class="input min-h-[6rem]" rows="4" />
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.editor.instructionHint') }}</p>
            </div>
          </div>
        </section>

        <details class="rounded-xl border border-gray-200 p-4 dark:border-dark-600" :open="!form.scopeAllGroups || Boolean(visibleErrors.access)">
          <summary class="cursor-pointer text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.combos.editor.advanced') }}</summary>
          <div class="mt-4 space-y-4">
            <div>
              <label class="input-label" for="combo-description">{{ t('admin.combos.editor.description') }}</label>
              <input id="combo-description" v-model="form.description" class="input" autocomplete="off" />
            </div>
            <div class="flex items-start justify-between gap-4">
              <div>
                <p class="text-sm text-gray-900 dark:text-gray-100">{{ t('admin.combos.editor.allGroups') }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.editor.allGroupsHint') }}</p>
              </div>
              <Toggle v-model="form.scopeAllGroups" :aria-label="t('admin.combos.editor.allGroups')" />
            </div>
            <fieldset v-if="!form.scopeAllGroups">
              <legend class="input-label">{{ t('admin.combos.editor.accessGroups') }}</legend>
              <div class="max-h-48 space-y-1 overflow-y-auto rounded-lg border border-gray-200 p-2 dark:border-dark-600">
                <label
                  v-for="group in groups"
                  :key="group.id"
                  class="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-sm text-gray-800 hover:bg-gray-50 dark:text-gray-200 dark:hover:bg-dark-700"
                >
                  <input v-model="form.accessGroupIds" type="checkbox" :value="group.id" class="rounded border-gray-300 text-primary-600" />
                  <PlatformIcon :platform="group.platform" size="xs" />
                  <span>{{ group.name }}</span>
                </label>
              </div>
              <p v-if="visibleErrors.access" class="mt-1 text-xs text-red-600 dark:text-red-400">
                {{ t(`admin.combos.validation.${visibleErrors.access}`) }}
              </p>
            </fieldset>
          </div>
        </details>
      </div>

      <ComboPreviewPanel
        v-model:options="previewOptions"
        class="self-start lg:sticky lg:top-0"
        :preview="preview"
        :groups="groups"
        :loading="previewLoading"
        :has-targets="form.targets.length > 0"
        :error="previewError"
      />
    </form>

    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-between gap-3">
        <p v-if="preview" class="w-full text-xs lg:hidden" :class="selectedRow ? 'text-gray-600 dark:text-gray-300' : 'text-red-600 dark:text-red-400'">
          {{ selectedRow ? t('admin.combos.editor.routeSummary', { model: selectedRow.model_id }) : t('admin.combos.editor.routeSummaryNone') }}
        </p>
        <label v-if="!loading && !loadError" class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
          <Toggle
            :model-value="form.status === 'active'"
            :aria-label="t('admin.combos.editor.activate')"
            @update:model-value="form.status = $event ? 'active' : inactiveStatus"
          />
          {{ form.status === 'active' ? t('admin.combos.status.active') : t(`admin.combos.status.${inactiveStatus}`) }}
        </label>
        <div class="ml-auto flex gap-3">
          <button type="button" class="btn btn-secondary" @click="requestClose">{{ t('common.cancel') }}</button>
          <button type="submit" form="combo-form" class="btn btn-primary" :disabled="saving || loading || Boolean(loadError)">
            {{ saving ? t('admin.combos.editor.saving') : t('common.save') }}
          </button>
        </div>
      </div>
    </template>
  </BaseDialog>

  <ConfirmDialog
    :show="confirmDiscard"
    :title="t('admin.combos.editor.discardTitle')"
    :message="t('admin.combos.editor.discardMessage')"
    :confirm-text="t('admin.combos.editor.discardConfirm')"
    danger
    @confirm="discard"
    @cancel="confirmDiscard = false"
  />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import combosAPI from '@/api/admin/combos'
import type { ComboGroupModel, ComboModel, ComboPreview, ComboStatus, ComboTargetMetrics } from '@/api/admin/combos'
import type { AdminGroup } from '@/types'
import { extractApiErrorCode, extractI18nErrorMessage } from '@/utils/apiError'
import ComboModelAccounts from './ComboModelAccounts.vue'
import ComboModelOption from './ComboModelOption.vue'
import ComboPreviewPanel from './ComboPreviewPanel.vue'
import ComboTargetList from './ComboTargetList.vue'
import {
  COMBO_EFFORTS,
  COMBO_TARGET_LIMIT,
  comboFormFrom,
  comboPayloadFrom,
  comboPreviewRequestFrom,
  comboTargetKey,
  emptyComboForm,
  suggestComboKey,
  validateComboForm
} from './comboForm'
import type { ComboForm, ComboPreviewOptions } from './comboForm'

const PREVIEW_DELAY_MS = 350

const props = defineProps<{
  show: boolean
  comboId: number | null
  groups: AdminGroup[]
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'saved', combo: ComboModel): void
}>()

const { t } = useI18n()

const form = ref<ComboForm>(emptyComboForm())
const revision = ref<number>()
const savedForm = ref('')
const inactiveStatus = ref<ComboStatus>('draft')
const loading = ref(false)
const loadError = ref('')
const saving = ref(false)
const saveError = ref('')
const conflict = ref(false)
const submitted = ref(false)
const keyEdited = ref(false)
const confirmDiscard = ref(false)

const pickedGroupId = ref<number | null>(null)
const pickedModel = ref<string | null>(null)
const models = ref<ComboGroupModel[]>([])
const typedModel = ref<ComboGroupModel | null>(null)
const modelsLoading = ref(false)
const modelsError = ref('')

const previewOptions = ref<ComboPreviewOptions>({ endpoint: 'messages', media: 'text', tools: false, requestedEffort: '' })
const preview = ref<ComboPreview | null>(null)
const metrics = ref<ComboTargetMetrics[]>([])
const previewLoading = ref(false)
const previewError = ref('')
let previewTimer: ReturnType<typeof setTimeout> | undefined
let previewAbort: AbortController | undefined
let modelsRequest = 0
let loadRequest = 0

const errors = computed(() => validateComboForm(form.value))
const visibleErrors = computed(() => (submitted.value ? errors.value : {}))
const dirty = computed(() => JSON.stringify(form.value) !== savedForm.value)

const targetGroupOptions = computed(() =>
  props.groups.map((group) => ({ value: group.id, label: `${group.name} · ${group.platform}` }))
)
const pickedEntry = computed(() => models.value.find((item) => item.model_id === pickedModel.value) ?? typedModel.value)
const modelOptions = computed(() => {
  const picked = pickedModel.value
  const listed = !picked || models.value.some((item) => item.model_id === picked)
  const items = listed ? models.value : [typedModel.value ?? { model_id: picked, ready_accounts: 0, accounts: [] }, ...models.value]
  return items.map((model) => ({
    value: model.model_id,
    label: model.model_id,
    description: model.accounts.map((account) => `${account.name} ${account.upstream_model}`).join(' '),
    model
  }))
})
const effortOptions = computed(() => [
  { value: '', label: t('admin.combos.editor.effortFromClient') },
  ...COMBO_EFFORTS.map((value) => ({ value, label: value }))
])

const selectedRow = computed(() => preview.value?.rows.find((row) => row.state === 'selected'))

const pickedTarget = computed(() =>
  pickedGroupId.value && pickedModel.value?.trim()
    ? {
        group_id: pickedGroupId.value,
        model_id: pickedModel.value.trim(),
        vision_mode: 'auto' as const,
        video_mode: 'auto' as const,
        registry_model: '',
        effort_levels: null,
        effort_override: '' as const,
        excluded_account_ids: []
      }
    : null
)
const pickedDuplicate = computed(() => {
  const picked = pickedTarget.value
  return Boolean(picked && form.value.targets.some((target) => comboTargetKey(target) === comboTargetKey(picked)))
})
const canAdd = computed(
  () => pickedTarget.value !== null && !pickedDuplicate.value && form.value.targets.length < COMBO_TARGET_LIMIT
)

function hintClass(error?: string) {
  return error ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'
}

function applyForm(next: ComboForm, nextRevision?: number) {
  form.value = next
  revision.value = nextRevision
  savedForm.value = JSON.stringify(next)
  inactiveStatus.value = next.status === 'disabled' || nextRevision !== undefined && next.status === 'active' ? 'disabled' : 'draft'
  submitted.value = false
  saveError.value = ''
  conflict.value = false
  void refreshPreview()
}

async function load() {
  const request = ++loadRequest
  loadError.value = ''
  preview.value = null
  metrics.value = []
  previewError.value = ''
  pickedGroupId.value = null
  keyEdited.value = props.comboId !== null
  if (props.comboId === null) {
    applyForm(emptyComboForm())
    return
  }
  loading.value = true
  try {
    const combo = await combosAPI.get(props.comboId)
    if (request === loadRequest) {
      applyForm(comboFormFrom(combo), combo.revision)
      void loadMetrics(props.comboId)
    }
  } catch (error) {
    if (request === loadRequest) {
      loadError.value = extractI18nErrorMessage(error, t, 'admin.combos.errors', t('admin.combos.loadFailed'))
    }
  } finally {
    if (request === loadRequest) loading.value = false
  }
}

async function loadMetrics(comboId: number) {
  const request = loadRequest
  try {
    const report = await combosAPI.diagnostics(comboId, '24h')
    if (request === loadRequest) metrics.value = report.targets
  } catch {
    metrics.value = []
  }
}

function syncKey() {
  if (!keyEdited.value) form.value.comboKey = suggestComboKey(form.value.displayName)
}

function addTarget() {
  if (!canAdd.value || !pickedTarget.value) return
  form.value.targets = [...form.value.targets, pickedTarget.value]
  pickedModel.value = null
}

async function save() {
  submitted.value = true
  if (saving.value) return
  if (Object.keys(errors.value).length > 0) {
    if (errors.value.comboKey) document.getElementById('combo-key')?.focus()
    return
  }
  saving.value = true
  saveError.value = ''
  try {
    const payload = comboPayloadFrom(form.value, revision.value)
    const saved = props.comboId === null
      ? await combosAPI.create(payload)
      : await combosAPI.update(props.comboId, payload)
    emit('saved', saved)
  } catch (error) {
    if (extractApiErrorCode(error) === 'COMBO_REVISION_CONFLICT') {
      conflict.value = true
    } else {
      saveError.value = extractI18nErrorMessage(error, t, 'admin.combos.errors', t('admin.combos.saveFailed'))
    }
  } finally {
    saving.value = false
  }
}

async function keepDraft() {
  if (props.comboId === null) return
  try {
    revision.value = (await combosAPI.get(props.comboId)).revision
    conflict.value = false
  } catch (error) {
    saveError.value = extractI18nErrorMessage(error, t, 'admin.combos.errors', t('admin.combos.loadFailed'))
  }
}

function requestClose() {
  if (dirty.value && !loading.value && !loadError.value) {
    confirmDiscard.value = true
    return
  }
  emit('close')
}

function discard() {
  confirmDiscard.value = false
  emit('close')
}

async function refreshPreview() {
  previewAbort?.abort()
  if (!props.show || form.value.targets.length === 0) {
    preview.value = null
    previewLoading.value = false
    previewError.value = ''
    return
  }
  const abort = new AbortController()
  previewAbort = abort
  previewLoading.value = true
  try {
    const result = await combosAPI.preview(comboPreviewRequestFrom(form.value, previewOptions.value), abort.signal)
    if (abort.signal.aborted) return
    preview.value = result
    previewError.value = ''
  } catch (error) {
    if (abort.signal.aborted) return
    previewError.value = extractI18nErrorMessage(error, t, 'admin.combos.errors', t('admin.combos.preview.failed'))
  } finally {
    if (!abort.signal.aborted) previewLoading.value = false
  }
}

watch(pickedGroupId, async (groupId) => {
  const request = ++modelsRequest
  pickedModel.value = null
  models.value = []
  modelsError.value = ''
  modelsLoading.value = false
  if (!groupId) return
  modelsLoading.value = true
  try {
    const groupModels = await combosAPI.groupModels(groupId)
    if (request === modelsRequest) models.value = groupModels
  } catch (error) {
    if (request === modelsRequest) {
      modelsError.value = extractI18nErrorMessage(error, t, 'admin.combos.errors', t('admin.combos.editor.modelsFailed'))
    }
  } finally {
    if (request === modelsRequest) modelsLoading.value = false
  }
})

watch(pickedModel, async (model) => {
  typedModel.value = null
  const groupId = pickedGroupId.value
  if (!groupId || !model || models.value.some((item) => item.model_id === model)) return
  try {
    const [match] = await combosAPI.groupModels(groupId, model)
    if (pickedGroupId.value !== groupId || pickedModel.value !== model) return
    typedModel.value = match ?? { model_id: model, ready_accounts: 0, accounts: [] }
  } catch {
    typedModel.value = null
  }
})

watch(
  () => JSON.stringify(comboPreviewRequestFrom(form.value, previewOptions.value)),
  () => {
    clearTimeout(previewTimer)
    previewTimer = setTimeout(refreshPreview, PREVIEW_DELAY_MS)
  }
)

watch(
  () => [props.show, props.comboId],
  () => {
    if (props.show) void load()
    else previewAbort?.abort()
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  clearTimeout(previewTimer)
  previewAbort?.abort()
})
</script>
