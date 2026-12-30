<template>
  <span class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-gray-600 dark:text-gray-300">
    <PlatformIcon :platform="account.platform" size="xs" />
    <span class="break-all font-medium text-gray-900 dark:text-white">{{ account.name }}</span>
    <span v-if="account.upstream_model !== modelId" class="break-all">→ {{ account.upstream_model }}</span>
    <span :class="account.status === 'ready' ? 'text-emerald-700 dark:text-emerald-400' : 'text-amber-700 dark:text-amber-400'">
      {{ t(`admin.combos.accountStatus.${account.status}`) }}
    </span>
  </span>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import type { ComboModelAccount } from '@/api/admin/combos'

defineProps<{ account: ComboModelAccount; modelId: string }>()

const { t } = useI18n()
</script>
