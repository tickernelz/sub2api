<template>
  <BaseDialog
    :show="combo !== null"
    :title="t('admin.combos.diagnostics.title', { name: combo?.display_name || combo?.combo_key || '' })"
    width="full"
    @close="emit('close')"
  >
    <div class="space-y-6">
      <div class="flex flex-wrap items-end gap-3">
        <div class="w-40">
          <label class="input-label" for="combo-diagnostics-period">{{ t('admin.combos.diagnostics.period') }}</label>
          <Select id="combo-diagnostics-period" v-model="period" :options="periodOptions" />
        </div>
        <div class="w-60">
          <label class="input-label" for="combo-diagnostics-endpoint">{{ t('admin.combos.preview.endpoint') }}</label>
          <Select id="combo-diagnostics-endpoint" v-model="endpoint" :options="endpointOptions" />
        </div>
        <button type="button" class="btn btn-secondary" :disabled="loading" :aria-label="t('common.refresh')" @click="load">
          <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
        </button>
        <button type="button" class="btn btn-primary ml-auto" @click="editPriority">
          <Icon name="arrowsUpDown" size="sm" class="mr-1" />{{ t('admin.combos.diagnostics.changePriority') }}
        </button>
      </div>

      <div v-if="error" role="alert" class="py-8 text-center">
        <p class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
        <button type="button" class="btn btn-secondary mt-4" @click="load">{{ t('admin.combos.retry') }}</button>
      </div>
      <div v-else-if="!report" class="flex justify-center py-16"><LoadingSpinner /></div>
      <template v-else>
        <dl class="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <div v-for="card in cards" :key="card.label" class="rounded-xl border border-gray-200 p-4 dark:border-dark-600">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ card.label }}</dt>
            <dd class="mt-1 text-xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ card.value }}</dd>
          </div>
        </dl>

        <p v-if="report.totals.requests === 0" class="rounded-xl border border-dashed border-gray-300 p-6 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-gray-400">
          {{ t('admin.combos.diagnostics.empty') }}
        </p>
        <template v-else>
          <section>
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.combos.diagnostics.trend') }}</h4>
            <div class="mt-3 h-48"><Bar :data="trendData" :options="trendOptions" :aria-label="t('admin.combos.diagnostics.trend')" /></div>
          </section>

          <section>
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.combos.diagnostics.models') }}</h4>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.diagnostics.modelsHint') }}</p>
            <div class="mt-3 overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-600" tabindex="0" role="region" :aria-label="t('admin.combos.diagnostics.models')">
              <table class="w-full min-w-[56rem] text-left text-sm">
                <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-800 dark:text-gray-400">
                  <tr>
                    <th scope="col" class="px-3 py-2">#</th>
                    <th scope="col" class="px-3 py-2">{{ t('admin.combos.editor.model') }}</th>
                    <th scope="col" class="px-3 py-2 text-right">{{ t('admin.combos.diagnostics.attempts') }}</th>
                    <th scope="col" class="px-3 py-2 text-right">{{ t('admin.combos.diagnostics.success') }}</th>
                    <th scope="col" class="px-3 py-2 text-right">{{ t('admin.combos.diagnostics.latency') }}</th>
                    <th scope="col" class="px-3 py-2 text-right">{{ t('admin.combos.diagnostics.firstToken') }}</th>
                    <th scope="col" class="px-3 py-2 text-right">{{ t('admin.combos.diagnostics.fallback') }}</th>
                    <th scope="col" class="px-3 py-2">{{ t('admin.combos.diagnostics.errors') }}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-gray-100 text-gray-800 dark:divide-dark-700 dark:text-gray-200">
                  <tr v-for="target in report.targets" :key="comboTargetKey(target)" class="align-top">
                    <td class="px-3 py-3 tabular-nums">{{ target.position || '–' }}</td>
                    <td class="px-3 py-3">
                      <p class="break-all font-medium">{{ target.model_id }}</p>
                      <p class="text-xs text-gray-500 dark:text-gray-400">
                        {{ groupName(target.group_id) }}<template v-if="!target.position"> · {{ t('admin.combos.diagnostics.removed') }}</template>
                        <template v-if="target.excluded_accounts"> · {{ t('admin.combos.accounts.excluded', { count: target.excluded_accounts }) }}</template>
                      </p>
                      <p v-if="target.advice" class="mt-1 text-xs text-amber-700 dark:text-amber-400">
                        {{ t(`admin.combos.diagnostics.advice.${target.advice}`) }}
                      </p>
                    </td>
                    <td class="px-3 py-3 text-right tabular-nums">{{ target.attempts.toLocaleString() }}</td>
                    <td class="px-3 py-3 text-right tabular-nums">{{ formatComboRate(target.success_rate) }}</td>
                    <td class="px-3 py-3 text-right tabular-nums">{{ formatComboDuration(target.latency_p50_ms) }} / {{ formatComboDuration(target.latency_p95_ms) }}</td>
                    <td class="px-3 py-3 text-right tabular-nums">{{ formatComboDuration(target.first_token_p50_ms) }} / {{ formatComboDuration(target.first_token_p95_ms) }}</td>
                    <td class="px-3 py-3 text-right tabular-nums">{{ target.fallback_in }} / {{ target.fallback_out }}</td>
                    <td class="px-3 py-3">
                      <ul v-if="Object.keys(target.errors).length" class="flex flex-wrap gap-1 text-xs">
                        <li v-for="(count, name) in target.errors" :key="name" class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">
                          {{ errorLabel(String(name)) }}: {{ count }}
                        </li>
                      </ul>
                      <span v-else>–</span>
                      <p v-if="target.last_error_at" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                        {{ t('admin.combos.diagnostics.lastError', { time: formatDateTime(target.last_error_at) }) }}
                      </p>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>

          <section v-if="report.recent_errors.length">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.combos.diagnostics.recentErrors') }}</h4>
              <RouterLink
                :to="{ path: '/admin/ops', query: { open_error_details: '1', combo: combo?.combo_key, error_range: period } }"
                class="text-sm text-primary-600 hover:underline dark:text-primary-400"
              >
                {{ t('admin.combos.diagnostics.openErrorLog') }}
              </RouterLink>
            </div>
            <ul class="mt-3 divide-y divide-gray-100 rounded-xl border border-gray-200 text-sm dark:divide-dark-700 dark:border-dark-600">
              <li v-for="event in report.recent_errors" :key="event.id" class="flex flex-wrap gap-x-4 gap-y-1 px-3 py-2 text-gray-800 dark:text-gray-200">
                <span class="tabular-nums text-gray-500 dark:text-gray-400">{{ formatDateTime(event.created_at) }}</span>
                <span class="break-all font-medium">{{ event.model_id }}</span>
                <span>{{ errorLabel(event.error_class) }}</span>
                <span class="text-gray-500 dark:text-gray-400">{{ formatComboDuration(event.duration_ms) }}</span>
              </li>
            </ul>
          </section>
        </template>
      </template>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { BarElement, CategoryScale, Chart as ChartJS, Legend, LinearScale, Tooltip } from 'chart.js'
import { Bar } from 'vue-chartjs'
import BaseDialog from '@/components/common/BaseDialog.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import combosAPI from '@/api/admin/combos'
import type { ComboDiagnostics, ComboDiagnosticsPeriod, ComboEndpoint, ComboSummary } from '@/api/admin/combos'
import type { AdminGroup } from '@/types'
import { extractI18nErrorMessage } from '@/utils/apiError'
import { formatDateTime } from '@/utils/format'
import { comboTargetKey, formatComboDuration, formatComboRate } from './comboForm'

ChartJS.register(BarElement, CategoryScale, Legend, LinearScale, Tooltip)

const props = defineProps<{ combo: ComboSummary | null; groups: AdminGroup[] }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'edit', id: number): void }>()

const { t, te } = useI18n()

const period = ref<ComboDiagnosticsPeriod>('24h')
const endpoint = ref<ComboEndpoint | ''>('')
const report = ref<ComboDiagnostics | null>(null)
const loading = ref(false)
const error = ref('')
let abort: AbortController | undefined

const periodOptions = computed(() =>
  (['1h', '24h', '7d'] as ComboDiagnosticsPeriod[]).map((value) => ({ value, label: t(`admin.combos.diagnostics.periods.${value}`) }))
)
const endpointOptions = computed(() => [
  { value: '', label: t('admin.combos.diagnostics.allEndpoints') },
  ...(['messages', 'chat_completions', 'responses', 'count_tokens'] as ComboEndpoint[]).map((value) => ({
    value,
    label: t(`admin.combos.endpoints.${value}`)
  }))
])
const cards = computed(() => {
  const totals = report.value?.totals
  if (!totals) return []
  const settled = totals.requests - totals.canceled
  return [
    { label: t('admin.combos.diagnostics.requests'), value: totals.requests.toLocaleString() },
    { label: t('admin.combos.diagnostics.answered'), value: formatComboRate(settled > 0 ? totals.succeeded / settled : null) },
    { label: t('admin.combos.diagnostics.fallbacks'), value: totals.fallbacks.toLocaleString() },
    { label: t('admin.combos.diagnostics.canceled'), value: totals.canceled.toLocaleString() }
  ]
})
const trendData = computed(() => {
  const trend = report.value?.trend ?? []
  return {
    labels: trend.map((point) => formatDateTime(point.at)),
    datasets: [
      { label: t('admin.combos.diagnostics.answered'), data: trend.map((point) => point.requests - point.failed), backgroundColor: '#14b8a6' },
      { label: t('admin.combos.diagnostics.failed'), data: trend.map((point) => point.failed), backgroundColor: '#ef4444' }
    ]
  }
})
const trendOptions = {
  responsive: true,
  maintainAspectRatio: false,
  animation: false as const,
  scales: { x: { stacked: true, ticks: { maxTicksLimit: 6 } }, y: { stacked: true, beginAtZero: true, ticks: { precision: 0 } } }
}

function groupName(id: number) {
  return props.groups.find((group) => group.id === id)?.name ?? t('admin.combos.editor.unknownGroup', { id })
}

function errorLabel(name: string) {
  const key = `admin.combos.diagnostics.errorClasses.${name}`
  return te(key) ? t(key) : t('admin.combos.diagnostics.errorClasses.unknown')
}

function editPriority() {
  if (props.combo) emit('edit', props.combo.id)
}

async function load() {
  abort?.abort()
  if (!props.combo) return
  const request = new AbortController()
  abort = request
  loading.value = true
  error.value = ''
  try {
    const result = await combosAPI.diagnostics(props.combo.id, period.value, endpoint.value, request.signal)
    if (!request.signal.aborted) report.value = result
  } catch (failure) {
    if (!request.signal.aborted) {
      error.value = extractI18nErrorMessage(failure, t, 'admin.combos.errors', t('admin.combos.diagnostics.loadFailed'))
    }
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

watch(
  () => props.combo?.id,
  () => {
    report.value = null
    void load()
  },
  { immediate: true }
)
watch([period, endpoint], load)
onBeforeUnmount(() => abort?.abort())
</script>
