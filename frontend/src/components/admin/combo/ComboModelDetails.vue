<template>
  <details class="mt-2 text-xs text-gray-600 dark:text-gray-300" :data-test="`combo-details-${index}`" @toggle="onToggle">
    <summary class="cursor-pointer break-words" :class="needsHelp ? 'text-amber-700 dark:text-amber-400' : ''">{{ summary }}</summary>
    <div class="mt-3 grid gap-4 sm:grid-cols-2">
      <div class="min-w-0">
        <label class="input-label" :for="`combo-registry-${index}`">{{ t('admin.combos.details.match') }}</label>
        <Select
          :id="`combo-registry-${index}`"
          :model-value="target.registry_model"
          :options="options"
          :aria-label="t('admin.combos.details.matchFor', { model: target.model_id })"
          :aria-described-by="`combo-registry-hint-${index}`"
          :search-placeholder="t('admin.combos.details.search')"
          :loading="searching"
          remote
          @search="search"
          @update:model-value="emit('change', { registry_model: String($event ?? '') })"
        >
          <template #option="{ option, selected }">
            <span class="min-w-0 max-w-[min(32rem,calc(100vw-4rem))] flex-1 text-left">
              <span class="block break-all" :class="selected ? 'font-medium' : ''">{{ option.label }}</span>
              <span v-if="option.description" class="block text-xs text-gray-500 dark:text-gray-400">{{ option.description }}</span>
            </span>
          </template>
        </Select>
        <p :id="`combo-registry-hint-${index}`" class="mt-1" :class="searchError ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'">
          {{ searchError || registryHint }}
        </p>
      </div>
      <fieldset class="min-w-0">
        <legend class="input-label">{{ t('admin.combos.details.effort') }}</legend>
        <label class="flex items-center gap-2">
          <input
            type="checkbox"
            class="rounded border-gray-300 text-primary-600"
            :checked="custom"
            :data-test="`combo-effort-custom-${index}`"
            @change="emit('change', { effort_levels: custom ? null : [...row.effort_levels] })"
          />
          {{ t('admin.combos.details.effortCustom') }}
        </label>
        <div v-if="custom" class="mt-2 flex flex-wrap gap-x-4 gap-y-2">
          <label v-for="level in COMBO_EFFORTS" :key="level" class="flex items-center gap-1.5">
            <input
              type="checkbox"
              class="rounded border-gray-300 text-primary-600"
              :checked="target.effort_levels!.includes(level)"
              :data-test="`combo-effort-${level}-${index}`"
              @change="toggleLevel(level)"
            />
            {{ level }}
          </label>
        </div>
        <p class="mt-1 text-gray-500 dark:text-gray-400">
          {{ custom ? t('admin.combos.details.effortCustomHint') : t('admin.combos.details.effortAutoHint') }}
        </p>
      </fieldset>
    </div>
  </details>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import combosAPI from '@/api/admin/combos'
import type { ComboEffort, ComboPreviewRow, ComboRegistryModel, ComboTargetInput } from '@/api/admin/combos'
import { extractI18nErrorMessage } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'
import { COMBO_EFFORTS } from './comboForm'

const props = defineProps<{ target: ComboTargetInput; row: ComboPreviewRow; index: number }>()
const emit = defineEmits<{ (e: 'change', value: Partial<ComboTargetInput>): void }>()

const { t } = useI18n()

const found = ref<ComboRegistryModel[]>([])
const updatedAt = ref<string | null>()
const searching = ref(false)
const searchError = ref('')
let searchRequest = 0

const custom = computed(() => props.target.effort_levels !== null)
const needsHelp = computed(() => !props.row.effort_known)
const summary = computed(() => {
  if (needsHelp.value) return t('admin.combos.details.unmatched', { models: props.row.unmatched_models.join(', ') })
  const parts: string[] = []
  if (props.target.registry_model) parts.push(t('admin.combos.details.matchedByHand', { model: props.target.registry_model }))
  else if (props.row.registry_models.length) parts.push(t('admin.combos.details.matched', { model: props.row.registry_models.join(', ') }))
  if (custom.value) parts.push(t('admin.combos.details.customEffort'))
  return parts.join(' · ') || t('admin.combos.details.title')
})
const registryHint = computed(() => {
  if (updatedAt.value === undefined) return t('admin.combos.details.source')
  return updatedAt.value ? t('admin.combos.details.updated', { time: formatDateTime(updatedAt.value) }) : t('admin.combos.details.unavailable')
})
const options = computed(() => {
  const models = found.value.map((model) => ({
    value: model.id,
    label: model.id,
    description: [
      model.name,
      model.effort_known ? model.effort_levels.join(', ') || t('admin.combos.editor.effortNone') : '',
      model.image ? t('admin.combos.media.image') : '',
      model.video ? t('admin.combos.media.video') : ''
    ]
      .filter(Boolean)
      .join(' · ')
  }))
  const picked = props.target.registry_model
  if (picked && !models.some((model) => model.value === picked)) models.unshift({ value: picked, label: picked, description: '' })
  return [{ value: '', label: t('admin.combos.details.matchAuto'), description: '' }, ...models]
})

async function search(query: string) {
  const request = ++searchRequest
  searching.value = true
  searchError.value = ''
  try {
    const result = await combosAPI.searchRegistry(query)
    if (request !== searchRequest) return
    found.value = result.models
    updatedAt.value = result.updated_at
  } catch (error) {
    if (request === searchRequest) {
      searchError.value = extractI18nErrorMessage(error, t, 'admin.combos.errors', t('admin.combos.details.searchFailed'))
    }
  } finally {
    if (request === searchRequest) searching.value = false
  }
}

async function onToggle(event: Event) {
  if (!(event.target as HTMLDetailsElement).open || updatedAt.value !== undefined) return
  const model = props.row.unmatched_models[0] ?? props.target.model_id
  const words = model.slice(model.lastIndexOf('/') + 1).split(/[-_:\s]+/).filter(Boolean)
  for (; words.length; words.pop()) {
    await search(words.join(' '))
    if (found.value.length || searchError.value) return
  }
}

function toggleLevel(level: ComboEffort) {
  const levels = props.target.effort_levels ?? []
  emit('change', { effort_levels: COMBO_EFFORTS.filter((item) => levels.includes(item) !== (item === level)) })
}
</script>
