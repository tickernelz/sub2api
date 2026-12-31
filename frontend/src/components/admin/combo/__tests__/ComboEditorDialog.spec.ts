import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type * as VueI18n from 'vue-i18n'
import type { AdminGroup } from '@/types'
import type { ComboModel, ComboPreviewRow, ComboTargetInput } from '@/api/admin/combos'
import ComboEditorDialog from '../ComboEditorDialog.vue'
import ComboTargetList from '../ComboTargetList.vue'
import { comboPreviewRequestFrom, emptyComboForm, suggestComboKey, validateComboForm } from '../comboForm'

const api = vi.hoisted(() => ({
  get: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  preview: vi.fn(),
  diagnostics: vi.fn(),
  groupModels: vi.fn(),
  searchRegistry: vi.fn()
}))

vi.mock('@/api/admin/combos', () => ({ default: api }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof VueI18n>()),
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => (params ? `${key} ${JSON.stringify(params)}` : key),
    te: () => true
  })
}))

const groups = [
  { id: 1, name: 'Alpha', platform: 'openai' },
  { id: 2, name: 'Beta', platform: 'anthropic' }
] as AdminGroup[]

const savedCombo: ComboModel = {
  id: 7,
  combo_key: 'work-assistant',
  display_name: 'Work assistant',
  description: '',
  status: 'active',
  revision: 3,
  default_effort: 'max',
  allow_vision: true,
  allow_video_read: false,
  system_instruction: '',
  scope_all_groups: true,
  access_group_ids: null,
  forced_group_id: 0,
  forced_model_id: '',
  targets: [
    { id: 1, combo_id: 7, position: 1, group_id: 1, model_id: 'model-a', vision_mode: 'auto', video_mode: 'auto', registry_model: '', effort_levels: null, effort_override: '', excluded_account_ids: [] },
    { id: 2, combo_id: 7, position: 2, group_id: 2, model_id: 'model-b', vision_mode: 'auto', video_mode: 'auto', registry_model: '', effort_levels: null, effort_override: '', excluded_account_ids: [] }
  ],
  updated_at: ''
}

function mountEditor(stubs: Record<string, boolean> = {}) {
  return mount(ComboEditorDialog, {
    props: { show: true, comboId: 7, groups },
    attachTo: document.body,
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        ConfirmDialog: true,
        ComboPreviewPanel: true,
        Select: true,
        ...stubs
      }
    }
  })
}

enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
  api.get.mockResolvedValue(structuredClone(savedCombo))
  api.diagnostics.mockResolvedValue({ targets: [] })
  api.preview.mockResolvedValue({ endpoint: 'messages', rejected: false, media: [], rows: [] })
})

describe('ComboEditorDialog', () => {
  it('saves the reordered priority with the loaded revision', async () => {
    api.update.mockResolvedValue(savedCombo)
    const wrapper = mountEditor()
    await flushPromises()
    await wrapper.get('[data-test="combo-target-1"] button').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    const [id, payload] = api.update.mock.calls[0]
    expect(id).toBe(7)
    expect(payload.revision).toBe(3)
    expect(payload.targets).toEqual([
      { group_id: 2, model_id: 'model-b', vision_mode: 'auto', video_mode: 'auto', registry_model: '', effort_levels: null, effort_override: '', excluded_account_ids: [] },
      { group_id: 1, model_id: 'model-a', vision_mode: 'auto', video_mode: 'auto', registry_model: '', effort_levels: null, effort_override: '', excluded_account_ids: [] }
    ])
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('keeps the draft after a revision conflict and can save it over the newer version', async () => {
    api.update.mockRejectedValueOnce({ reason: 'COMBO_REVISION_CONFLICT', message: 'conflict' }).mockResolvedValueOnce(savedCombo)
    const wrapper = mountEditor()
    await flushPromises()
    await wrapper.get('#combo-name').setValue('My draft')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.emitted('saved')).toBeUndefined()
    expect((wrapper.get('#combo-name').element as HTMLInputElement).value).toBe('My draft')

    api.get.mockResolvedValueOnce({ ...structuredClone(savedCombo), revision: 4 })
    await wrapper.findAll('[role="alert"] button')[1].trigger('click')
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.update.mock.calls[1][1]).toMatchObject({ revision: 4, display_name: 'My draft' })
  })

  it('loads the route preview again when the same combo is reopened', async () => {
    const wrapper = mountEditor()
    await flushPromises()
    await wrapper.setProps({ show: false })
    api.preview.mockClear()
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(api.preview).toHaveBeenCalledTimes(1)
  })

  it('blocks saving an invalid model ID', async () => {
    const wrapper = mountEditor()
    await flushPromises()
    await wrapper.get('#combo-key').setValue('Not Valid!')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.update).not.toHaveBeenCalled()
    expect(wrapper.get('#combo-key-hint').text()).toBe('admin.combos.validation.keyFormat')
  })
})

describe('model picker', () => {
  async function openModels() {
    const account = { platform: 'openai', upstream_model: 'fast-alias', status: 'ready' }
    const listed = [
      {
        model_id: 'fast-alias',
        ready_accounts: 3,
        accounts: [
          { ...account, id: 1, name: 'router-one', upstream_model: 'vendor/fast' },
          { ...account, id: 2, name: 'router-two' },
          { ...account, id: 3, name: 'router-three' },
          { ...account, id: 4, name: 'router-four', status: 'rate_limited' }
        ]
      },
      { model_id: 'other-model', ready_accounts: 1, accounts: [{ ...account, id: 5, name: 'solo', upstream_model: 'other-model' }] }
    ]
    api.groupModels.mockImplementation(async (_groupId: number, model?: string) => (model ? [] : listed))
    const wrapper = mountEditor({ Select: false })
    await flushPromises()
    await wrapper.get('#combo-add-group').trigger('click')
    document.querySelector<HTMLElement>('.select-option')!.click()
    await vi.waitFor(() => expect(document.querySelector('.select-option')).toBeNull())
    await wrapper.get('#combo-add-model').trigger('click')
    await flushPromises()
    return wrapper
  }

  async function searchOptions(text: string) {
    const input = document.querySelector<HTMLInputElement>('.select-search-input')!
    input.value = text
    input.dispatchEvent(new Event('input'))
    await flushPromises()
    return [...document.querySelectorAll<HTMLElement>('.select-option')]
  }

  it('shows the accounts behind a mapped model and the full list once it is picked', async () => {
    const wrapper = await openModels()
    const option = document.querySelector<HTMLElement>('.select-option')!
    expect(option.textContent).toContain('router-one → vendor/fast')
    expect(option.textContent).not.toContain('router-four')
    expect(option.textContent).toContain('"count":1')
    option.click()
    await flushPromises()
    const rows = wrapper.findAll('[data-test="combo-model-accounts"] li')
    expect(rows).toHaveLength(4)
    expect(rows[3].text()).toContain('admin.combos.accountStatus.rate_limited')
  })

  it('finds a model by account name', async () => {
    await openModels()
    const [typed, match, ...rest] = await searchOptions('solo')
    expect(typed.textContent).toContain('"solo"')
    expect(match.textContent).toContain('other-model')
    expect(rest).toHaveLength(0)
  })

  it('warns when no account serves a typed model', async () => {
    const wrapper = await openModels()
    const [typed] = await searchOptions('missing-model')
    typed.click()
    await flushPromises()
    expect(api.groupModels).toHaveBeenLastCalledWith(1, 'missing-model')
    expect(wrapper.get('[data-test="combo-model-accounts"]').text()).toBe('admin.combos.editor.noAccounts')
  })
})

describe('ComboTargetList', () => {
  it('saves a manual image choice and offers video only where it can arrive', async () => {
    const row = {
      state: 'skipped', ready_accounts: 1, total_accounts: 1, supports_vision: false, supports_video_read: false,
      video_endpoints: [], effort_levels: [], effort_known: true, vision_known: true, registry_models: [], unmatched_models: []
    }
    api.preview.mockResolvedValue({
      endpoint: 'messages', rejected: false, media: [],
      rows: [
        { ...row, group_id: 1, model_id: 'model-a', video_paths: [] },
        { ...row, group_id: 2, model_id: 'model-b', video_paths: ['messages'] }
      ]
    })
    api.update.mockResolvedValue(savedCombo)
    const wrapper = mountEditor()
    await flushPromises()
    expect(wrapper.find('[data-test="combo-video-0"]').exists()).toBe(false)
    await wrapper.get('[data-test="combo-vision-0"]').setValue('yes')
    await wrapper.get('[data-test="combo-video-1"]').setValue('no')
    expect(wrapper.get('[data-test="combo-target-0"]').text()).toContain('admin.combos.capability.manual')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.update.mock.calls[0][1].targets).toEqual([
      { group_id: 1, model_id: 'model-a', vision_mode: 'yes', video_mode: 'auto', registry_model: '', effort_levels: null, effort_override: '', excluded_account_ids: [] },
      { group_id: 2, model_id: 'model-b', vision_mode: 'auto', video_mode: 'no', registry_model: '', effort_levels: null, effort_override: '', excluded_account_ids: [] }
    ])
  })

  it('matches an unknown model with the registry and accepts custom effort levels', async () => {
    api.preview.mockResolvedValue({
      endpoint: 'messages', rejected: false, media: [],
      rows: [
        {
          state: 'selected', group_id: 1, model_id: 'model-a', ready_accounts: 1, total_accounts: 1, supports_vision: false, vision_known: false,
          supports_video_read: false, video_endpoints: [], video_paths: [], effort_levels: [], effort_known: false,
          registry_models: [], unmatched_models: ['glm/glm-5.4-custom']
        }
      ]
    })
    api.searchRegistry.mockImplementation(async (query: string) => ({
      updated_at: '2026-12-30T00:00:00Z',
      models: query === 'glm 5.4' ? [{ id: 'zhipuai/glm-5.4', name: 'GLM-5.4', effort_known: true, effort_levels: ['low', 'high', 'max'], image: true, video: true }] : []
    }))
    api.update.mockResolvedValue(savedCombo)
    const wrapper = mountEditor({ Select: false })
    await flushPromises()
    expect(wrapper.get('[data-test="combo-effort-chip-0"]').text()).toBe('admin.combos.editor.effortUnknown')

    const details = wrapper.get('[data-test="combo-details-0"]')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    await wrapper.get('#combo-registry-0').trigger('click')
    await flushPromises()
    const match = [...document.querySelectorAll<HTMLElement>('.select-option')].find((option) => option.textContent?.includes('zhipuai/glm-5.4'))!
    expect(match.textContent).toContain('low, high, max')
    match.click()
    await flushPromises()
    await wrapper.get('[data-test="combo-effort-custom-0"]').setValue(true)
    await wrapper.get('[data-test="combo-effort-max-0"]').setValue(true)
    await wrapper.get('[data-test="combo-effort-low-0"]').setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.update.mock.calls[0][1].targets[0]).toMatchObject({ registry_model: 'zhipuai/glm-5.4', effort_levels: ['low', 'max'] })
  })

  it('excludes accounts for one model, keeps the last one and shows the saved choice', async () => {
    const account = { platform: 'openai', upstream_model: 'model-a', status: 'ready' }
    api.groupModels.mockResolvedValue([
      { model_id: 'model-a', ready_accounts: 3, accounts: [9, 4, 5].map((id) => ({ ...account, id, name: `account-${id}` })) }
    ])
    const saved = structuredClone(savedCombo)
    saved.targets![0].excluded_account_ids = [9]
    api.get.mockResolvedValue(saved)
    api.update.mockResolvedValue(savedCombo)
    const wrapper = mountEditor()
    await flushPromises()
    const details = wrapper.get('[data-test="combo-accounts-0"]')
    expect(details.get('summary').text()).toBe('admin.combos.accounts.someExcluded {"count":1}')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle')
    await flushPromises()
    const box = (id: number) => wrapper.get<HTMLInputElement>(`[data-test="combo-account-0-${id}"]`)
    expect(api.groupModels).toHaveBeenLastCalledWith(1, 'model-a')
    expect([9, 4, 5].map((id) => box(id).element.checked)).toEqual([false, true, true])

    await box(4).setValue(false)
    expect(box(5).element.disabled).toBe(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.update.mock.calls[0][1].targets.map((target: ComboTargetInput) => target.excluded_account_ids)).toEqual([[4, 9], []])
  })

  it('saves a fixed effort and the forced model, and releases it with its row', async () => {
    api.update.mockResolvedValue(savedCombo)
    const wrapper = mountEditor()
    await flushPromises()
    await wrapper.get('[data-test="combo-effort-override-1"]').setValue('high')
    const force = wrapper.get('[data-test="combo-force-1"]')
    expect(force.attributes('aria-pressed')).toBe('false')
    await force.trigger('click')
    expect(force.attributes('aria-pressed')).toBe('true')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.update.mock.calls[0][1]).toMatchObject({
      forced_group_id: 2,
      forced_model_id: 'model-b',
      targets: [{ effort_override: '' }, { effort_override: 'high' }]
    })

    await wrapper.get('[data-test="combo-target-1"] [aria-label^="admin.combos.editor.removeTarget"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.update.mock.calls[1][1]).toMatchObject({ forced_group_id: 0, forced_model_id: '' })
  })

  it.each<[string, Partial<ComboTargetInput>, Partial<ComboPreviewRow>, string[], boolean]>([
    ['supported levels', {}, { effort_known: true, effort_levels: ['low', 'high', 'max'] }, ['', 'low', 'high', 'max'], false],
    ['no effort control', {}, { effort_known: true, effort_levels: [] }, [''], false],
    ['unknown levels', {}, { effort_known: false, effort_levels: [] }, ['', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'], false],
    ['custom levels', { effort_levels: ['medium'] }, { effort_known: true, effort_levels: ['low', 'high'] }, ['', 'medium'], false],
    ['a saved level outside the list', { effort_override: 'xhigh' }, { effort_known: true, effort_levels: ['low', 'high'] }, ['', 'low', 'high', 'xhigh'], true]
  ])('offers only the effort the model supports: %s', async (_name, target, row, expected, warns) => {
    const wrapper = mount(ComboTargetList, {
      props: {
        modelValue: [{ ...savedCombo.targets![0], ...target }],
        groups,
        previewRows: [{ group_id: 1, model_id: 'model-a', video_paths: [], registry_models: [], unmatched_models: [], ...row }] as unknown as ComboPreviewRow[]
      }
    })
    const select = wrapper.get<HTMLSelectElement>('[data-test="combo-effort-override-0"]')
    expect([...select.element.options].map((option) => option.value)).toEqual(expected)
    expect(select.element.value).toBe(target.effort_override ?? '')
    expect(wrapper.text().includes('admin.combos.editor.effortOverrideUnlisted')).toBe(warns)
    await wrapper.setProps({ modelValue: [{ ...savedCombo.targets![0], ...target, effort_levels: ['low'] }] })
    expect([...select.element.options].map((option) => option.value)).toEqual(target.effort_override ? ['', 'low', 'xhigh'] : ['', 'low'])
  })

  it('keeps keyboard focus on the moved row and announces its position', async () => {
    const wrapper = mount(ComboTargetList, {
      props: {
        modelValue: savedCombo.targets!,
        groups,
        previewRows: [] as ComboPreviewRow[],
        'onUpdate:modelValue': (value: ComboTargetInput[]) => wrapper.setProps({ modelValue: value })
      },
      attachTo: document.body
    })
    await wrapper.get('[data-test="combo-target-1"] button').trigger('click')
    await flushPromises()
    expect(document.activeElement?.getAttribute('aria-label')).toBe('admin.combos.editor.moveDown {"model":"model-b"}')
    expect(wrapper.get('[role="status"]').text()).toContain('"position":1')
  })
})

describe('comboForm', () => {
  it('suggests client-safe model IDs', () => {
    expect(suggestComboKey('  Asisten Kerja #1 ')).toBe('asisten-kerja-1')
  })

  it('rejects a model ID that points at its own target', () => {
    const form = { ...emptyComboForm(), comboKey: 'model-a', targets: [{ group_id: 1, model_id: 'Model-A', vision_mode: 'auto' as const, video_mode: 'auto' as const, registry_model: '', effort_levels: null, effort_override: '' as const, excluded_account_ids: [] }] }
    expect(validateComboForm(form)).toEqual({ comboKey: 'keySelfReference' })
  })

  it('previews images and video together without losing either input', () => {
    const request = comboPreviewRequestFrom(emptyComboForm(), {
      endpoint: 'responses',
      media: 'image_video',
      tools: true,
      requestedEffort: 'max'
    })
    expect(request).toMatchObject({ has_image: true, has_video: true, has_tools: true, endpoint: 'responses', requested_effort: 'max' })
  })
})
