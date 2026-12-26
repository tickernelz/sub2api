import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import PlatformIcon from '../PlatformIcon.vue'

describe('PlatformIcon ML.ai', () => {
  it('renders the ML.ai brand mark instead of the generic platform icon', () => {
    const wrapper = mount(PlatformIcon, { props: { platform: 'mlai' } })
    const svg = wrapper.get('svg')
    expect(svg.element.getAttribute('viewBox')).toBe('5.5 10.5 21 11')
    expect(svg.element.getAttribute('aria-hidden')).toBe('true')
    expect(svg.findAll('path')).toHaveLength(1)
    expect(svg.get('path').attributes('d')).toContain('M5.68 5.792')
  })

  it('keeps the generic icon for other platforms', () => {
    const wrapper = mount(PlatformIcon, { props: { platform: 'meta' } })
    expect(wrapper.get('svg').element.getAttribute('viewBox')).toBe('0 0 24 24')
  })
})
