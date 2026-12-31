import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type * as VueI18n from 'vue-i18n'
import OpsDashboard from '../OpsDashboard.vue'
import OpsDashboardHeader from '../components/OpsDashboardHeader.vue'
import OpsErrorDetailsModal from '../components/OpsErrorDetailsModal.vue'
import OpsErrorLogTable from '../components/OpsErrorLogTable.vue'

const api = vi.hoisted(() => ({
  listErrorLogs: vi.fn(),
  listRequestErrors: vi.fn(),
  listUpstreamErrors: vi.fn(),
  getAdvancedSettings: vi.fn(),
  getMetricThresholds: vi.fn(),
  getDashboardOverview: vi.fn(),
  getThroughputTrend: vi.fn(),
  getDashboardSnapshotV2: vi.fn(),
  getLatencyHistogram: vi.fn(),
  getErrorTrend: vi.fn(),
  getErrorDistribution: vi.fn()
}))
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))

vi.mock('@/api/admin/ops', () => ({ default: api, opsAPI: api }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ showError: vi.fn() }),
  useAdminSettingsStore: () => ({ opsMonitoringEnabled: true, opsQueryModeDefault: 'auto', fetch: vi.fn() })
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof VueI18n>()),
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => (params ? `${key} ${JSON.stringify(params)}` : key) })
}))

async function openDashboard(query: Record<string, string>) {
  route.query = query
  const slots = { template: '<div><slot /></div>' }
  const wrapper = shallowMount(OpsDashboard, {
    global: { stubs: { AppLayout: slots, BaseDialog: slots, OpsErrorDetailsModal: false } }
  })
  await flushPromises()
  return wrapper
}

enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.clearAllMocks()
  const reply = { items: [{ id: 5 }], total: 64 }
  api.listErrorLogs.mockResolvedValue(reply)
  api.listRequestErrors.mockResolvedValue(reply)
  api.listUpstreamErrors.mockResolvedValue(reply)
  api.getAdvancedSettings.mockResolvedValue({})
  api.getMetricThresholds.mockResolvedValue(null)
  api.getDashboardSnapshotV2.mockResolvedValue({})
})

describe('error log links into the ops dashboard', () => {
  it('lists every error of one combo over the linked period', async () => {
    const wrapper = await openDashboard({ open_error_details: '1', combo: 'work', error_range: '7d' })
    expect(api.listErrorLogs).toHaveBeenCalledTimes(1)
    expect(api.listErrorLogs.mock.calls[0][0]).toMatchObject({ model: 'work', time_range: '7d', view: 'all', include_recovered: '1' })
    expect(api.listErrorLogs.mock.calls[0][0]).not.toHaveProperty('phase')
    expect(wrapper.getComponent(OpsErrorLogTable).props()).toMatchObject({ total: 64, rows: [{ id: 5 }] })
    expect(wrapper.find('[title^="admin.ops.errorDetails.comboErrors"]').attributes('title')).toContain('"combo":"work"')
  })

  it.each([
    ['upstream', api.listUpstreamErrors],
    ['request', api.listRequestErrors]
  ])('loads the %s errors as soon as the page opens', async (errorType, list) => {
    const wrapper = await openDashboard({ open_error_details: '1', error_type: errorType })
    expect(list).toHaveBeenCalledTimes(1)
    expect(wrapper.getComponent(OpsErrorLogTable).props('total')).toBe(64)
  })

  it('drops the combo filter when the errors are opened from the dashboard itself', async () => {
    const wrapper = await openDashboard({ open_error_details: '1', combo: 'work', error_range: '7d' })
    const modal = wrapper.getComponent(OpsErrorDetailsModal)
    modal.vm.$emit('update:show', false)
    await flushPromises()
    wrapper.getComponent(OpsDashboardHeader).vm.$emit('openErrorDetails', 'request')
    await flushPromises()
    expect(api.listRequestErrors).toHaveBeenCalled()
    expect(api.listRequestErrors.mock.lastCall?.[0]).toMatchObject({ time_range: '1h', view: 'errors' })
    expect(api.listRequestErrors.mock.lastCall?.[0]).not.toHaveProperty('model')
  })
})
