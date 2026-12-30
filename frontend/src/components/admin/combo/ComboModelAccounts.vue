<template>
  <p v-if="model.accounts.length === 0" class="mt-2 text-xs text-amber-700 dark:text-amber-400" data-test="combo-model-accounts">
    {{ t('admin.combos.editor.noAccounts') }}
  </p>
  <div v-else class="mt-3 rounded-xl border border-gray-200 p-3 dark:border-dark-600" data-test="combo-model-accounts">
    <p id="combo-model-accounts-title" class="break-words text-xs font-medium text-gray-700 dark:text-gray-200">
      {{ t('admin.combos.editor.servedBy', { model: model.model_id, ready: model.ready_accounts, total: model.accounts.length }) }}
    </p>
    <ul class="mt-2 max-h-48 space-y-1.5 overflow-y-auto text-xs" tabindex="0" aria-labelledby="combo-model-accounts-title">
      <li v-for="account in model.accounts" :key="account.id" class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-gray-600 dark:text-gray-300">
        <PlatformIcon :platform="account.platform" size="xs" />
        <span class="break-all font-medium text-gray-900 dark:text-white">{{ account.name }}</span>
        <span v-if="account.upstream_model !== model.model_id" class="break-all">→ {{ account.upstream_model }}</span>
        <span :class="account.status === 'ready' ? 'text-emerald-700 dark:text-emerald-400' : 'text-amber-700 dark:text-amber-400'">
          {{ t(`admin.combos.accountStatus.${account.status}`) }}
        </span>
      </li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import type { ComboGroupModel } from '@/api/admin/combos'

defineProps<{ model: ComboGroupModel }>()

const { t } = useI18n()
</script>
