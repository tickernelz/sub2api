<template>
  <div class="min-w-0 max-w-[min(36rem,calc(100vw-4rem))] flex-1 text-left">
    <div class="flex items-start justify-between gap-3">
      <span class="break-all" :class="model.accounts.length ? 'font-medium' : ''">{{ model.model_id }}</span>
      <Icon v-if="selected" name="check" size="sm" class="mt-0.5 flex-shrink-0 text-primary-500" :stroke-width="2" />
    </div>
    <p v-if="model.accounts.length" class="mt-0.5 flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-gray-600 dark:text-gray-300">
      <span v-for="account in shown" :key="account.id" class="break-all">
        {{ account.name }}<template v-if="account.upstream_model !== model.model_id"> → {{ account.upstream_model }}</template>
        <span v-if="account.status !== 'ready'" class="text-amber-700 dark:text-amber-400"> ({{ t(`admin.combos.accountStatus.${account.status}`) }})</span>
      </span>
      <span v-if="hidden > 0" class="font-medium">{{ t('admin.combos.editor.moreAccounts', { count: hidden }) }}</span>
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { ComboGroupModel } from '@/api/admin/combos'

const SHOWN_ACCOUNTS = 3

const props = defineProps<{ model: ComboGroupModel; selected: boolean }>()

const { t } = useI18n()

const shown = computed(() => props.model.accounts.slice(0, SHOWN_ACCOUNTS))
const hidden = computed(() => props.model.accounts.length - shown.value.length)
</script>
