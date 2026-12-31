<template>
  <BaseDialog :show="combo !== null" :title="t('admin.combos.force.title')" width="normal" @close="emit('close')">
    <div v-if="loading" class="flex justify-center py-10"><LoadingSpinner /></div>
    <form v-else id="combo-force-form" class="space-y-4" @submit.prevent="apply">
      <p v-if="error" role="alert" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/30 dark:text-red-300">{{ error }}</p>
      <fieldset>
        <legend class="text-sm text-gray-600 dark:text-gray-300">{{ t('admin.combos.force.hint', { key: combo?.combo_key ?? '' }) }}</legend>
        <div class="mt-3 space-y-2">
          <label
            v-for="(option, index) in options"
            :key="option.value"
            class="flex cursor-pointer items-start gap-3 rounded-lg border border-gray-200 p-3 text-sm hover:bg-gray-50 dark:border-dark-600 dark:hover:bg-dark-700"
          >
            <input
              v-model="picked"
              type="radio"
              name="combo-forced-target"
              class="mt-0.5 border-gray-300 text-primary-600"
              :value="option.value"
              :data-test="`combo-force-option-${index}`"
            />
            <span class="min-w-0">
              <span class="block break-all font-medium text-gray-900 dark:text-white">{{ option.label }}</span>
              <span class="block text-xs text-gray-500 dark:text-gray-400">{{ option.detail }}</span>
            </span>
          </label>
        </div>
      </fieldset>
    </form>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" @click="emit('close')">{{ t('common.cancel') }}</button>
        <button type="submit" form="combo-force-form" class="btn btn-primary" :disabled="loading || saving || !detail">{{ t('admin.combos.force.apply') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import combosAPI from '@/api/admin/combos'
import type { ComboModel, ComboSummary } from '@/api/admin/combos'
import type { AdminGroup } from '@/types'
import { extractI18nErrorMessage } from '@/utils/apiError'
import { comboTargetKey } from './comboForm'

const props = defineProps<{ combo: ComboSummary | null; groups: AdminGroup[] }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved', combo: ComboModel): void }>()

const { t } = useI18n()

const detail = ref<ComboModel | null>(null)
const picked = ref('')
const loading = ref(false)
const saving = ref(false)
const error = ref('')

const options = computed(() => [
  { value: '', label: t('admin.combos.force.none'), detail: t('admin.combos.force.noneHint') },
  ...(detail.value?.targets ?? []).map((target, index) => ({
    value: comboTargetKey(target),
    label: target.model_id,
    detail: t('admin.combos.force.position', {
      position: index + 1,
      group: props.groups.find((group) => group.id === target.group_id)?.name ?? t('admin.combos.editor.unknownGroup', { id: target.group_id })
    })
  }))
])

function fail(cause: unknown, fallback: string) {
  error.value = extractI18nErrorMessage(cause, t, 'admin.combos.errors', fallback)
}

async function load(id: number) {
  detail.value = null
  error.value = ''
  loading.value = true
  try {
    const combo = await combosAPI.get(id)
    if (props.combo?.id !== id) return
    detail.value = combo
    picked.value = combo.forced_group_id ? comboTargetKey({ group_id: combo.forced_group_id, model_id: combo.forced_model_id }) : ''
  } catch (cause) {
    if (props.combo?.id === id) fail(cause, t('admin.combos.loadFailed'))
  } finally {
    if (props.combo?.id === id) loading.value = false
  }
}

async function apply() {
  if (!detail.value || saving.value) return
  saving.value = true
  error.value = ''
  try {
    const target = detail.value.targets?.find((item) => comboTargetKey(item) === picked.value) ?? null
    emit('saved', await combosAPI.forceTarget(detail.value.id, target, detail.value.revision))
  } catch (cause) {
    fail(cause, t('admin.combos.saveFailed'))
  } finally {
    saving.value = false
  }
}

watch(
  () => props.combo?.id,
  (id) => {
    if (id !== undefined) void load(id)
  },
  { immediate: true }
)
</script>
