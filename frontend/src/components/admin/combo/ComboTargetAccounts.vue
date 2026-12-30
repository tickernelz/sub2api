<template>
  <details class="mt-2 text-xs text-gray-600 dark:text-gray-300" :data-test="`combo-accounts-${index}`" @toggle="onToggle">
    <summary class="cursor-pointer break-words">{{ summary }}</summary>
    <p v-if="loading" class="mt-2 text-gray-500 dark:text-gray-400">{{ t('admin.combos.preview.loading') }}</p>
    <p v-else-if="error" class="mt-2 text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
    <p v-else-if="accounts.length === 0" class="mt-2 text-amber-700 dark:text-amber-400">{{ t('admin.combos.editor.noAccounts') }}</p>
    <fieldset v-else class="mt-2 min-w-0">
      <legend class="sr-only">{{ t('admin.combos.accounts.legend', { model: target.model_id }) }}</legend>
      <div class="max-h-60 overflow-y-auto rounded-lg border border-gray-200 p-1 dark:border-dark-600">
        <label
          v-for="account in accounts"
          :key="account.id"
          class="flex items-start gap-2 rounded px-2 py-2"
          :class="isLast(account.id) ? 'cursor-not-allowed' : 'cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700'"
        >
          <input
            type="checkbox"
            class="mt-px rounded border-gray-300 text-primary-600 disabled:opacity-50"
            :checked="isUsed(account.id)"
            :disabled="isLast(account.id)"
            :aria-describedby="`combo-accounts-hint-${index}`"
            :data-test="`combo-account-${index}-${account.id}`"
            @change="toggle(account.id)"
          />
          <ComboAccountLabel :account="account" :model-id="target.model_id" :class="isUsed(account.id) ? '' : 'opacity-60'" />
        </label>
      </div>
      <p :id="`combo-accounts-hint-${index}`" class="mt-1" :class="usedCount ? 'text-gray-500 dark:text-gray-400' : 'text-red-600 dark:text-red-400'">
        {{ usedCount ? t('admin.combos.accounts.hint') : t('admin.combos.accounts.noneLeft') }}
      </p>
    </fieldset>
  </details>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import combosAPI from '@/api/admin/combos'
import type { ComboModelAccount, ComboTargetInput } from '@/api/admin/combos'
import { extractI18nErrorMessage } from '@/utils/apiError'
import ComboAccountLabel from './ComboAccountLabel.vue'

const props = defineProps<{ target: ComboTargetInput; index: number }>()
const emit = defineEmits<{ (e: 'change', value: Partial<ComboTargetInput>): void }>()

const { t } = useI18n()

const accounts = ref<ComboModelAccount[]>([])
const loading = ref(false)
const error = ref('')

const usedCount = computed(() => accounts.value.filter((account) => isUsed(account.id)).length)
const summary = computed(() => {
  const count = props.target.excluded_account_ids.length
  return count ? t('admin.combos.accounts.someExcluded', { count }) : t('admin.combos.accounts.allUsed')
})

function isUsed(id: number) {
  return !props.target.excluded_account_ids.includes(id)
}

function isLast(id: number) {
  return usedCount.value === 1 && isUsed(id)
}

function toggle(id: number) {
  const excluded = props.target.excluded_account_ids
  emit('change', {
    excluded_account_ids: isUsed(id) ? [...excluded, id].sort((a, b) => a - b) : excluded.filter((item) => item !== id)
  })
}

async function onToggle(event: Event) {
  if (!(event.target as HTMLDetailsElement).open || loading.value) return
  loading.value = accounts.value.length === 0
  error.value = ''
  try {
    const [model] = await combosAPI.groupModels(props.target.group_id, props.target.model_id)
    accounts.value = model?.accounts ?? []
  } catch (cause) {
    error.value = extractI18nErrorMessage(cause, t, 'admin.combos.errors', t('admin.combos.accounts.loadFailed'))
  } finally {
    loading.value = false
  }
}
</script>
