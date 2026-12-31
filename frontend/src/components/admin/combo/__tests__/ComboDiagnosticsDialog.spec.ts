import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import type * as VueI18n from 'vue-i18n'
import type { ComboSummary } from '@/api/admin/combos'
import ComboDiagnosticsDialog from '../ComboDiagnosticsDialog.vue'

const api = vi.hoisted(() => ({ diagnostics: vi.fn() }))

vi.mock('@/api/admin/combos', () => ({ default: api }))
vi.mock('vue-chartjs', () => ({ Bar: { template: '<div />' } }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof VueI18n>()),
  useI18n: () => ({ t: (key: string) => key, te: () => true })
}))

it('links to the errors of this combo for the selected period', async () => {
  api.diagnostics.mockResolvedValue({
    totals: { requests: 1, succeeded: 0, failed: 1, canceled: 0, fallbacks: 0 },
    trend: [],
    targets: [],
    recommended_order: [],
    recent_errors: [{ id: 1, group_id: 1, model_id: 'model-a', error_class: 'transient', duration_ms: 5, created_at: '2026-12-31T00:00:00Z' }]
  })
  const wrapper = mount(ComboDiagnosticsDialog, {
    props: { combo: { id: 7, combo_key: 'work', display_name: 'Work' } as ComboSummary, groups: [] },
    global: {
      stubs: {
        RouterLink: RouterLinkStub,
        BaseDialog: { template: '<div><slot /></div>' },
        Select: { name: 'Select', props: ['id', 'modelValue'], template: '<div />' }
      }
    }
  })
  await flushPromises()
  const link = () => wrapper.getComponent(RouterLinkStub).props('to')
  expect(link()).toEqual({ path: '/admin/ops', query: { open_error_details: '1', combo: 'work', error_range: '24h' } })
  wrapper.getComponent({ name: 'Select' }).vm.$emit('update:modelValue', '7d')
  await flushPromises()
  expect(link()).toMatchObject({ query: { error_range: '7d' } })
})
