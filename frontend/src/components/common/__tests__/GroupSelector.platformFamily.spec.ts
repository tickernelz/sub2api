import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import GroupSelector from '../GroupSelector.vue'

const authState = { isSimpleMode: false }

vi.mock('@/stores', () => ({ useAuthStore: () => authState }))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

const groups = [
  { id: 10, name: 'open-models', platform: 'openai', status: 'active' },
  { id: 11, name: 'exp-only', platform: 'experiential', status: 'active' },
  { id: 12, name: 'Composite', platform: 'composite', status: 'active' },
  { id: 13, name: 'Claude', platform: 'anthropic', status: 'active' }
] as any

const mountWithPlatform = (platform: string) => mount(GroupSelector, {
  props: { modelValue: [], groups, platform },
  global: { stubs: { GroupBadge: { props: ['name'], template: '<span>{{ name }}</span>' }, Icon: true } }
})

describe('GroupSelector platform family', () => {
  beforeEach(() => { authState.isSimpleMode = false })

  it('shows OpenAI groups for an Experiential account', () => {
    const text = mountWithPlatform('experiential').text()
    expect(text).toContain('open-models')
    expect(text).toContain('exp-only')
    expect(text).toContain('Composite')
    expect(text).not.toContain('Claude')
  })

  it('does not show Experiential-only groups for an OpenAI account', () => {
    const text = mountWithPlatform('openai').text()
    expect(text).toContain('open-models')
    expect(text).not.toContain('exp-only')
  })

  it('keeps same-platform filtering for other providers', () => {
    const text = mountWithPlatform('anthropic').text()
    expect(text).toContain('Claude')
    expect(text).not.toContain('open-models')
    expect(text).not.toContain('exp-only')
  })
})
