<template>
  <section
    class="rounded-xl border border-gray-200 bg-gray-50 p-4 dark:border-dark-600 dark:bg-dark-900/40"
    :aria-label="t('admin.combos.preview.title')"
  >
    <div class="flex items-center justify-between gap-2">
      <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.combos.preview.title') }}</h4>
      <span v-if="loading" class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.preview.loading') }}</span>
    </div>
    <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.preview.hint') }}</p>

    <div class="mt-3 grid gap-3 sm:grid-cols-3 lg:grid-cols-1">
      <div>
        <label class="input-label" for="combo-preview-endpoint">{{ t('admin.combos.preview.endpoint') }}</label>
        <Select
          id="combo-preview-endpoint"
          :model-value="options.endpoint"
          :options="endpointOptions"
          @update:model-value="update({ endpoint: $event as ComboEndpoint })"
        />
      </div>
      <div>
        <label class="input-label" for="combo-preview-media">{{ t('admin.combos.preview.media') }}</label>
        <Select
          id="combo-preview-media"
          :model-value="options.media"
          :options="mediaOptions"
          @update:model-value="update({ media: $event as ComboMediaInput })"
        />
      </div>
      <div>
        <label class="input-label" for="combo-preview-effort">{{ t('admin.combos.preview.clientEffort') }}</label>
        <Select
          id="combo-preview-effort"
          :model-value="options.requestedEffort"
          :options="effortOptions"
          @update:model-value="update({ requestedEffort: $event as ComboEffort | '' })"
        />
      </div>
    </div>
    <label class="mt-3 flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
      <input
        type="checkbox"
        class="rounded border-gray-300 text-primary-600"
        :checked="options.tools"
        data-test="combo-preview-tools"
        @change="update({ tools: ($event.target as HTMLInputElement).checked })"
      />
      {{ t('admin.combos.preview.tools') }}
    </label>

    <div class="mt-4" aria-live="polite">
      <p v-if="error" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <p v-else-if="!preview" class="text-sm text-gray-500 dark:text-gray-400">{{ hasTargets ? t('admin.combos.preview.loading') : t('admin.combos.preview.empty') }}</p>
      <template v-else>
        <p
          class="rounded-lg px-3 py-2 text-sm"
          :class="
            selected
              ? 'bg-emerald-50 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-200'
              : 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
          "
          data-test="combo-preview-summary"
        >
          {{
            selected
              ? t('admin.combos.preview.selected', { model: selected.model_id, group: groupName(selected.group_id) })
              : t('admin.combos.preview.noRoute', { reason: reasonLabel(preview.reason) })
          }}
        </p>
        <ol class="mt-3 space-y-2">
          <li
            v-for="row in orderedRows"
            :key="comboTargetKey(row)"
            class="flex items-start gap-2 text-xs"
            :class="row.state === 'skipped' ? 'text-gray-500 dark:text-gray-400' : 'text-gray-800 dark:text-gray-200'"
          >
            <span class="mt-px w-5 flex-shrink-0 text-right font-semibold tabular-nums">
              {{ row.state === 'skipped' ? '–' : `${row.order}.` }}
            </span>
            <div class="min-w-0">
              <p class="break-all font-medium">{{ row.model_id }}</p>
              <p>{{ groupName(row.group_id) }}</p>
              <p v-if="row.forced" class="text-primary-700 dark:text-primary-300">{{ t('admin.combos.force.badge') }}</p>
              <p v-if="row.state === 'skipped'">{{ t('admin.combos.preview.skipped', { reason: reasonLabel(row.skip_reason) }) }}</p>
              <p v-else-if="row.effective_effort === 'none'">{{ t('admin.combos.preview.effortDropped') }}</p>
              <p v-else-if="row.effort_forced">{{ t('admin.combos.preview.effortFixed', { effective: row.effective_effort }) }}</p>
              <p v-else-if="row.effort_omitted">{{ t(`admin.combos.preview.${row.effort_known ? 'effortOmitted' : 'effortUnknown'}`, { target: row.target_effort }) }}</p>
              <p v-else-if="row.target_effort && row.target_effort !== row.effective_effort">
                {{ t('admin.combos.preview.effortAdapted', { target: row.target_effort, effective: row.effective_effort }) }}
              </p>
              <p v-else-if="row.effective_effort">{{ t('admin.combos.preview.effortExact', { effective: row.effective_effort }) }}</p>
            </div>
          </li>
        </ol>
      </template>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import type { AdminGroup } from '@/types'
import type { ComboEffort, ComboEndpoint, ComboPreview } from '@/api/admin/combos'
import { COMBO_EFFORTS, comboTargetKey } from './comboForm'
import type { ComboMediaInput, ComboPreviewOptions } from './comboForm'

const props = defineProps<{
  options: ComboPreviewOptions
  preview: ComboPreview | null
  groups: AdminGroup[]
  loading: boolean
  hasTargets: boolean
  error: string
}>()

const emit = defineEmits<{
  (e: 'update:options', value: ComboPreviewOptions): void
}>()

const { t, te } = useI18n()

const endpointOptions = computed(() =>
  (['messages', 'chat_completions', 'responses', 'count_tokens'] as ComboEndpoint[]).map((value) => ({
    value,
    label: t(`admin.combos.endpoints.${value}`)
  }))
)
const mediaOptions = computed(() =>
  (['text', 'image', 'video', 'image_video'] as ComboMediaInput[]).map((value) => ({
    value,
    label: t(`admin.combos.media.${value}`)
  }))
)
const effortOptions = computed(() => [
  { value: '', label: t('admin.combos.preview.effortUnset') },
  ...COMBO_EFFORTS.map((value) => ({ value, label: value }))
])

const selected = computed(() => props.preview?.rows.find((row) => row.state === 'selected'))
const orderedRows = computed(() => {
  const rows = props.preview?.rows ?? []
  return [
    ...rows.filter((row) => row.state !== 'skipped').sort((a, b) => a.order - b.order),
    ...rows.filter((row) => row.state === 'skipped')
  ]
})

function groupName(id: number) {
  return props.groups.find((group) => group.id === id)?.name ?? t('admin.combos.editor.unknownGroup', { id })
}

function reasonLabel(reason?: string) {
  const key = `admin.combos.reasons.${reason}`
  return reason && te(key) ? t(key) : t('admin.combos.reasons.no_ready_accounts')
}

function update(change: Partial<ComboPreviewOptions>) {
  emit('update:options', { ...props.options, ...change })
}
</script>
