<template>
  <div class="min-w-0 max-w-full space-y-1" data-testid="experiential-usage-cell">
    <template v-if="usage">
      <div class="flex flex-wrap items-baseline gap-1 text-[11px]" data-testid="experiential-credit">
        <span class="font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.experientialUsage.balance') }}</span>
        <span class="font-mono text-gray-900 dark:text-white">${{ money(usage.balance) }}</span>
        <span class="text-[10px] text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.experientialUsage.creditDetail', { credits: money(usage.total_credits), spent: money(usage.total_usage) }) }}
        </span>
      </div>
      <div class="flex flex-wrap items-baseline gap-1 text-[11px]" data-testid="experiential-key-limit">
        <span class="font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.experientialUsage.keySpend') }}</span>
        <span class="font-mono text-gray-900 dark:text-white">${{ money(usage.key_usage) }}</span>
        <span class="text-[10px] text-gray-500 dark:text-gray-400">
          {{ limitDetail }}
        </span>
      </div>
      <div v-if="spendWindows.length" class="flex flex-wrap gap-1 text-[10px] text-gray-500 dark:text-gray-400">
        <span v-for="item in spendWindows" :key="item.key" :data-testid="`experiential-spend-${item.key}`">
          {{ item.label }} ${{ money(item.value) }}
        </span>
      </div>
      <div v-if="rateLimitChips.length" class="flex flex-wrap gap-1 text-[10px]">
        <span
          v-for="chip in rateLimitChips"
          :key="chip"
          class="rounded bg-gray-100 px-1 py-0.5 text-gray-600 dark:bg-gray-800 dark:text-gray-300"
        >{{ chip }}</span>
      </div>
      <UsageProgressBar
        v-for="window in tokenWindows"
        :key="window.window"
        :label="window.window"
        :utilization="window.utilization"
        :resets-at="window.resetsAt"
        color="teal"
        :data-testid="`experiential-window-${window.window}`"
      />
    </template>
    <div v-else-if="loading" class="h-3 w-24 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
    <div v-else class="text-xs text-gray-400" :title="t('admin.accounts.experientialUsage.noSample')">-</div>
    <div
      v-if="usage?.error || probeError"
      class="max-w-[220px] truncate text-xs text-amber-600 dark:text-amber-400"
      :title="usage?.error || probeError"
      data-testid="experiential-usage-error"
    >
      {{ usage?.error || probeError }}
    </div>
    <div class="flex items-center gap-1 pt-0.5">
      <span class="text-[9px] italic text-gray-400 dark:text-gray-500">
        {{ usage?.source === 'active' ? t('admin.accounts.experientialUsage.activeSampled') : t('admin.accounts.usageWindow.passiveSampled') }}
      </span>
      <span
        v-if="planTier"
        class="rounded bg-teal-50 px-1 py-0.5 text-[10px] text-teal-700 dark:bg-teal-900/30 dark:text-teal-300"
        data-testid="experiential-plan-tier"
      >{{ planTier }}</span>
      <button
        type="button"
        class="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] font-medium text-blue-600 transition-colors hover:bg-blue-50 disabled:cursor-not-allowed disabled:opacity-50 dark:text-blue-400 dark:hover:bg-blue-900/30"
        :disabled="querying"
        :title="t('admin.accounts.experientialUsage.queryTooltip')"
        data-testid="experiential-usage-refresh"
        @click="queryUsage"
      >
        <svg class="h-2.5 w-2.5" :class="{ 'animate-spin': querying }" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
        </svg>
        {{ t('admin.accounts.usageWindow.activeQuery') }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { Account, AccountUsageInfo, ExperientialUsageInfo } from '@/types'
import UsageProgressBar from './UsageProgressBar.vue'

const props = defineProps<{ account: Account }>()
const { t } = useI18n()

const usage = ref<ExperientialUsageInfo | undefined>(undefined)
const source = ref<'passive' | 'active' | undefined>(undefined)
const usageError = ref('')
const loading = ref(false)
const querying = ref(false)
const probeError = computed(() => usageError.value)

const money = (value: number | null | undefined): string => {
  if (value === null || value === undefined || Number.isNaN(value)) return '-'
  const abs = Math.abs(value)
  const digits = abs >= 1 ? 2 : abs >= 0.01 ? 4 : 6
  return value.toFixed(digits)
}

const planTier = computed(() => (usage.value?.plan_tier || '').trim())

const limitDetail = computed(() => {
  const current = usage.value
  if (!current) return ''
  if (current.key_limit === null || current.key_limit === undefined) {
    return t('admin.accounts.experientialUsage.uncapped')
  }
  return t('admin.accounts.experientialUsage.keyLimitDetail', {
    limit: money(current.key_limit),
    remaining: money(current.key_limit_remaining ?? null),
    reset: current.key_limit_reset || '-'
  })
})

const spendWindows = computed(() => {
  const current = usage.value
  if (!current) return []
  return [
    { key: 'day', label: t('admin.accounts.experientialUsage.today'), value: current.usage_daily },
    { key: 'week', label: t('admin.accounts.experientialUsage.thisWeek'), value: current.usage_weekly },
    { key: 'month', label: t('admin.accounts.experientialUsage.thisMonth'), value: current.usage_monthly }
  ].filter(item => Number(item.value) > 0)
})

const rateLimitChips = computed(() => {
  const limits = usage.value?.rate_limits
  if (!limits) return []
  const chips: string[] = []
  if (limits.spend_cap_usd !== null && limits.spend_cap_usd !== undefined) {
    chips.push(`${money(limits.spend_cap_usd)} USD / ${limits.spend_cap_period || 'day'}`)
  }
  if (limits.requests_per_minute) chips.push(`${limits.requests_per_minute} RPM`)
  if (limits.tokens_per_day) chips.push(`${limits.tokens_per_day} tok/day`)
  if (limits.tier) chips.push(limits.tier)
  return chips
})

const tokenWindows = computed(() =>
  (usage.value?.windows ?? [])
    .filter(window => window.limit_tokens > 0)
    .map(window => ({
      window: window.window,
      resetsAt: window.resets_at ?? null,
      utilization: Math.min(100, (window.used_tokens / window.limit_tokens) * 100)
    }))
)

const applyUsage = (info: AccountUsageInfo | undefined) => {
  usage.value = info?.experiential ?? undefined
  source.value = info?.source
  usageError.value = info?.error ?? ''
  if (usage.value && source.value) {
    usage.value = { ...usage.value }
  }
}

const queryUsage = async () => {
  if (querying.value) return
  querying.value = true
  try {
    applyUsage(await adminAPI.accounts.getUsage(props.account.id, 'active', true))
  } catch (error) {
    console.error('Failed to query Experiential Labs usage:', error)
  } finally {
    querying.value = false
  }
}

const loadUsage = async () => {
  if (loading.value) return
  loading.value = true
  try {
    const info = await adminAPI.accounts.getUsage(props.account.id, 'passive')
    applyUsage(info)
    if (!info?.experiential) {
      await queryUsage()
    }
  } catch (error) {
    console.error('Failed to load Experiential Labs usage:', error)
  } finally {
    loading.value = false
  }
}

onMounted(loadUsage)
</script>
