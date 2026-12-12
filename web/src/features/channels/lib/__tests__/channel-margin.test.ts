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
  aggregateTagMargin,
  channelHasMarginProblem,
  formatFractionRange,
  formatListFraction,
  formatMarginPercent,
  formatSignedFraction,
  formatZhe,
  marginTone,
  type ChannelMargin,
} from '../channel-margin'

// The margin cells show what the server computed, rounded only here.
describe('channel margin formatting', () => {
  test('a fraction of list keeps two decimals and no noise', () => {
    assert.equal(formatListFraction(0.7), '0.70')
    assert.equal(formatListFraction(0.765), '0.765')
    assert.equal(formatListFraction(1), '1.00')
    assert.equal(formatListFraction(1.055), '1.055')
    assert.equal(formatListFraction(0.6499999999), '0.65')
  })

  test('the zh locale reads 0.7 as 7 折 and 0.85 as 8.5 折', () => {
    assert.equal(formatZhe(0.7), '7')
    assert.equal(formatZhe(0.85), '8.5')
    assert.equal(formatZhe(0.765), '7.65')
  })

  test('a shared channel shows the range across its groups', () => {
    assert.equal(formatFractionRange(0.85, 1), '0.85–1.00')
    assert.equal(formatFractionRange(0.7, 0.7), '0.70')
  })

  test('margins are signed and toned: red below zero, amber under half a point', () => {
    assert.equal(formatSignedFraction(0.15), '+0.15')
    assert.equal(formatSignedFraction(-0.05), '-0.05')
    assert.equal(formatSignedFraction(0), '0.00')
    assert.equal(formatMarginPercent(0.176471), '18%')
    assert.equal(marginTone(-0.0001), 'loss')
    assert.equal(marginTone(0), 'zero')
    assert.equal(marginTone(0.0049), 'zero')
    assert.equal(marginTone(0.005), 'ok')
  })

  test('only a loss or a zero margin counts for the filter, not a missing cost', () => {
    const margin = (
      loss: number,
      zero: number,
      unregistered: number,
      firstTier = 0
    ) =>
      ({
        channel_id: 1,
        rows: [],
        summary: {
          rows: 2,
          cost_min: null,
          cost_max: null,
          unregistered_rows: unregistered,
          sell_min: 0.85,
          sell_max: 1,
          worst_margin: null,
          worst_margin_pct: null,
          loss_rows: loss,
          zero_rows: zero,
          disabled_model_rows: 0,
          status: '',
          first_tier_problem_rows: firstTier,
        },
      }) satisfies ChannelMargin
    assert.equal(channelHasMarginProblem(margin(1, 0, 0)), true)
    assert.equal(channelHasMarginProblem(margin(0, 1, 0)), true)
    assert.equal(channelHasMarginProblem(margin(0, 0, 2)), false)
    assert.equal(channelHasMarginProblem(undefined), false)
    assert.equal(
      channelHasMarginProblem(margin(1, 0, 0), 'first_tier'),
      false,
      'a fallback loss is not a primary-route problem'
    )
    assert.equal(
      channelHasMarginProblem(margin(0, 0, 2, 1), 'first_tier'),
      true,
      'an unregistered primary route is'
    )
    assert.equal(channelHasMarginProblem(undefined, 'first_tier'), false)
  })
})

describe('tag row margin summary', () => {
  const channel = (
    id: number,
    s: Partial<ChannelMargin['summary']>
  ): ChannelMargin => ({
    channel_id: id,
    rows: [],
    summary: {
      rows: 1,
      cost_min: null,
      cost_max: null,
      unregistered_rows: 0,
      sell_min: 0.85,
      sell_max: 0.85,
      worst_margin: null,
      worst_margin_pct: null,
      loss_rows: 0,
      zero_rows: 0,
      disabled_model_rows: 0,
      status: '',
      first_tier_problem_rows: 0,
      ...s,
    },
  })

  test('a Kingdee tag: ranges across its suppliers, worst margin, counts by channel', () => {
    const summary = aggregateTagMargin([
      channel(586, {
        cost_min: 0.88,
        cost_max: 1,
        worst_margin: -0.15,
        worst_margin_pct: -0.176471,
        loss_rows: 2,
        first_tier_problem_rows: 1,
      }),
      channel(604, {
        cost_min: 0.7,
        cost_max: 0.85,
        worst_margin: 0,
        worst_margin_pct: 0,
        zero_rows: 1,
      }),
      channel(612, { unregistered_rows: 3, sell_min: 0.8, sell_max: 0.85 }),
      undefined,
    ])
    assert.deepEqual(summary, {
      channels: 3,
      cost_min: 0.7,
      cost_max: 1,
      sell_min: 0.8,
      sell_max: 0.85,
      worst_margin: -0.15,
      worst_margin_pct: -0.176471,
      loss_channels: 1,
      zero_channels: 1,
      unregistered_channels: 1,
      first_tier_problem_channels: 1,
    })
  })

  test('a tag whose channels have no margins yet has no summary', () => {
    assert.equal(aggregateTagMargin([undefined]), null)
  })
})
