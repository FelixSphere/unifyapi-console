/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import type { Channel } from '../../types'
import {
  aggregateChannelsByTag,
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

describe('tag aggregate vendor', () => {
  const child = (id: number, tag: string, model_vendor: string | null) =>
    ({
      id,
      tag,
      model_vendor,
      type: 1,
      group: 'default',
      used_quota: 0,
      response_time: 0,
      priority: 0,
      weight: 0,
      status: 1,
    }) as unknown as Channel

  test('one vendor, mixed, and unknown children', () => {
    const rows = aggregateChannelsByTag([
      child(1, 'a', 'anthropic'),
      child(2, 'a', 'anthropic'),
      child(3, 'b', 'anthropic'),
      child(4, 'b', 'openai'),
      child(5, 'c', null),
      child(6, 'c', 'zai'),
    ])
    const byTag = Object.fromEntries(rows.map((row) => [row.tag, row]))
    assert.equal(byTag.a.model_vendor, 'anthropic')
    assert.equal(byTag.b.model_vendor, 'mixed')
    assert.equal(byTag.c.model_vendor, 'zai')
  })
})
