/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
/*
UNIFYAPI-FORK: the long-context tier on an extra model.

A model sold with a price past a context threshold used to need a hand-written
billing expression, which kept it off Customer model prices. The form now
carries the tier, so what matters is that it reaches the wire in the shape the
server reads, can be cleared, and refuses the same mistakes the server does.
*/
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import type { ExtraModelDraft, ExtraModelRow } from '../../types'
import {
  draftToPayload,
  emptyDraft,
  rowToDraft,
  rowToPayload,
  validateDraft,
} from '../extra-models-logic'

function sol(over: Partial<ExtraModelDraft> = {}): ExtraModelDraft {
  return {
    ...emptyDraft(),
    model: 'gpt-6.2-sol',
    input_usd: '2',
    output_usd: '10',
    cache_read_usd: '0.1',
    cache_write_usd: '2.5',
    tier_threshold_tokens: '272000',
    tier_input_usd: '4',
    tier_output_usd: '15',
    tier_cache_read_usd: '0.2',
    tier_cache_write_usd: '5',
    vendor: 'openai',
    ...over,
  }
}

function errorFields(d: ExtraModelDraft) {
  return validateDraft(d, [], []).map((e) => e.field)
}

describe('long-context tier', () => {
  test('is sent in the shape ExtraModel.context_tier reads', () => {
    assert.deepEqual(draftToPayload(sol()), {
      input_usd: 2,
      output_usd: 10,
      cache_read_usd: 0.1,
      cache_write_usd: 2.5,
      vendor: 'openai',
      context_tier: {
        threshold_tokens: 272000,
        input_usd: 4,
        output_usd: 15,
        cache_read_usd: 0.2,
        cache_write_usd: 5,
      },
    })
  })

  test('all fields blank means no tier', () => {
    const cleared = sol({
      tier_threshold_tokens: '',
      tier_input_usd: '',
      tier_output_usd: '',
      tier_cache_read_usd: '',
      tier_cache_write_usd: '',
    })
    assert.deepEqual(errorFields(cleared), [])
    assert.equal('context_tier' in draftToPayload(cleared), false)
  })

  test('a valid tier passes', () => {
    assert.deepEqual(errorFields(sol()), [])
  })

  test('refuses what the server refuses', () => {
    assert.deepEqual(errorFields(sol({ tier_threshold_tokens: '0' })), [
      'tier_threshold_tokens',
    ])
    assert.deepEqual(errorFields(sol({ tier_threshold_tokens: '272k' })), [
      'tier_threshold_tokens',
    ])
    assert.deepEqual(errorFields(sol({ tier_input_usd: '' })), [
      'tier_input_usd',
    ])
    assert.deepEqual(errorFields(sol({ tier_output_usd: '0' })), [
      'tier_output_usd',
    ])
    // Below the base price: the two rows typed the wrong way round.
    assert.deepEqual(errorFields(sol({ tier_input_usd: '1' })), [
      'tier_input_usd',
    ])
    assert.deepEqual(errorFields(sol({ tier_output_usd: '5' })), [
      'tier_output_usd',
    ])
    assert.deepEqual(errorFields(sol({ tier_cache_read_usd: '9' })), [
      'tier_cache_read_usd',
    ])
    assert.deepEqual(errorFields(sol({ tier_cache_write_usd: '-1' })), [
      'tier_cache_write_usd',
    ])
  })

  test('a saved row round-trips through the edit form unchanged', () => {
    const row: ExtraModelRow = {
      model: 'gpt-6.2-sol',
      vendor: 'openai',
      input_usd: 2,
      output_usd: 10,
      cache_read_usd: 0.1,
      cache_write_usd: 2.5,
      context_tier: {
        threshold_tokens: 272000,
        input_usd: 4,
        output_usd: 15,
        cache_read_usd: 0.2,
        cache_write_usd: 5,
        cache_write_1h_usd: 8,
      },
      discount: 1,
      model_ratio: 1,
      completion_ratio: 5,
    }
    assert.deepEqual(rowToDraft(row), sol())
    // Saving another row re-sends this one; a field the form cannot edit
    // must not be lost on the way.
    assert.deepEqual(rowToPayload(row).context_tier, row.context_tier)
  })
})
