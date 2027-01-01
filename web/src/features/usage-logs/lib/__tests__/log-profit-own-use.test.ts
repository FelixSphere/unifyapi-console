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

describe('log profit of our own accounts', () => {
  test('is the cost alone, with no margin, whatever was charged', () => {
    const view = logProfitView({
      cost_quota: 500,
      charged_quota: 750,
      profit_quota: -500,
      internal: true,
    })
    assert.ok(view)
    assert.equal(view.internal, true)
    assert.equal(view.profitQuota, -500)
    assert.equal(view.marginPct, null)
    assert.equal(view.chargedQuota, 750)
    assert.equal(view.tone, 'loss')
  })

  test('never reads as a profit, even if the stored figure is one', () => {
    const view = logProfitView({
      cost_quota: 500,
      charged_quota: 750,
      profit_quota: 250,
      internal: true,
    })
    assert.equal(view?.profitQuota, -500)
  })

  test('that cost nothing is zero, not minus zero', () => {
    const view = logProfitView({
      cost_quota: 0,
      charged_quota: 750,
      internal: true,
    })
    assert.ok(Object.is(view?.profitQuota, 0))
    assert.equal(view?.tone, 'zero')
  })

  test("a customer's row is unchanged", () => {
    const view = logProfitView({ cost_quota: 500, charged_quota: 750 })
    assert.equal(view?.internal, false)
    assert.equal(view?.profitQuota, 250)
  })
})
