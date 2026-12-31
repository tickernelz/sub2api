<template>
  <BaseDialog :show="combo !== null" :title="t('admin.combos.test.title')" width="wide" @close="emit('close')">
    <form id="combo-test-form" class="space-y-4" @submit.prevent="run">
      <p class="text-sm text-gray-600 dark:text-gray-300">{{ t('admin.combos.test.hint', { key: combo?.combo_key ?? '' }) }}</p>
      <p v-if="combo && combo.status !== 'active'" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-900/20 dark:text-amber-200">
        {{ t('admin.combos.test.inactive') }}
      </p>
      <fieldset>
        <legend class="input-label">{{ t('admin.combos.preview.endpoint') }}</legend>
        <div class="flex flex-wrap gap-x-5 gap-y-2">
          <label v-for="value in endpoints" :key="value" class="flex items-center gap-2 text-sm text-gray-800 dark:text-gray-200">
            <input
              v-model="endpoint"
              type="radio"
              name="combo-test-endpoint"
              class="border-gray-300 text-primary-600"
              :value="value"
              :data-test="`combo-test-endpoint-${value}`"
            />
            {{ t(`admin.combos.endpoints.${value}`) }}
          </label>
        </div>
      </fieldset>
      <div>
        <label class="input-label" for="combo-test-prompt">{{ t('admin.combos.test.prompt') }}</label>
        <textarea id="combo-test-prompt" v-model="prompt" class="input" rows="3" maxlength="4000" required aria-describedby="combo-test-prompt-hint" />
        <p id="combo-test-prompt-hint" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.test.promptHint') }}</p>
      </div>
    </form>

    <div class="mt-4" role="status">
      <p v-if="running" class="text-sm text-gray-600 dark:text-gray-300">{{ t('admin.combos.test.running') }}</p>
      <p v-else-if="error" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/30 dark:text-red-300">{{ error }}</p>
      <section v-else-if="result" class="space-y-3" data-test="combo-test-result">
        <p
          class="rounded-lg px-3 py-2 text-sm"
          :class="
            result.success
              ? 'bg-emerald-50 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-200'
              : 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
          "
        >
          <template v-if="answered">
            {{ t('admin.combos.test.answered', { model: answered.model_id, group: groupName(answered.group_id), time: formatComboDuration(result.duration_ms) }) }}
          </template>
          <template v-else>{{ t('admin.combos.test.failed', { error: result.error || t('admin.combos.test.noMessage') }) }}</template>
        </p>
        <div v-if="result.success">
          <h4 class="input-label">{{ t('admin.combos.test.answer') }}</h4>
          <p class="max-h-60 overflow-y-auto whitespace-pre-wrap break-words rounded-lg bg-gray-100 p-3 text-sm text-gray-900 dark:bg-dark-900 dark:text-gray-100">{{ result.answer || t('admin.combos.test.emptyAnswer') }}</p>
          <p v-if="result.truncated" class="mt-1 text-xs text-amber-700 dark:text-amber-400">{{ t('admin.combos.test.truncated') }}</p>
        </div>
        <div v-if="result.attempts.length">
          <h4 class="input-label">{{ t('admin.combos.test.attempts') }}</h4>
          <ol class="space-y-2">
            <li
              v-for="(attempt, index) in result.attempts"
              :key="index"
              class="rounded-lg border border-gray-200 p-3 text-xs text-gray-600 dark:border-dark-600 dark:text-gray-300"
              :data-test="`combo-test-attempt-${index}`"
            >
              <p class="flex flex-wrap items-baseline justify-between gap-x-3">
                <span class="break-all text-sm font-medium text-gray-900 dark:text-white">{{ index + 1 }}. {{ attempt.model_id }}</span>
                <span :class="attempt.success ? 'text-emerald-700 dark:text-emerald-300' : 'text-red-600 dark:text-red-400'">
                  {{ attempt.success ? t('admin.combos.test.ok') : failureLabel(attempt) }}
                </span>
              </p>
              <p class="mt-1 break-words">{{ attemptDetails(attempt) }}</p>
              <p v-if="attempt.message" class="mt-1 break-words text-red-600 dark:text-red-400">{{ attempt.message }}</p>
            </li>
          </ol>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.combos.test.billed', { key: result.api_key_name }) }}</p>
      </section>
    </div>

    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" @click="emit('close')">{{ t('common.close') }}</button>
        <button type="submit" form="combo-test-form" class="btn btn-primary" :disabled="running || !prompt.trim()">
          {{ t(result || error ? 'admin.combos.test.again' : 'admin.combos.test.send') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import combosAPI from '@/api/admin/combos'
import type { ComboSummary, ComboTestAttempt, ComboTestEndpoint, ComboTestResult } from '@/api/admin/combos'
import type { AdminGroup } from '@/types'
import { extractI18nErrorMessage } from '@/utils/apiError'
import { formatComboDuration } from './comboForm'

const DEFAULT_PROMPT = 'Ping. Reply with only "pong".'
const endpoints: ComboTestEndpoint[] = ['messages', 'chat_completions', 'responses']

const props = defineProps<{ combo: ComboSummary | null; groups: AdminGroup[] }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const { t, te } = useI18n()

const endpoint = ref<ComboTestEndpoint>('messages')
const prompt = ref(DEFAULT_PROMPT)
const running = ref(false)
const error = ref('')
const result = ref<ComboTestResult | null>(null)
let request: AbortController | undefined

const answered = computed(() => (result.value?.success ? result.value.attempts.find((attempt) => attempt.success) : undefined))

function groupName(id: number) {
  return props.groups.find((group) => group.id === id)?.name ?? t('admin.combos.editor.unknownGroup', { id })
}

function failureLabel(attempt: ComboTestAttempt) {
  const key = `admin.combos.diagnostics.errorClasses.${attempt.error_class}`
  const label = te(key) ? t(key) : t('admin.combos.diagnostics.errorClasses.unknown')
  return attempt.status_code ? `${label} (${attempt.status_code})` : label
}

function attemptDetails(attempt: ComboTestAttempt) {
  const effort = attempt.effort === '' ? 'effortDefault' : attempt.effort === 'none' ? 'effortOff' : 'effort'
  return [
    groupName(attempt.group_id),
    attempt.account_name,
    attempt.upstream_model && attempt.upstream_model !== attempt.model_id ? `→ ${attempt.upstream_model}` : '',
    attempt.account_id ? t(`admin.combos.test.${effort}`, { level: attempt.effort }) : '',
    formatComboDuration(attempt.duration_ms)
  ]
    .filter(Boolean)
    .join(' · ')
}

async function run() {
  if (!props.combo || running.value) return
  const current = new AbortController()
  request = current
  running.value = true
  error.value = ''
  result.value = null
  try {
    const reply = await combosAPI.test(props.combo.id, endpoint.value, prompt.value.trim(), current.signal)
    if (!current.signal.aborted) result.value = reply
  } catch (cause) {
    if (!current.signal.aborted) error.value = extractI18nErrorMessage(cause, t, 'admin.combos.errors', t('admin.combos.test.requestFailed'))
  } finally {
    if (request === current) running.value = false
  }
}

function reset() {
  request?.abort()
  running.value = false
  error.value = ''
  result.value = null
  prompt.value = DEFAULT_PROMPT
}

watch(() => props.combo?.id, reset)
onBeforeUnmount(() => request?.abort())
</script>
