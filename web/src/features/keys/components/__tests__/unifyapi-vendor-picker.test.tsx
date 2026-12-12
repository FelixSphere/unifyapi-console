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
// UNIFYAPI-FORK: vendor-scoped API keys.
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import type { TFunction } from 'i18next'
import { renderToStaticMarkup } from 'react-dom/server'

import {
  ALL_MODELS_VENDOR,
  formatVendorDiscount,
  getApiKeyFormDefaultValues,
  getApiKeyFormSchema,
  tokenVendorKeyLabel,
  transformFormDataToPayload,
} from '../../lib'
import type { TokenVendorOffer } from '../../types'
import { VendorPicker } from '../unifyapi-vendor-picker'

const t = ((key: string, options?: Record<string, unknown>) =>
  key.replace(/\{\{(\w+)\}\}/g, (_, name: string) =>
    String(options?.[name] ?? '')
  )) as TFunction

const glm: TokenVendorOffer = {
  id: 'zai',
  name: 'Zhipu GLM',
  models: ['glm-5', 'glm-5.1'],
  discount: { ratio: 0.88 },
}
const xai: TokenVendorOffer = {
  id: 'xai',
  name: 'xAI',
  models: ['grok-4.6', 'grok-4.7'],
  discount: { ratio: 0.85, exceptions: [{ model: 'grok-4.7', ratio: 0.9 }] },
}

describe('vendor-scoped API keys', () => {
  test('the discount badge shows the common ratio and each exception', () => {
    assert.equal(formatVendorDiscount(glm.discount), '0.88x')
    assert.equal(formatVendorDiscount(xai.discount), '0.85x (grok-4.7 0.9x)')
  })

  test('a key is labelled by its vendor, a key without one as all models', () => {
    assert.equal(tokenVendorKeyLabel(t, 'zai'), 'Zhipu GLM key')
    assert.equal(tokenVendorKeyLabel(t, ''), 'All models')
    assert.equal(tokenVendorKeyLabel(t, null), 'All models')
  })

  test('creating a key requires a vendor when the server offers any', () => {
    const values = { ...getApiKeyFormDefaultValues(false), name: 'key' }
    assert.equal(
      getApiKeyFormSchema(t, 5, true).safeParse(values).success,
      false
    )
    assert.equal(
      getApiKeyFormSchema(t, 5, true).safeParse({ ...values, vendor: 'zai' })
        .success,
      true
    )
  })

  test('an untouched vendor is not sent, and all models is sent as empty', () => {
    const values = getApiKeyFormDefaultValues(false)
    assert.equal('vendor' in transformFormDataToPayload(values), false)
    assert.equal(
      transformFormDataToPayload({ ...values, vendor: 'zai' }).vendor,
      'zai'
    )
    assert.equal(
      transformFormDataToPayload({ ...values, vendor: ALL_MODELS_VENDOR })
        .vendor,
      ''
    )
  })

  test('only the exempt group is offered an all-models key', () => {
    const customer = renderToStaticMarkup(
      <VendorPicker
        vendors={[glm, xai]}
        allModelsAllowed={false}
        value=''
        onValueChange={() => {}}
      />
    )
    assert.ok(customer.includes('glm-5.1'))
    assert.ok(customer.includes('0.85x (grok-4.7 0.9x)'))
    assert.equal(customer.includes('All models'), false)

    const staff = renderToStaticMarkup(
      <VendorPicker
        vendors={[glm]}
        allModelsAllowed
        value={ALL_MODELS_VENDOR}
        onValueChange={() => {}}
      />
    )
    assert.ok(staff.includes('All models'))
  })
})
