import { expect, test } from 'vitest'

import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
} from '../channel-form'
import {
  extractRedirectModels,
  validateModelMappingJson,
} from '../model-mapping-validation'

test('candidate arrays validate and survive form submission unchanged', () => {
  const mapping = '{"a":["x","","x","y"],"b":"z"}'
  expect(validateModelMappingJson(mapping)).toEqual({ valid: true })
  const data = {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'channel',
    models: 'a,b',
    model_mapping: mapping,
  }
  expect(channelFormSchema.safeParse(data).success).toBe(true)
  expect(transformFormDataToCreatePayload(data).channel.model_mapping).toBe(
    mapping
  )
  expect(transformFormDataToUpdatePayload(data, 1).model_mapping).toBe(mapping)
  expect(extractRedirectModels(mapping)).toEqual(['x', 'y', 'z'])
})

test.each([
  null,
  1,
  true,
  {},
  [['x']],
  ['x', null],
  ['x', 1],
  ['x', false],
  ['x', {}],
])('rejects invalid mapping value %j', (value) => {
  const mapping = JSON.stringify({ a: value })
  expect(validateModelMappingJson(mapping).valid).toBe(false)
  expect(
    channelFormSchema.safeParse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'channel',
      models: 'a',
      model_mapping: mapping,
    }).success
  ).toBe(false)
})

test.each(['null', '[]', '1', 'true', '"a"', '{bad'])(
  'rejects non-object or malformed root %s',
  (mapping) => {
    expect(validateModelMappingJson(mapping).valid).toBe(false)
  }
)

test.each(['', '  ', '{}', '{"a":[]}', '{"a":["",""]}', '{"a":"x"}'])(
  'accepts empty and legacy mapping %s',
  (mapping) => {
    expect(validateModelMappingJson(mapping).valid).toBe(true)
  }
)
