/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import {
  getChannelDisplayIcon,
  getChannelModelVendorIcon,
  getChannelTypeIcon,
} from '../channel-utils'

// A GLM or Kimi channel on an OpenAI-compatible type must show its vendor's
// logo, and anything the server could not name keeps the type's logo.
describe('channel vendor icon', () => {
  test('a known vendor wins over the API type', () => {
    assert.equal(
      getChannelDisplayIcon({ type: 1, model_vendor: 'zai' }),
      'Zhipu'
    )
    assert.equal(
      getChannelDisplayIcon({ type: 1, model_vendor: 'moonshotai' }),
      'Moonshot'
    )
    assert.equal(
      getChannelDisplayIcon({ type: 1, model_vendor: 'anthropic' }),
      'Claude'
    )
  })

  test('mixed, unknown or absent falls back to the type icon', () => {
    for (const vendor of [
      'mixed',
      'typesafe',
      'not-a-vendor',
      '',
      null,
      undefined,
    ]) {
      assert.equal(getChannelModelVendorIcon(vendor), null)
      assert.equal(
        getChannelDisplayIcon({ type: 14, model_vendor: vendor }),
        getChannelTypeIcon(14)
      )
    }
  })
})
