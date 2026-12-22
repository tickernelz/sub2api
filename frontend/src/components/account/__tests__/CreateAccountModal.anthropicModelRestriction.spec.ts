import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { createAccountMock, exchangeCodeMock, showErrorMock, showSuccessMock } = vi.hoisted(() => ({
  createAccountMock: vi.fn(),
  exchangeCodeMock: vi.fn(),
  showErrorMock: vi.fn(),
  showSuccessMock: vi.fn()
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: showErrorMock,
    showSuccess: showSuccessMock,
    showInfo: vi.fn(),
    showWarning: vi.fn()
  })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    get isSimpleMode() {
      return true
    }
  })
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      create: createAccountMock,
      exchangeCode: exchangeCodeMock,
      probeUpstreamBilling: vi.fn().mockResolvedValue({}),
      previewUpstreamGroup: vi.fn(),
      syncUpstreamModels: vi.fn().mockResolvedValue({ models: [] }),
      checkMixedChannelRisk: vi.fn().mockResolvedValue({ has_risk: false })
    },
    settings: {
      getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false, providers: [] }),
      getSettings: vi.fn().mockResolvedValue({})
    },
    tlsFingerprintProfiles: {
      list: vi.fn().mockResolvedValue([])
    }
  }
}))

vi.mock('@/api/admin/accounts', () => ({
  getAntigravityDefaultModelMapping: vi.fn().mockResolvedValue([]),
  accountsAPI: {
    syncUpstreamModels: vi.fn().mockResolvedValue({ models: [] }),
    syncUpstreamModelsPreview: vi.fn().mockResolvedValue({ models: [] })
  }
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key })
  }
})

import CreateAccountModal from '../CreateAccountModal.vue'

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: { show: { type: Boolean, default: false } },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
})

const OAuthAuthorizationFlowStub = defineComponent({
  name: 'OAuthAuthorizationFlow',
  emits: ['cookie-auth'],
  template: `<button data-testid="anthropic-cookie-auth" type="button" @click="$emit('cookie-auth', 'session-key')">cookie</button>`
})

const GroupSelectorStub = defineComponent({
  name: 'GroupSelector',
  props: { modelValue: { type: Array, default: () => [] } },
  emits: ['update:modelValue'],
  template: '<div />'
})

const ModelWhitelistSelectorStub = defineComponent({
  name: 'ModelWhitelistSelector',
  props: {
    modelValue: { type: Array, default: () => [] },
    modelMappings: { type: Array, default: () => [] },
    platform: String,
    syncCredentials: Object
  },
  emits: ['update:modelValue', 'upstream-synced'],
  template: `<button type="button" data-testid="model-whitelist-selector" @click="$emit('update:modelValue', ['claude-opus-5-6'])">models</button>`
})

function mountModal() {
  return mount(CreateAccountModal, {
    props: { show: true, proxies: [], groups: [] },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
        OAuthAuthorizationFlow: OAuthAuthorizationFlowStub,
        ConfirmDialog: true,
        Select: true,
        Icon: true,
        PlatformIcon: true,
        ProxySelector: true,
        ProxyAdBanner: true,
        GroupSelector: GroupSelectorStub,
        ModelWhitelistSelector: ModelWhitelistSelectorStub,
        QuotaLimitCard: true
      }
    }
  })
}

describe('CreateAccountModal Anthropic model restriction', () => {
  beforeEach(() => {
    createAccountMock.mockReset().mockResolvedValue({ id: 88, platform: 'anthropic', type: 'oauth' })
    exchangeCodeMock.mockReset().mockResolvedValue({ access_token: 'token', org_uuid: 'org' })
    showErrorMock.mockReset()
    showSuccessMock.mockReset()
  })

  it('offers model restriction and mapping for Anthropic OAuth-based creation', () => {
    const wrapper = mountModal()
    expect(wrapper.find('[data-testid="anthropic-oauth-model-restriction"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="anthropic-model-restriction-mapping-tab"]').exists()).toBe(true)
    expect(wrapper.findComponent(ModelWhitelistSelectorStub).props('platform')).toBe('anthropic')
  })

  it('saves the whitelist as model_mapping on the Anthropic OAuth cookie creation path', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="model-whitelist-selector"]').trigger('click')
    const nameInput = wrapper.get('form#create-account-form input[type="text"]')
    await nameInput.setValue('claude-oauth')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    await wrapper.get('[data-testid="anthropic-cookie-auth"]').trigger('click')
    await vi.waitFor(() => expect(createAccountMock).toHaveBeenCalledTimes(1))

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.platform).toBe('anthropic')
    expect(payload?.type).toBe('oauth')
    expect(payload?.credentials?.model_mapping).toEqual({ 'claude-opus-5-6': 'claude-opus-5-6' })
  })

  it('includes the service account model mapping section and injection for Anthropic Vertex', () => {
    const source = readFileSync(
      resolve(process.cwd(), 'src/components/account/CreateAccountModal.vue'),
      'utf8'
    )
    expect(source).toContain('data-testid="anthropic-service-account-model-restriction"')
    expect(source).toContain("if (form.platform === 'anthropic') {\n      const modelMapping = buildModelMappingObject")
  })
})
