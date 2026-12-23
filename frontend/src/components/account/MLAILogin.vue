<template>
  <div class="space-y-4">
    <div class="rounded-lg border border-gray-200 bg-white p-4 dark:border-dark-600 dark:bg-dark-800">
      <div class="mb-3 text-sm text-gray-700 dark:text-gray-200">
        {{ t('admin.accounts.oauth.mlai.description') }}
      </div>

      <button
        v-if="!loginId"
        type="button"
        class="btn btn-primary w-full disabled:cursor-not-allowed disabled:opacity-60"
        :disabled="loading"
        @click="start"
      >
        {{ loading ? t('admin.accounts.oauth.mlai.starting') : t('admin.accounts.oauth.mlai.startButton') }}
      </button>

      <div v-else class="space-y-4">
        <a
          class="btn btn-secondary w-full"
          :href="authorizeUrl"
          target="_blank"
          rel="noopener noreferrer"
        >
          {{ t('admin.accounts.oauth.mlai.openAuthorization') }}
        </a>

        <div class="text-xs text-gray-500 dark:text-gray-400">
          {{ remainingText }}
        </div>

        <div>
          <label class="input-label">{{ t('admin.accounts.oauth.mlai.callbackLabel') }}</label>
          <textarea
            v-model="callbackInput"
            rows="3"
            class="input w-full resize-none font-mono text-xs"
            :placeholder="t('admin.accounts.oauth.mlai.callbackPlaceholder')"
            spellcheck="false"
          ></textarea>
        </div>

        <button
          type="button"
          class="btn btn-primary w-full disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="loading || !callbackInput.trim()"
          @click="complete"
        >
          {{ loading ? t('admin.accounts.oauth.mlai.completing') : t('admin.accounts.oauth.mlai.complete') }}
        </button>
      </div>
    </div>

    <div v-if="error" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">
      {{ error }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { MLAILoginAccountOptions, MLAILoginCompleteRequest } from '@/api/admin/mlai'

const props = withDefaults(defineProps<{
  proxyId?: number | null
  accountOptions?: MLAILoginAccountOptions
}>(), {
  proxyId: null,
  accountOptions: () => ({}),
})

const emit = defineEmits<{
  (e: 'created', account: Record<string, unknown>): void
  (e: 'error', message: string): void
}>()

const { t } = useI18n()

const loading = ref(false)
const error = ref('')
const loginId = ref('')
const authorizeUrl = ref('')
const callbackInput = ref('')
const expiresAt = ref(0)
const now = ref(Date.now())

let clockTimer: ReturnType<typeof setInterval> | null = null

const remainingSeconds = computed(() => Math.max(0, Math.floor((expiresAt.value - now.value) / 1000)))
const remainingText = computed(() => `${remainingSeconds.value}s`)

function stopClock() {
  if (clockTimer) {
    clearInterval(clockTimer)
    clockTimer = null
  }
}

async function start() {
  loading.value = true
  error.value = ''
  try {
    const started = await adminAPI.mlai.startLogin(props.proxyId ? { proxy_id: props.proxyId } : {})
    loginId.value = started.login_id
    authorizeUrl.value = started.authorize_url
    expiresAt.value = Date.now() + started.expires_in * 1000
    now.value = Date.now()
    stopClock()
    clockTimer = setInterval(() => {
      now.value = Date.now()
      if (remainingSeconds.value <= 0) {
        stopClock()
      }
    }, 1000)
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err)
  } finally {
    loading.value = false
  }
}

async function complete() {
  if (!loginId.value || !callbackInput.value.trim()) return
  loading.value = true
  error.value = ''
  try {
    const payload: MLAILoginCompleteRequest = {
      ...props.accountOptions,
      login_id: loginId.value,
      callback: callbackInput.value.trim(),
      proxy_id: props.proxyId ?? undefined,
    }
    const result = await adminAPI.mlai.completeLogin(payload)
    stopClock()
    emit('created', result.account ?? {})
  } catch (err: any) {
    error.value = err?.response?.data?.detail || err?.message || t('admin.accounts.oauth.authFailed')
    emit('error', error.value)
  } finally {
    loading.value = false
  }
}

onBeforeUnmount(stopClock)

defineExpose({ start, complete })
</script>
