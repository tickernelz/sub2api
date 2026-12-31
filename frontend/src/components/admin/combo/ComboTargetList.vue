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
            <p class="break-all text-sm font-medium text-gray-900 dark:text-white">
              {{ target.model_id }}
              <span v-if="isComboTarget(target, forced)" class="combo-chip combo-chip-forced ml-1 text-xs">{{ t('admin.combos.force.badge') }}</span>
            </p>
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
              <span v-if="rowOf(target)!.excluded_accounts" class="combo-chip combo-chip-neutral">
                {{ t('admin.combos.accounts.excluded', { count: rowOf(target)!.excluded_accounts }) }}
              </span>
              <span class="combo-chip combo-chip-neutral">
                {{ t('admin.combos.editor.visionLabel') }}: {{ capabilityLabel(rowOf(target)!, target, target.vision_mode, rowOf(target)!.supports_vision, rowOf(target)!.vision_known) }}
              </span>
              <span v-if="showsVideo(target)" class="combo-chip combo-chip-neutral">
                {{ t('admin.combos.editor.videoLabel') }}: {{ capabilityLabel(rowOf(target)!, target, target.video_mode, rowOf(target)!.supports_video_read) }}
              </span>
              <span class="combo-chip" :class="rowOf(target)!.effort_known ? 'combo-chip-neutral' : 'combo-chip-warning'" :data-test="`combo-effort-chip-${index}`">
                {{ effortLabel(rowOf(target)!, target) }}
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
              <label class="flex items-center gap-2">
                {{ t('admin.combos.editor.effortOverride') }}
                <select
                  class="input w-auto py-1 text-xs"
                  :value="target.effort_override"
                  :aria-label="t('admin.combos.editor.effortOverrideFor', { model: target.model_id })"
                  :data-test="`combo-effort-override-${index}`"
                  @change="update(index, { effort_override: ($event.target as HTMLSelectElement).value as ComboEffort | '' })"
                >
                  <option value="">{{ t('admin.combos.editor.effortFollow') }}</option>
                  <option v-for="level in effortOptions(target)" :key="level" :value="level">{{ t('admin.combos.editor.effortAlways', { level }) }}</option>
                </select>
              </label>
            </div>
            <p v-if="overrideUnlisted(target)" class="mt-1 text-xs text-amber-700 dark:text-amber-400">
              {{ t('admin.combos.editor.effortOverrideUnlisted', { level: target.effort_override }) }}
            </p>
            <p v-if="videoHint(target)" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ videoHint(target) }}</p>
            <ComboTargetAccounts :target="target" :index="index" @change="update(index, $event)" />
            <ComboModelDetails v-if="rowOf(target)" :target="target" :row="rowOf(target)!" :index="index" @change="update(index, $event)" />
          </div>
          <div class="flex max-w-[4.5rem] flex-shrink-0 flex-wrap items-center sm:max-w-none">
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
              class="combo-row-button"
              :class="isComboTarget(target, forced) ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300' : ''"
              :aria-pressed="isComboTarget(target, forced)"
              :aria-label="t('admin.combos.force.toggle', { model: target.model_id })"
              :title="t('admin.combos.force.toggle', { model: target.model_id })"
              :data-test="`combo-force-${index}`"
              @click="toggleForced(target)"
            >
              <Icon name="bolt" size="sm" />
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
import ComboModelDetails from './ComboModelDetails.vue'
import ComboTargetAccounts from './ComboTargetAccounts.vue'
import type { AdminGroup } from '@/types'
import type { ComboCapabilityMode, ComboEffort, ComboPreviewRow, ComboTargetInput, ComboTargetMetrics, ComboTargetRef } from '@/api/admin/combos'
import { COMBO_EFFORTS, comboTargetKey, formatComboDuration, formatComboRate, isComboTarget, moveComboTarget } from './comboForm'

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

const forced = defineModel<ComboTargetRef | null>('forced', { default: null })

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

function capabilityLabel(row: ComboPreviewRow, target: ComboTargetInput, mode: ComboCapabilityMode, supported: boolean, known = true) {
  if (mode === 'auto' && (row.ready_accounts === 0 || !known)) return t('admin.combos.capability.unknown')
  const source = mode !== 'auto' ? 'manual' : target.registry_model ? 'matched' : 'automatic'
  return t(`admin.combos.capability.${source}`, {
    value: supported ? t('admin.combos.capability.yes') : t('admin.combos.capability.no')
  })
}

function effortLabel(row: ComboPreviewRow, target: ComboTargetInput) {
  if (!row.effort_known) return t('admin.combos.editor.effortUnknown')
  const source = target.effort_levels ? 'manual' : target.registry_model ? 'matched' : 'automatic'
  const value = row.effort_levels.length
    ? t('admin.combos.editor.effortLevels', { levels: row.effort_levels.join(', ') })
    : t('admin.combos.editor.effortNone')
  return t(`admin.combos.capability.${source}`, { value })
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

function update(index: number, change: Partial<ComboTargetInput>) {
  emit('update:modelValue', props.modelValue.map((target, position) => (position === index ? { ...target, ...change } : target)))
}

function setMode(index: number, field: 'vision_mode' | 'video_mode', event: Event) {
  update(index, { [field]: (event.target as HTMLSelectElement).value as ComboCapabilityMode })
}

function supportedEfforts(target: ComboTargetInput) {
  const row = rowOf(target)
  return target.effort_levels ?? (row?.effort_known ? row.effort_levels : COMBO_EFFORTS)
}

function effortOptions(target: ComboTargetInput) {
  const supported = supportedEfforts(target)
  return COMBO_EFFORTS.filter((level) => supported.includes(level) || level === target.effort_override)
}

function overrideUnlisted(target: ComboTargetInput) {
  return target.effort_override !== '' && !supportedEfforts(target).includes(target.effort_override)
}

function toggleForced(target: ComboTargetInput) {
  forced.value = isComboTarget(target, forced.value) ? null : { group_id: target.group_id, model_id: target.model_id }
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
  if (isComboTarget(target, forced.value)) forced.value = null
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
.combo-chip-forced {
  @apply bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300;
}
.combo-chip-warning {
  @apply bg-amber-50 text-amber-800 dark:bg-amber-900/30 dark:text-amber-300;
}
.combo-row-button {
  @apply inline-flex h-9 w-9 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-30 dark:text-gray-400 dark:hover:bg-dark-700;
}
</style>
