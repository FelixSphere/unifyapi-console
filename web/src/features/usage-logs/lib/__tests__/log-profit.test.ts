/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import { logProfitView } from '../log-profit'

describe('log profit view', () => {
  test('a row without figures is unknown, not zero', () => {
    assert.equal(logProfitView(undefined), null)
    assert.equal(logProfitView(null), null)
    assert.equal(logProfitView({ charged_quota: 750 }), null)
  })

  test('profit and margin come from the stored figures', () => {
    const view = logProfitView({
      cost_quota: 500,
      charged_quota: 750,
      profit_quota: 250,
      cost_ratio: 0.5,
      sell_ratio: 0.75,
    })
    assert.ok(view)
    assert.equal(view.profitQuota, 250)
    assert.equal(view.marginPct, 250 / 750)
    assert.equal(view.tone, 'ok')
    assert.equal(view.costRatio, 0.5)
    assert.equal(view.promotional, false)
  })

  test('a free request is a loss with no margin percentage', () => {
    const view = logProfitView({
      cost_quota: 500,
      charged_quota: 0,
      profit_quota: -500,
    })
    assert.ok(view)
    assert.equal(view.marginPct, null)
    assert.equal(view.tone, 'loss')
  })

  test('a margin under half a point reads as making nothing', () => {
    const view = logProfitView({
      cost_quota: 998,
      charged_quota: 1000,
      profit_quota: 2,
    })
    assert.equal(view?.tone, 'zero')
  })
})
