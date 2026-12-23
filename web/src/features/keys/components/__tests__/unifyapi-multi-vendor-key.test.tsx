/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
// UNIFYAPI-FORK: one key may hold several vendors (operator decision
// 2026-12-23).
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import type { TFunction } from 'i18next'
import { renderToStaticMarkup } from 'react-dom/server'

import {
  ALL_MODELS_VENDOR,
  formatTokenVendors,
  getApiKeyFormDefaultValues,
  getApiKeyFormSchema,
  parseTokenVendors,
  toggleAllTokenVendors,
  toggleTokenVendor,
  tokenVendorKeyLabel,
  transformFormDataToPayload,
} from '../../lib'
import type { TokenVendorOffer } from '../../types'
import { VendorPicker } from '../unifyapi-vendor-picker'

const t = ((key: string, options?: Record<string, unknown>) =>
  key.replace(/\{\{(\w+)\}\}/g, (_, name: string) =>
    String(options?.[name] ?? '')
  )) as TFunction

const offer = (id: string, models: string[]): TokenVendorOffer => ({
  id,
  name: id,
  models,
  discount: { ratio: 0.85 },
})

describe('multi-vendor API keys', () => {
  test('a vendor list has the same spelling as the server stores', () => {
    assert.deepEqual(parseTokenVendors(' zai, google ,,'), ['zai', 'google'])
    assert.deepEqual(parseTokenVendors(''), [])
    assert.deepEqual(parseTokenVendors(null), [])
    assert.equal(formatTokenVendors(['zai', 'google', 'zai']), 'google,zai')
  })

  test('vendors toggle and combine; all models excludes them', () => {
    let value = ''
    value = toggleTokenVendor(value, 'zai')
    assert.equal(value, 'zai')
    value = toggleTokenVendor(value, 'google')
    assert.equal(value, 'google,zai')
    value = toggleTokenVendor(value, 'zai')
    assert.equal(value, 'google')
    assert.equal(toggleTokenVendor(value, ALL_MODELS_VENDOR), ALL_MODELS_VENDOR)
    assert.equal(toggleTokenVendor(ALL_MODELS_VENDOR, 'zai'), 'zai')
    assert.equal(toggleTokenVendor(ALL_MODELS_VENDOR, ALL_MODELS_VENDOR), '')
    assert.equal(toggleTokenVendor('google', 'google'), '')
  })

  test('select all picks every vendor; again clears them', () => {
    const offered = ['zai', 'anthropic', 'google', 'openai']
    const all = toggleAllTokenVendors('zai', offered)
    assert.equal(all, 'anthropic,google,openai,zai')
    assert.equal(toggleAllTokenVendors(all, offered), '')
    assert.equal(toggleAllTokenVendors(ALL_MODELS_VENDOR, offered), all)
  })

  test('a multi-vendor key is labelled by every vendor in picker order', () => {
    assert.equal(tokenVendorKeyLabel(t, 'google,zai'), 'Google + Zhipu GLM key')
    assert.equal(
      tokenVendorKeyLabel(t, 'zai,anthropic'),
      'Anthropic + Zhipu GLM key'
    )
  })

  test('several vendors are a valid choice and are sent as one list', () => {
    const values = {
      ...getApiKeyFormDefaultValues(false),
      name: 'key',
      vendor: 'google,zai',
    }
    assert.equal(
      getApiKeyFormSchema(t, 5, true).safeParse(values).success,
      true
    )
    assert.equal(transformFormDataToPayload(values).vendor, 'google,zai')
  })

  test('every chosen vendor is checked in the picker', () => {
    const markup = renderToStaticMarkup(
      <VendorPicker
        vendors={[
          offer('zai', ['glm-5.3']),
          offer('google', ['gemini-3.5-flash']),
          offer('openai', ['gpt-6-luna']),
        ]}
        allModelsAllowed={false}
        value='google,zai'
        onValueChange={() => {}}
        multiple
      />
    )
    assert.equal(markup.match(/role="checkbox"/g)?.length, 3)
    assert.equal(markup.match(/aria-checked="true"/g)?.length, 2)
  })

  test('editing an existing key stays single-select', () => {
    const markup = renderToStaticMarkup(
      <VendorPicker
        vendors={[
          offer('zai', ['glm-5.3']),
          offer('google', ['gemini-3.5-flash']),
        ]}
        allModelsAllowed={false}
        value='zai'
        onValueChange={() => {}}
      />
    )
    assert.ok(markup.includes('role="radiogroup"'))
    assert.equal(markup.match(/role="radio"/g)?.length, 2)
    assert.equal(markup.includes('role="checkbox"'), false)
  })
})
