import { describe, expect, it } from 'vitest'
import { schedulingGroupPlatforms } from '../platformFamily'

describe('schedulingGroupPlatforms', () => {
  it('lets an Experiential account join OpenAI groups', () => {
    expect(schedulingGroupPlatforms('experiential').sort()).toEqual(['experiential', 'openai'])
  })

  it('keeps the family one-directional', () => {
    expect(schedulingGroupPlatforms('openai')).toEqual(['openai'])
  })

  it('leaves other platforms unchanged', () => {
    expect(schedulingGroupPlatforms('anthropic')).toEqual(['anthropic'])
    expect(schedulingGroupPlatforms('')).toEqual([])
  })
})
