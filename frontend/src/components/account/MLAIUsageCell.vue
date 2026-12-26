<template>
  <div class="min-w-0 max-w-full space-y-1" data-testid="mlai-usage-cell">
    <template v-if="plan">
      <div class="flex flex-wrap items-baseline gap-1 text-[11px]" data-testid="mlai-plan">
        <span class="font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.mlaiUsage.plan') }}</span>
        <span class="font-mono text-gray-900 dark:text-white">{{ planLabel }}</span>
        <span v-if="plan.trial_active" class="rounded bg-amber-50 px-1 py-0.5 text-[10px] text-amber-700 dark:bg-amber-900/30 dark:text-amber-300">
          {{ t('admin.accounts.mlaiUsage.trial') }}
        </span>
        <span v-if="plan.unlimited" class="rounded bg-emerald-50 px-1 py-0.5 text-[10px] text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300">
          {{ t('admin.accounts.mlaiUsage.unlimited') }}
        </span>
      </div>
      <div v-if="showDailyRuns" class="flex flex-wrap items-baseline gap-1 text-[11px]" data-testid="mlai-runs-today">
        <span class="font-medium text-gray-700 dark:text-gray-200" :title="t('admin.accounts.mlaiUsage.runsTodayHint')">{{ t('admin.accounts.mlaiUsage.runsToday') }}</span>
        <span class="font-mono text-gray-900 dark:text-white">{{ dailyRunsLabel }}</span>
      </div>
      <div v-if="plan.runs !== undefined && plan.runs !== null" class="flex flex-wrap items-baseline gap-1 text-[11px]" data-testid="mlai-runs-period">
        <span class="font-medium text-gray-700 dark:text-gray-200" :title="t('admin.accounts.mlaiUsage.runsPeriodHint')">{{ t('admin.accounts.mlaiUsage.runsThisPeriod') }}</span>
        <span class="font-mono text-gray-900 dark:text-white">{{ plan.runs ?? 0 }}</span>
      </div>
      <div v-if="!showDailyRuns" class="flex flex-wrap items-baseline gap-1 text-[11px]" data-testid="mlai-daily-limit">
        <span class="font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.mlaiUsage.dailyRunLimit') }}</span>
        <span class="font-mono text-gray-900 dark:text-white">{{ dailyRunLimitLabel }}</span>
      </div>
      <div class="flex flex-wrap items-baseline gap-1 text-[11px]" data-testid="mlai-credits">
        <span class="font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.mlaiUsage.credits') }}</span>
        <span class="font-mono text-gray-900 dark:text-white">{{ creditsLabel }}</span>
        <span v-if="plan.frontier_balance" class="text-[10px] text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.mlaiUsage.frontier', { balance: plan.frontier_balance, spent: plan.frontier_spent ?? 0 }) }}
        </span>
      </div>
      <div v-if="plan.period_end" class="text-[10px] text-gray-500 dark:text-gray-400" data-testid="mlai-period">
        {{ t('admin.accounts.mlaiUsage.periodEnd', { date: periodEndLabel }) }}
      </div>
      <div v-if="sampledAtLabel" class="text-[10px] text-gray-500 dark:text-gray-400" data-testid="mlai-sampled-at">
        {{ t('admin.accounts.mlaiUsage.sampledAt', { time: sampledAtLabel }) }}
      </div>
    </template>
    <div v-else class="text-xs text-gray-400" :title="t('admin.accounts.mlaiUsage.noSample')">-</div>
    <div
      v-if="usageError"
      class="max-w-[220px] truncate text-xs text-amber-600 dark:text-amber-400"
      :title="usageError"
      data-testid="mlai-usage-error"
    >
      {{ usageError }}
    </div>
    <div class="flex items-center gap-1 pt-0.5">
      <span class="text-[9px] italic text-gray-400 dark:text-gray-500">
        {{ source === 'active' ? t('admin.accounts.mlaiUsage.activeSampled') : t('admin.accounts.usageWindow.passiveSampled') }}
      </span>
      <button
        type="button"
        class="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[10px] font-medium text-blue-600 transition-colors hover:bg-blue-50 disabled:cursor-not-allowed disabled:opacity-50 dark:text-blue-400 dark:hover:bg-blue-900/30"
        :disabled="querying"
        :title="t('admin.accounts.mlaiUsage.queryTooltip')"
        data-testid="mlai-usage-refresh"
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
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { Account, AccountUsageInfo, MLAIPlanInfo } from '@/types'

const props = defineProps<{ account: Account }>()
const { t } = useI18n()

const usage = ref<AccountUsageInfo | undefined>(undefined)
const source = ref<'passive' | 'active' | undefined>(undefined)
const usageError = ref('')
const loading = ref(false)
const querying = ref(false)

const plan = computed<MLAIPlanInfo | undefined>(() => usage.value?.mlai_plan ?? undefined)

const planLabel = computed(() => {
  const current = plan.value
  if (!current) return '-'
  const name = (current.plan || '').trim()
  const status = (current.status || '').trim()
  if (name && status) return `${name} (${status})`
  return name || status || current.access || '-'
})

const dailyRunLimitLabel = computed(() => {
  const limit = plan.value?.daily_run_limit ?? 0
  return limit > 0 ? String(limit) : '∞'
})

const showDailyRuns = computed(() => plan.value?.daily_runs !== undefined && plan.value?.daily_runs !== null)

const dailyRunsLabel = computed(() => {
  const used = plan.value?.daily_runs
  if (used === undefined || used === null) return '-'
  const limit = plan.value?.daily_run_limit ?? 0
  return limit > 0 ? `${used} / ${limit}` : String(used)
})

const creditsLabel = computed(() => {
  const current = plan.value
  if (!current) return '-'
  const parts: string[] = []
  if (current.credits_monthly_left !== null && current.credits_monthly_left !== undefined) {
    parts.push(`left ${current.credits_monthly_left}`)
  }
  if (current.credits_available !== null && current.credits_available !== undefined) {
    parts.push(`available ${current.credits_available}`)
  }
  parts.push(`used ${current.credits_used ?? 0}`)
  if (current.credits_bank) parts.push(`bank ${current.credits_bank}`)
  return parts.join(' · ')
})

const periodEndLabel = computed(() => {
  const raw = (plan.value?.period_end || '').trim()
  if (!raw) return '-'
  const parsed = new Date(raw)
  return Number.isNaN(parsed.getTime()) ? raw : parsed.toISOString().slice(0, 10)
})

const sampledAtLabel = computed(() => {
  const raw = (plan.value?.sampled_at || '').trim()
  if (!raw) return ''
  const parsed = new Date(raw)
  if (Number.isNaN(parsed.getTime())) return raw
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${parsed.getFullYear()}-${pad(parsed.getMonth() + 1)}-${pad(parsed.getDate())} ${pad(parsed.getHours())}:${pad(parsed.getMinutes())}`
})

const queryUsage = async () => {
  if (querying.value) return
  querying.value = true
  usageError.value = ''
  try {
    usage.value = await adminAPI.accounts.getUsage(props.account.id, 'active', true)
    source.value = usage.value?.source
    usageError.value = usage.value?.error || ''
  } catch (error) {
    console.error('Failed to query ML.ai usage:', error)
  } finally {
    querying.value = false
  }
}

const loadUsage = async () => {
  if (loading.value) return
  loading.value = true
  usageError.value = ''
  try {
    usage.value = await adminAPI.accounts.getUsage(props.account.id, 'passive')
    source.value = usage.value?.source
    usageError.value = usage.value?.error || ''
  } catch (error) {
    console.error('Failed to load ML.ai usage:', error)
  } finally {
    loading.value = false
  }
}

onMounted(loadUsage)

watch(() => props.account.id, loadUsage)
</script>
