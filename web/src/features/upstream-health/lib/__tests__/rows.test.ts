/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import type { HealthAlert, HealthChannelRow } from '../../api'
import { alertLevelByChannel, filterHealthRows, sortHealthRows } from '../rows'

function row(
  id: number,
  overrides: Partial<HealthChannelRow> = {}
): HealthChannelRow {
  return {
    id,
    name: `channel-${id}`,
    type: 1,
    status: 'enabled',
    status_reason: '',
    status_time: 0,
    priority: 0,
    tag: '',
    base_host: '',
    models: [],
    requests: 0,
    successes: 0,
    success_rate: null,
    error_rate: null,
    errors: {
      upstream_5xx: 0,
      rate_limited_429: 0,
      timeout: 0,
      auth: 0,
      client_4xx: 0,
      other: 0,
    },
    switched_away: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    tokens_per_min: 0,
    ttfb_ms: { p50: null, p95: null, p99: null },
    total_ms: { p50: null, p95: null, p99: null },
    last_success_ts: 0,
    ...overrides,
  }
}

function alert(channelId: number, severity: HealthAlert['severity']) {
  return {
    id: `x:${channelId}`,
    rule: 'error_rate',
    severity,
    channel_id: channelId,
    channel_name: '',
    value: null,
    threshold: null,
    window_minutes: 5,
    requests: 0,
    message: '',
  } satisfies HealthAlert
}

describe('sortHealthRows worst first', () => {
  test('a channel with a critical alert outranks a higher error rate without one', () => {
    const rows = [
      row(1, { requests: 100, error_rate: 50 }),
      row(2, { requests: 5, error_rate: 0 }),
      row(3, { requests: 10, error_rate: 10 }),
    ]
    const levels = alertLevelByChannel([
      alert(3, 'warning'),
      alert(2, 'critical'),
    ])
    assert.deepEqual(
      sortHealthRows(rows, 'worst', levels).map((r) => r.id),
      [2, 3, 1]
    )
  })

  test('without alerts, higher error rate first and channels with no traffic last', () => {
    const rows = [
      row(1, { requests: 0, error_rate: null }),
      row(2, { requests: 50, error_rate: 2 }),
      row(3, { requests: 10, error_rate: 30 }),
    ]
    assert.deepEqual(
      sortHealthRows(rows, 'worst', new Map()).map((r) => r.id),
      [3, 2, 1]
    )
  })
})

describe('filterHealthRows', () => {
  test('hiding idle channels keeps an idle channel that has an alert', () => {
    const rows = [row(1), row(2, { requests: 3 }), row(3)]
    const kept = filterHealthRows(
      rows,
      { model: '', supplier: '', onlyWithTraffic: true },
      alertLevelByChannel([alert(3, 'critical')])
    )
    assert.deepEqual(
      kept.map((r) => r.id),
      [2, 3]
    )
  })

  test('model and supplier filters match case-insensitively', () => {
    const rows = [
      row(1, { models: ['claude-opus-4'], base_host: 'api.flatkey.ai' }),
      row(2, { models: ['gpt-5'], base_host: 'openrouter.ai' }),
    ]
    const filters = {
      model: 'OPUS',
      supplier: 'flatkey',
      onlyWithTraffic: false,
    }
    assert.deepEqual(
      filterHealthRows(rows, filters, new Map()).map((r) => r.id),
      [1]
    )
  })
})
