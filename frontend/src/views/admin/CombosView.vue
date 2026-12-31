<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-center gap-3">
          <SearchInput v-model="search" class="w-full sm:w-72" :placeholder="t('admin.combos.searchPlaceholder')" />
          <Select v-model="statusFilter" class="w-40" :options="statusOptions" :aria-label="t('admin.combos.columns.status')" />
          <div class="ml-auto flex gap-2">
            <button type="button" class="btn btn-secondary" :disabled="loading" :aria-label="t('common.refresh')" @click="load">
              <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
            </button>
            <button type="button" class="btn btn-primary" data-test="combo-create" @click="openEditor(null)">
              <Icon name="plus" size="md" class="mr-1" />{{ t('admin.combos.create') }}
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <div v-if="loadError" role="alert" class="py-12 text-center">
          <p class="text-sm text-red-600 dark:text-red-400">{{ loadError }}</p>
          <button type="button" class="btn btn-secondary mt-4" @click="load">{{ t('admin.combos.retry') }}</button>
        </div>
        <DataTable v-else :columns="columns" :data="visibleCombos" :loading="loading" row-key="id">
          <template #cell-combo_key="{ row }">
            <div class="min-w-0">
              <p class="font-medium text-gray-900 dark:text-white">{{ row.display_name || row.combo_key }}</p>
              <button
                type="button"
                class="mt-0.5 inline-flex items-center gap-1 rounded font-mono text-xs text-gray-500 hover:text-primary-600 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-gray-400"
                :aria-label="t('admin.combos.copyKey', { key: row.combo_key })"
                @click="copyToClipboard(row.combo_key)"
              >
                {{ row.combo_key }}<Icon name="copy" size="xs" />
              </button>
            </div>
          </template>
          <template #cell-status="{ row }">
            <span class="inline-flex rounded-md px-2 py-0.5 text-xs font-medium" :class="statusClass(row.status)">
              {{ t(`admin.combos.status.${row.status}`) }}
            </span>
          </template>
          <template #cell-first_target="{ row }">
            <div v-if="row.forced_group_id" class="text-sm" :data-test="`combo-forced-${row.id}`">
              <p class="break-all text-gray-900 dark:text-gray-100">{{ row.forced_model_id }}</p>
              <p class="text-xs text-gray-500 dark:text-gray-400">
                {{ groupName(row.forced_group_id) }} ·
                <span class="font-medium text-primary-700 dark:text-primary-300">{{ t('admin.combos.force.badge') }}</span>
              </p>
            </div>
            <div v-else-if="row.first_target" class="text-sm">
              <p class="break-all text-gray-900 dark:text-gray-100">{{ row.first_target.model_id }}</p>
              <p class="text-xs text-gray-500 dark:text-gray-400">
                {{ groupName(row.first_target.group_id) }}
                <template v-if="row.target_count > 1"> · {{ t('admin.combos.fallbackCount', { count: row.target_count - 1 }) }}</template>
              </p>
            </div>
          </template>
          <template #cell-capabilities="{ row }">
            <div class="flex flex-wrap gap-1 text-xs text-gray-700 dark:text-gray-300">
              <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">{{ t('admin.combos.media.text') }}</span>
              <span v-if="row.allow_vision" class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">{{ t('admin.combos.media.image') }}</span>
              <span v-if="row.allow_video_read" class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">{{ t('admin.combos.media.video') }}</span>
              <span v-if="row.default_effort" class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-dark-700">{{ row.default_effort }}</span>
            </div>
          </template>
          <template #cell-actions="{ row }">
            <div class="flex items-center gap-1">
              <Toggle
                :model-value="row.status === 'active'"
                :aria-label="t('admin.combos.toggle', { key: row.combo_key })"
                :disabled="busyId === row.id"
                @update:model-value="toggleStatus(row, $event)"
              />
              <button type="button" class="combo-action" :aria-label="t('admin.combos.usage.open', { key: row.combo_key })" @click="usageCombo = row">
                <Icon name="play" size="sm" />
              </button>
              <button
                type="button"
                class="combo-action"
                :aria-label="t('admin.combos.test.open', { key: row.combo_key })"
                :title="t('admin.combos.test.title')"
                :data-test="`combo-test-open-${row.id}`"
                @click="testing = row"
              >
                <Icon name="beaker" size="sm" />
              </button>
              <button type="button" class="combo-action" :aria-label="t('admin.combos.diagnostics.open', { key: row.combo_key })" @click="diagnosticsCombo = row">
                <Icon name="chart" size="sm" />
              </button>
              <button
                type="button"
                class="combo-action"
                :class="row.forced_group_id ? 'text-primary-700 dark:text-primary-300' : ''"
                :aria-label="t('admin.combos.force.open', { key: row.combo_key })"
                :title="t('admin.combos.force.title')"
                :data-test="`combo-force-open-${row.id}`"
                @click="forcing = row"
              >
                <Icon name="bolt" size="sm" />
              </button>
              <button type="button" class="combo-action" :aria-label="t('admin.combos.edit', { key: row.combo_key })" @click="openEditor(row.id)">
                <Icon name="edit" size="sm" />
              </button>
              <button
                type="button"
                class="combo-action"
                :aria-label="t('admin.combos.duplicate', { key: row.combo_key })"
                :title="t('admin.combos.duplicateTitle')"
                :disabled="busyId === row.id"
                :data-test="`combo-duplicate-${row.id}`"
                @click="duplicateAndEdit(row)"
              >
                <Icon name="copy" size="sm" />
              </button>
              <button
                type="button"
                class="combo-action hover:text-red-600 dark:hover:text-red-400"
                :aria-label="t('admin.combos.delete', { key: row.combo_key })"
                @click="deleting = row"
              >
                <Icon name="trash" size="sm" />
              </button>
            </div>
          </template>
          <template #empty>
            <EmptyState v-if="combos.length" :title="t('admin.combos.noMatches')" :description="t('admin.combos.noMatchesHint')" />
            <EmptyState
              v-else
              :title="t('admin.combos.empty')"
              :description="t('admin.combos.emptyHint')"
              :action-text="t('admin.combos.create')"
              @action="openEditor(null)"
            />
          </template>
        </DataTable>
      </template>
    </TablePageLayout>

    <ComboEditorDialog :show="editorOpen" :combo-id="editingId" :groups="groups" @close="editorOpen = false" @saved="onSaved" />
    <ComboDiagnosticsDialog :combo="diagnosticsCombo" :groups="groups" @close="diagnosticsCombo = null" @edit="editFromDiagnostics" />
    <ComboUsageDialog :combo="usageCombo" @close="usageCombo = null" />
    <ComboTestDialog :combo="testing" :groups="groups" @close="testing = null" />
    <ComboForceDialog :combo="forcing" :groups="groups" @close="forcing = null" @saved="onForced" />
    <ConfirmDialog
      :show="deleting !== null"
      :title="t('admin.combos.deleteTitle')"
      :message="t('admin.combos.deleteMessage', { key: deleting?.combo_key ?? '' })"
      :confirm-text="t('common.delete')"
      danger
      @confirm="confirmDelete"
      @cancel="deleting = null"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import ComboDiagnosticsDialog from '@/components/admin/combo/ComboDiagnosticsDialog.vue'
import ComboEditorDialog from '@/components/admin/combo/ComboEditorDialog.vue'
import ComboForceDialog from '@/components/admin/combo/ComboForceDialog.vue'
import ComboTestDialog from '@/components/admin/combo/ComboTestDialog.vue'
import ComboUsageDialog from '@/components/admin/combo/ComboUsageDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DataTable from '@/components/common/DataTable.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import combosAPI from '@/api/admin/combos'
import type { ComboModel, ComboStatus, ComboSummary } from '@/api/admin/combos'
import groupsAPI from '@/api/admin/groups'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import type { AdminGroup } from '@/types'
import { extractI18nErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const { copyToClipboard } = useClipboard()

const combos = ref<ComboSummary[]>([])
const groups = ref<AdminGroup[]>([])
const loading = ref(false)
const loadError = ref('')
const search = ref('')
const statusFilter = ref<ComboStatus | ''>('')
const editorOpen = ref(false)
const editingId = ref<number | null>(null)
const diagnosticsCombo = ref<ComboSummary | null>(null)
const usageCombo = ref<ComboSummary | null>(null)
const testing = ref<ComboSummary | null>(null)
const forcing = ref<ComboSummary | null>(null)
const deleting = ref<ComboSummary | null>(null)
const busyId = ref<number | null>(null)

const columns = computed(() => [
  { key: 'combo_key', label: t('admin.combos.columns.name'), sortable: true },
  { key: 'status', label: t('admin.combos.columns.status'), sortable: true },
  { key: 'first_target', label: t('admin.combos.columns.firstChoice') },
  { key: 'capabilities', label: t('admin.combos.columns.capabilities') },
  { key: 'actions', label: t('admin.combos.columns.actions') }
])
const statusOptions = computed(() => [
  { value: '', label: t('admin.combos.allStatuses') },
  ...(['active', 'draft', 'disabled'] as ComboStatus[]).map((value) => ({ value, label: t(`admin.combos.status.${value}`) }))
])
const visibleCombos = computed(() => {
  const query = search.value.trim().toLowerCase()
  return combos.value.filter(
    (combo) =>
      (!statusFilter.value || combo.status === statusFilter.value) &&
      (!query ||
        [combo.combo_key, combo.display_name, combo.first_target?.model_id ?? ''].some((text) => text.toLowerCase().includes(query)))
  )
})

function statusClass(status: ComboStatus) {
  if (status === 'active') return 'bg-emerald-50 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300'
  if (status === 'draft') return 'bg-amber-50 text-amber-800 dark:bg-amber-900/30 dark:text-amber-300'
  return 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
}

function groupName(id: number) {
  return groups.value.find((group) => group.id === id)?.name ?? t('admin.combos.editor.unknownGroup', { id })
}

function errorText(error: unknown, fallback: string) {
  return extractI18nErrorMessage(error, t, 'admin.combos.errors', fallback)
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [comboList, groupList] = await Promise.all([combosAPI.list(), groupsAPI.getAll()])
    combos.value = comboList
    groups.value = groupList
  } catch (error) {
    loadError.value = errorText(error, t('admin.combos.loadFailed'))
  } finally {
    loading.value = false
  }
}

function openEditor(id: number | null) {
  editingId.value = id
  editorOpen.value = true
}

function editFromDiagnostics(id: number) {
  diagnosticsCombo.value = null
  openEditor(id)
}

function onSaved(combo: ComboModel) {
  editorOpen.value = false
  appStore.showSuccess(t('admin.combos.saved', { key: combo.combo_key }))
  void load()
}

function onForced(combo: ComboModel) {
  forcing.value = null
  appStore.showSuccess(
    combo.forced_group_id
      ? t('admin.combos.force.applied', { key: combo.combo_key, model: combo.forced_model_id })
      : t('admin.combos.force.released', { key: combo.combo_key })
  )
  void load()
}

async function duplicateAndEdit(combo: ComboSummary) {
  if (busyId.value !== null) return
  busyId.value = combo.id
  try {
    const copy = await combosAPI.duplicate(combo.id)
    appStore.showSuccess(t('admin.combos.duplicated', { key: copy.combo_key }))
    openEditor(copy.id)
  } catch (error) {
    appStore.showError(errorText(error, t('admin.combos.duplicateFailed')))
  } finally {
    busyId.value = null
    await load()
  }
}

async function toggleStatus(combo: ComboSummary, active: boolean) {
  if (busyId.value !== null) return
  busyId.value = combo.id
  try {
    await combosAPI.setStatus(combo.id, active ? 'active' : 'disabled', combo.revision)
  } catch (error) {
    appStore.showError(errorText(error, t('admin.combos.saveFailed')))
  } finally {
    busyId.value = null
    await load()
  }
}

async function confirmDelete() {
  const combo = deleting.value
  deleting.value = null
  if (!combo) return
  try {
    await combosAPI.remove(combo.id)
    appStore.showSuccess(t('admin.combos.deleted', { key: combo.combo_key }))
  } catch (error) {
    appStore.showError(errorText(error, t('admin.combos.deleteFailed')))
  }
  await load()
}

onMounted(load)
</script>

<style scoped>
.combo-action {
  @apply inline-flex h-9 w-9 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:text-gray-400 dark:hover:bg-dark-700;
}
</style>
