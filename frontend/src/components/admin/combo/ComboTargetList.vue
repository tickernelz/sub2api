<template>
  <div>
    <p class="sr-only" role="status" aria-live="polite">{{ announcement }}</p>
    <VueDraggable
      v-model="sortableTargets"
      tag="ol"
      handle=".combo-drag-handle"
      :animation="150"
      class="space-y-2"
      :aria-label="t('admin.combos.editor.priorityList')"
    >
      <li
        v-for="(target, index) in sortableTargets"
        :key="comboTargetKey(target)"
        class="rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-600 dark:bg-dark-800"
        :data-test="`combo-target-${index}`"
      >
        <div class="flex items-start gap-2 sm:gap-3">
          <span
            class="combo-drag-handle mt-1 hidden cursor-grab touch-none text-gray-400 active:cursor-grabbing sm:block"
            :title="t('admin.combos.editor.dragHint')"
            aria-hidden="true"
          >
            <Icon name="menu" size="md" />
          </span>
          <span
            class="flex h-7 w-7 flex-shrink-0 items-center justify-center rounded-full bg-primary-50 text-xs font-semibold tabular-nums text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
          >
            {{ index + 1 }}
          </span>
          <div class="min-w-0 flex-1">
            <p class="break-all text-sm font-medium text-gray-900 dark:text-white">{{ target.model_id }}</p>
            <p class="mt-0.5 flex items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400">
              <PlatformIcon v-if="groupOf(target)" :platform="groupOf(target)!.platform" size="xs" />
              <span class="break-words">{{ groupOf(target)?.name ?? t('admin.combos.editor.unknownGroup', { id: target.group_id }) }}</span>
            </p>
            <p v-if="metricsOf(target)?.attempts" class="mt-1 text-xs" :class="metricsOf(target)!.advice ? 'text-amber-700 dark:text-amber-400' : 'text-gray-500 dark:text-gray-400'">
              {{
                t('admin.combos.editor.lastDay', {
                  rate: formatComboRate(metricsOf(target)!.success_rate),
                  latency: formatComboDuration(metricsOf(target)!.latency_p50_ms),
                  errors: errorCount(metricsOf(target)!)
                })
              }}
              <template v-if="metricsOf(target)!.advice">{{ t(`admin.combos.diagnostics.advice.${metricsOf(target)!.advice}`) }}</template>
            </p>
            <div v-if="rowOf(target)" class="mt-2 flex flex-wrap items-center gap-1.5 text-xs">
              <span class="combo-chip" :class="readyClass(rowOf(target)!)">
                {{ t('admin.combos.editor.accountsReady', { ready: rowOf(target)!.ready_accounts, total: rowOf(target)!.total_accounts }) }}
              </span>
              <span class="combo-chip combo-chip-neutral">
                {{ t('admin.combos.editor.visionLabel') }}: {{ capabilityLabel(rowOf(target)!, target.vision_mode, rowOf(target)!.supports_vision) }}
              </span>
              <span v-if="showsVideo(target)" class="combo-chip combo-chip-neutral">
                {{ t('admin.combos.editor.videoLabel') }}: {{ capabilityLabel(rowOf(target)!, target.video_mode, rowOf(target)!.supports_video_read) }}
              </span>
              <span class="combo-chip combo-chip-neutral">
                {{
                  rowOf(target)!.effort_levels.length > 0
                    ? t('admin.combos.editor.effortUpTo', { level: rowOf(target)!.effort_levels[rowOf(target)!.effort_levels.length - 1] })
                    : t('admin.combos.editor.effortNone')
                }}
              </span>
            </div>
            <div class="mt-2 flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-gray-600 dark:text-gray-300">
              <label class="flex items-center gap-2">
                {{ t('admin.combos.editor.readsImages') }}
                <select
                  class="input w-auto py-1 text-xs"
                  :value="target.vision_mode"
                  :aria-label="t('admin.combos.editor.readsImagesFor', { model: target.model_id })"
                  :data-test="`combo-vision-${index}`"
                  @change="setMode(index, 'vision_mode', $event)"
                >
                  <option v-for="mode in capabilityModes" :key="mode" :value="mode">{{ t(`admin.combos.capability.modes.${mode}`) }}</option>
                </select>
              </label>
              <label v-if="showsVideo(target)" class="flex items-center gap-2">
                {{ t('admin.combos.editor.readsVideo') }}
                <select
                  class="input w-auto py-1 text-xs"
                  :value="target.video_mode"
                  :aria-label="t('admin.combos.editor.readsVideoFor', { model: target.model_id })"
                  :data-test="`combo-video-${index}`"
                  @change="setMode(index, 'video_mode', $event)"
                >
                  <option v-for="mode in capabilityModes" :key="mode" :value="mode">{{ t(`admin.combos.capability.modes.${mode}`) }}</option>
                </select>
              </label>
            </div>
            <p v-if="videoHint(target)" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ videoHint(target) }}</p>
          </div>
          <div class="flex flex-shrink-0 items-center">
            <button
              :ref="(element) => registerButton(target, 'up', element)"
              type="button"
              class="combo-row-button"
              :disabled="index === 0"
              :aria-label="t('admin.combos.editor.moveUp', { model: target.model_id })"
              @click="move(index, index - 1, 'up')"
            >
              <Icon name="arrowUp" size="sm" />
            </button>
            <button
              :ref="(element) => registerButton(target, 'down', element)"
              type="button"
              class="combo-row-button"
              :disabled="index === sortableTargets.length - 1"
              :aria-label="t('admin.combos.editor.moveDown', { model: target.model_id })"
              @click="move(index, index + 1, 'down')"
            >
              <Icon name="arrowDown" size="sm" />
            </button>
            <button
              type="button"
              class="combo-row-button hover:text-red-600 dark:hover:text-red-400"
              :aria-label="t('admin.combos.editor.removeTarget', { model: target.model_id })"
              @click="remove(index)"
            >
              <Icon name="trash" size="sm" />
            </button>
          </div>
        </div>
      </li>
    </VueDraggable>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { ComponentPublicInstance } from 'vue'
import { useI18n } from 'vue-i18n'
import { VueDraggable } from 'vue-draggable-plus'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import type { AdminGroup } from '@/types'
import type { ComboCapabilityMode, ComboPreviewRow, ComboTargetInput, ComboTargetMetrics } from '@/api/admin/combos'
import { comboTargetKey, formatComboDuration, formatComboRate, moveComboTarget } from './comboForm'

type Direction = 'up' | 'down'

const capabilityModes: ComboCapabilityMode[] = ['auto', 'yes', 'no']

const props = defineProps<{
  modelValue: ComboTargetInput[]
  groups: AdminGroup[]
  previewRows: ComboPreviewRow[]
  metrics?: ComboTargetMetrics[]
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: ComboTargetInput[]): void
}>()

const { t } = useI18n()
const announcement = ref('')
const moveButtons = new Map<string, HTMLButtonElement>()

const groupsById = computed(() => new Map(props.groups.map((group) => [group.id, group])))
const rowsByKey = computed(() => new Map(props.previewRows.map((row) => [comboTargetKey(row), row])))

const metricsByKey = computed(() => new Map((props.metrics ?? []).map((metrics) => [comboTargetKey(metrics), metrics])))

const sortableTargets = computed({
  get: () => props.modelValue,
  set: (value: ComboTargetInput[]) => emit('update:modelValue', value)
})

function groupOf(target: ComboTargetInput) {
  return groupsById.value.get(target.group_id)
}

function rowOf(target: ComboTargetInput) {
  return rowsByKey.value.get(comboTargetKey(target))
}

function metricsOf(target: ComboTargetInput) {
  return metricsByKey.value.get(comboTargetKey(target))
}

function errorCount(metrics: ComboTargetMetrics) {
  return metrics.attempts - metrics.successes - metrics.canceled
}

function capabilityLabel(row: ComboPreviewRow, mode: ComboCapabilityMode, supported: boolean) {
  if (mode === 'auto' && row.ready_accounts === 0) return t('admin.combos.capability.unknown')
  return t(`admin.combos.capability.${mode === 'auto' ? 'automatic' : 'manual'}`, {
    value: supported ? t('admin.combos.capability.yes') : t('admin.combos.capability.no')
  })
}

function showsVideo(target: ComboTargetInput) {
  return target.video_mode !== 'auto' || Boolean(rowOf(target)?.video_paths.length)
}

function videoHint(target: ComboTargetInput) {
  const row = rowOf(target)
  if (!row || row.ready_accounts === 0 || target.video_mode !== 'yes') return ''
  if (row.video_paths.length === 0) return t('admin.combos.editor.videoNoPath')
  return t('admin.combos.editor.videoThrough', {
    apis: row.video_paths
      .filter((endpoint) => endpoint !== 'count_tokens')
      .map((endpoint) => t(`admin.combos.endpoints.${endpoint}`))
      .join(', ')
  })
}

function setMode(index: number, field: 'vision_mode' | 'video_mode', event: Event) {
  const mode = (event.target as HTMLSelectElement).value as ComboCapabilityMode
  emit('update:modelValue', props.modelValue.map((target, position) => (position === index ? { ...target, [field]: mode } : target)))
}

function readyClass(row: ComboPreviewRow) {
  if (row.ready_accounts === 0) return 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
  if (row.ready_accounts < row.total_accounts) return 'bg-amber-50 text-amber-800 dark:bg-amber-900/30 dark:text-amber-300'
  return 'bg-emerald-50 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300'
}

function registerButton(
  target: ComboTargetInput,
  direction: Direction,
  element: Element | ComponentPublicInstance | null
) {
  const key = `${direction}:${comboTargetKey(target)}`
  if (element instanceof HTMLButtonElement) moveButtons.set(key, element)
  else moveButtons.delete(key)
}

async function move(from: number, to: number, direction: Direction) {
  const target = props.modelValue[from]
  emit('update:modelValue', moveComboTarget(props.modelValue, from, to))
  await nextTick()
  const key = comboTargetKey(target)
  const opposite: Direction = direction === 'up' ? 'down' : 'up'
  const preferred = moveButtons.get(`${direction}:${key}`)
  const focusTarget = preferred && !preferred.disabled ? preferred : moveButtons.get(`${opposite}:${key}`)
  focusTarget?.focus()
  announcement.value = t('admin.combos.editor.moved', {
    model: target.model_id,
    position: to + 1,
    total: props.modelValue.length
  })
}

function remove(index: number) {
  const target = props.modelValue[index]
  emit('update:modelValue', props.modelValue.filter((_, position) => position !== index))
  announcement.value = t('admin.combos.editor.removed', { model: target.model_id })
}
</script>

<style scoped>
.combo-chip {
  @apply inline-flex items-center rounded-md px-1.5 py-0.5;
}
.combo-chip-neutral {
  @apply bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300;
}
.combo-row-button {
  @apply inline-flex h-9 w-9 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-30 dark:text-gray-400 dark:hover:bg-dark-700;
}
</style>
