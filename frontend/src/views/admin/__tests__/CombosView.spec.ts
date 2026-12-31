import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type * as VueI18n from 'vue-i18n'
import CombosView from '../CombosView.vue'

const api = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn(), duplicate: vi.fn(), forceTarget: vi.fn(), test: vi.fn() }))
const store = vi.hoisted(() => ({ showSuccess: vi.fn(), showError: vi.fn() }))

vi.mock('@/api/admin/combos', () => ({ default: api }))
vi.mock('@/api/admin/groups', () => ({ default: { getAll: async () => [{ id: 1, name: 'Alpha', platform: 'openai' }] } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => store }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof VueI18n>()),
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => (params ? `${key} ${JSON.stringify(params)}` : key), te: () => true })
}))

const summary = { id: 7, combo_key: 'work', display_name: 'Work', status: 'active', revision: 3, target_count: 2, forced_group_id: 0, forced_model_id: '' }
const detail = { ...summary, targets: [{ group_id: 1, model_id: 'model-a' }, { group_id: 1, model_id: 'model-b' }] }

function mountView() {
  return mount(CombosView, {
    attachTo: document.body,
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="table" /></div>' },
        DataTable: {
          props: ['data'],
          template: '<div v-for="row in data" :key="row.id"><slot name="cell-first_target" :row="row" /><slot name="cell-actions" :row="row" /></div>'
        },
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
        ComboEditorDialog: { props: ['show', 'comboId'], template: '<div v-if="show" data-test="editor">{{ comboId }}</div>' },
        ComboDiagnosticsDialog: true,
        ComboUsageDialog: true,
        ConfirmDialog: true,
        Toggle: true
      }
    }
  })
}

enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.clearAllMocks()
  api.list.mockResolvedValue([summary])
  api.get.mockResolvedValue(detail)
})

describe('CombosView', () => {
  it('duplicates a combo and opens the copy in the editor', async () => {
    api.duplicate.mockResolvedValue({ ...detail, id: 8, combo_key: 'work-copy' })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="combo-duplicate-7"]').trigger('click')
    await flushPromises()
    expect(api.duplicate).toHaveBeenCalledWith(7)
    expect(wrapper.get('[data-test="editor"]').text()).toBe('8')
    expect(api.list).toHaveBeenCalledTimes(2)
  })

  it('forces a model at once and can return to the priority order', async () => {
    const forced = { forced_group_id: 1, forced_model_id: 'model-b', revision: 4 }
    api.forceTarget.mockResolvedValue({ ...detail, ...forced })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="combo-force-open-7"]').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('[data-test="combo-force-option-0"]').element.checked).toBe(true)
    await wrapper.get('[data-test="combo-force-option-2"]').setValue()
    api.list.mockResolvedValue([{ ...summary, ...forced }])
    await wrapper.get('#combo-force-form').trigger('submit')
    await flushPromises()
    expect(api.forceTarget.mock.calls[0]).toEqual([7, expect.objectContaining({ group_id: 1, model_id: 'model-b' }), 3])
    expect(wrapper.get('[data-test="combo-forced-7"]').text()).toContain('model-b')

    api.get.mockResolvedValue({ ...detail, ...forced })
    await wrapper.get('[data-test="combo-force-open-7"]').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('[data-test="combo-force-option-2"]').element.checked).toBe(true)
    await wrapper.get('[data-test="combo-force-option-0"]').setValue()
    await wrapper.get('#combo-force-form').trigger('submit')
    await flushPromises()
    expect(api.forceTarget.mock.calls[1]).toEqual([7, null, 4])
  })

  it('sends a ping or a custom prompt and shows the answer with every failed attempt', async () => {
    const attempt = { group_id: 1, account_id: 3, account_name: 'router', upstream_model: '', effort: 'high', status_code: 0, error_class: '', message: '', duration_ms: 12 }
    api.test.mockResolvedValue({
      success: true, answer: 'pong', truncated: false, status_code: 200, error: '', api_key_name: 'admin key', duration_ms: 40,
      attempts: [
        { ...attempt, model_id: 'model-a', success: false, status_code: 502, error_class: 'transient', message: 'Service Temporarily Unavailable' },
        { ...attempt, model_id: 'model-b', success: true }
      ]
    })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="combo-test-open-7"]').trigger('click')
    await wrapper.get('#combo-test-form').trigger('submit')
    await flushPromises()
    expect(api.test.mock.calls[0].slice(0, 3)).toEqual([7, 'messages', 'Ping. Reply with only "pong".'])
    expect(wrapper.get('[data-test="combo-test-result"]').text()).toContain('pong')
    expect(wrapper.get('[data-test="combo-test-attempt-0"]').text()).toMatch(/model-a.*502.*Service Temporarily Unavailable/)
    expect(wrapper.get('[data-test="combo-test-attempt-1"]').text()).toMatch(/model-b.*"level":"high"/)

    await wrapper.get('[data-test="combo-test-endpoint-responses"]').setValue()
    await wrapper.get('#combo-test-prompt').setValue('What is 2 + 2?')
    api.test.mockRejectedValue({ message: 'offline' })
    await wrapper.get('#combo-test-form').trigger('submit')
    await flushPromises()
    expect(api.test.mock.calls[1].slice(0, 3)).toEqual([7, 'responses', 'What is 2 + 2?'])
    expect(wrapper.find('[data-test="combo-test-result"]').exists()).toBe(false)
    expect(wrapper.get('[role="status"]').text()).toContain('offline')
  })

  it('keeps the dialog open when someone else changed the combo', async () => {
    api.forceTarget.mockRejectedValue({ reason: 'COMBO_REVISION_CONFLICT' })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="combo-force-open-7"]').trigger('click')
    await flushPromises()
    await wrapper.get('#combo-force-form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  })
})
