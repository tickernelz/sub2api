<template>
  <BaseDialog :show="combo !== null" :title="t('admin.combos.usage.title')" width="wide" @close="emit('close')">
    <div v-if="combo" class="space-y-4">
      <p class="text-sm text-gray-600 dark:text-gray-300">{{ t('admin.combos.usage.hint', { key: combo.combo_key }) }}</p>
      <p v-if="combo.status !== 'active'" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-900/20 dark:text-amber-200">
        {{ t('admin.combos.usage.inactive') }}
      </p>
      <div v-for="example in examples" :key="example.endpoint">
        <div class="mb-1 flex items-center justify-between gap-2">
          <h4 class="text-sm font-medium text-gray-900 dark:text-white">{{ t(`admin.combos.endpoints.${example.endpoint}`) }}</h4>
          <button type="button" class="btn btn-secondary btn-sm" @click="copyToClipboard(example.command)">
            <Icon name="copy" size="sm" class="mr-1" />{{ t('common.copy') }}
          </button>
        </div>
        <pre class="overflow-x-auto rounded-lg bg-gray-900 p-3 text-xs text-gray-100"><code>{{ example.command }}</code></pre>
      </div>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import type { ComboEndpoint, ComboSummary } from '@/api/admin/combos'
import { useClipboard } from '@/composables/useClipboard'

const props = defineProps<{ combo: ComboSummary | null }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const { t } = useI18n()
const { copyToClipboard } = useClipboard()

const examples = computed<Array<{ endpoint: ComboEndpoint; command: string }>>(() => {
  const model = props.combo?.combo_key ?? ''
  return [
    {
      endpoint: 'messages',
      command: curl('/v1/messages', ['x-api-key: $API_KEY', 'anthropic-version: 2023-06-01'], {
        model,
        max_tokens: 256,
        messages: [{ role: 'user', content: 'Hello' }]
      })
    },
    {
      endpoint: 'chat_completions',
      command: curl('/v1/chat/completions', ['Authorization: Bearer $API_KEY'], {
        model,
        messages: [{ role: 'user', content: 'Hello' }]
      })
    },
    {
      endpoint: 'responses',
      command: curl('/v1/responses', ['Authorization: Bearer $API_KEY'], { model, input: 'Hello' })
    }
  ]
})

function curl(path: string, headers: string[], body: Record<string, unknown>) {
  return [
    `curl ${window.location.origin}${path}`,
    ...['content-type: application/json', ...headers].map((header) => `  -H "${header}"`),
    `  -d '${JSON.stringify(body)}'`
  ].join(' \\\n')
}
</script>
