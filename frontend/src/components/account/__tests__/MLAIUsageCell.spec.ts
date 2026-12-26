import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import MLAIUsageCell from '../MLAIUsageCell.vue'
import type { Account, AccountUsageInfo, MLAIPlanInfo } from '@/types'

const { getUsage } = vi.hoisted(() => ({ getUsage: vi.fn() }))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: { getUsage }
  }
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key} ${JSON.stringify(params)}` : key
    })
  }
})

const account = (): Account => ({
  id: 240,
  name: 'mlai-account',
  platform: 'mlai',
  type: 'oauth',
  proxy_id: null,
  concurrency: 1,
  priority: 1,
  status: 'active',
  error_message: null,
  last_used_at: null,
  expires_at: null,
  auto_pause_on_expired: false,
  extra: {},
  created_at: '2026-12-23T00:00:00Z',
  updated_at: '2026-12-23T00:00:00Z'
} as unknown as Account)

const plan = (): MLAIPlanInfo => ({
  plan: 'infinite',
  status: 'trialing',
  trial_active: true,
  period_start: '2026-12-23T14:38:05Z',
  period_end: '2026-12-30T14:38:05Z',
  runs: 638,
  daily_run_limit: 300,
  credits_used: 858,
  credits_bank: 25,
  sampled_at: '2026-12-26T03:02:40Z'
})

const usage = (): AccountUsageInfo => ({
  updated_at: '2026-12-26T03:02:40Z',
  source: 'passive',
  five_hour: null,
  seven_day: null,
  seven_day_sonnet: null,
  mlai_plan: plan()
} as AccountUsageInfo)

describe('MLAIUsageCell', () => {
  beforeEach(() => {
    getUsage.mockReset()
  })

  it('shows the period run total separately from the daily run limit', async () => {
    getUsage.mockResolvedValue(usage())
    const wrapper = mount(MLAIUsageCell, { props: { account: account() } })
    await flushPromises()

    expect(getUsage).toHaveBeenCalledWith(240, 'passive')
    const runs = wrapper.get('[data-testid="mlai-runs-period"]')
    expect(runs.text()).toContain('admin.accounts.mlaiUsage.runsThisPeriod')
    expect(runs.text()).toContain('638')
    expect(runs.text()).not.toContain('300')
    const limit = wrapper.get('[data-testid="mlai-daily-limit"]')
    expect(limit.text()).toContain('admin.accounts.mlaiUsage.dailyRunLimit')
    expect(limit.text()).toContain('300')
    expect(wrapper.text()).not.toContain('runsToday')
    expect(wrapper.text()).not.toContain('638/300')
    const sampled = wrapper.get('[data-testid="mlai-sampled-at"]')
    expect(sampled.text()).toContain('admin.accounts.mlaiUsage.sampledAt')
    expect(sampled.text()).toContain('2026-12-26')
  })

  it('shows runs used today against the daily limit next to the period total', async () => {
    getUsage.mockResolvedValue({
      ...usage(),
      mlai_plan: { ...plan(), daily_runs: 192 }
    })
    const wrapper = mount(MLAIUsageCell, { props: { account: account() } })
    await flushPromises()

    const today = wrapper.get('[data-testid="mlai-runs-today"]')
    expect(today.text()).toContain('admin.accounts.mlaiUsage.runsToday')
    expect(today.text()).toContain('192 / 300')
    const period = wrapper.get('[data-testid="mlai-runs-period"]')
    expect(period.text()).toContain('admin.accounts.mlaiUsage.runsThisPeriod')
    expect(period.text()).toContain('638')
    expect(wrapper.find('[data-testid="mlai-daily-limit"]').exists()).toBe(false)
  })

  it('renders today runs without a denominator when the daily limit is unlimited', async () => {
    getUsage.mockResolvedValue({
      ...usage(),
      mlai_plan: { ...plan(), daily_run_limit: 0, daily_runs: 5 }
    })
    const wrapper = mount(MLAIUsageCell, { props: { account: account() } })
    await flushPromises()

    expect(wrapper.get('[data-testid="mlai-runs-today"]').text()).toContain('5')
    expect(wrapper.get('[data-testid="mlai-runs-today"]').text()).not.toContain('/')
  })

  it('renders an unlimited daily limit without a numerator', async () => {
    getUsage.mockResolvedValue({
      ...usage(),
      mlai_plan: { ...plan(), daily_run_limit: 0 }
    })
    const wrapper = mount(MLAIUsageCell, { props: { account: account() } })
    await flushPromises()

    expect(wrapper.get('[data-testid="mlai-daily-limit"]').text()).toContain('∞')
  })
})
