/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: our own accounts on the profit screen: a cost beside the
// customers' margin, never part of it.
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createInstance } from 'i18next'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider, initReactI18next } from 'react-i18next'

import type { ReconcileLine, ReconcileResponse } from '../../types'
import {
  OWN_USE_LABEL,
  PERIOD_PRESETS,
  deriveMargin,
  hasOwnUse,
  isOwnUseOnly,
  netMargin,
  resolvePeriod,
} from '../profit-logic'
import { ProfitSection } from '../profit-section'

function line(over: Partial<ReconcileLine> = {}): ReconcileLine {
  return {
    key: 'gpt-4o',
    label: 'gpt-4o',
    requests: 10,
    prompt_tokens: 1_000_000,
    cached_tokens: 0,
    completion_tokens: 100_000,
    revenue_usd: 10,
    cost_usd: 4,
    margin_usd: 6,
    margin_pct: 60,
    unpriced_requests: 0,
    internal_requests: 0,
    internal_cost_usd: 0,
    net_margin_usd: 6,
    ...over,
  }
}

const withOwnUse = {
  internal_requests: 3,
  internal_cost_usd: 8,
  net_margin_usd: -2,
}
const ownUseOnly = line({
  key: 'internal',
  label: OWN_USE_LABEL,
  requests: 0,
  prompt_tokens: 0,
  completion_tokens: 0,
  revenue_usd: 0,
  cost_usd: 0,
  margin_usd: 0,
  margin_pct: 0,
  internal_requests: 3,
  internal_cost_usd: 8,
  net_margin_usd: -8,
})

const i18n = createInstance()
await i18n
  .use(initReactI18next)
  .init({ lng: 'en', resources: { en: { translation: {} } } })

function render(lines: ReconcileLine[], total: ReconcileLine): string {
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  })
  const period = resolvePeriod(PERIOD_PRESETS[1], new Date())
  const response: ReconcileResponse = {
    success: true,
    data: { group_by: 'model', lines, total },
    cost_basis: {
      description: '',
      snapshot_date: '',
      channel_cost_ratios: { '1': 0.8 },
      unconfigured_channel: '',
    },
  }
  client.setQueryData(
    ['reconcile', period.start, period.end, 'model'],
    response
  )
  return renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <ProfitSection internalUserIds='7, 42' />
      </QueryClientProvider>
    </I18nextProvider>
  )
}

describe('own use in the margin derivation', () => {
  test('is listed after the margin, which it does not change', () => {
    const steps = deriveMargin(line(withOwnUse))
    assert.deepEqual(
      steps.map((step) => [step.labelKey, step.amountUSD]),
      [
        ['Billed to customers (from the ledger)', 10],
        ['Upstream cost (modelled)', -4],
        ['Margin', 6],
        ['Our own use (cost)', -8],
        ['Net after own use', -2],
      ]
    )
  })

  test('adds nothing to a line our accounts never used', () => {
    assert.equal(deriveMargin(line()).length, 3)
    assert.equal(hasOwnUse(line()), false)
  })

  test('says when its own cost is incomplete', () => {
    const steps = deriveMargin(
      line({
        ...withOwnUse,
        internal_unpriced_requests: 2,
        internal_unpriced_models: ['unknown-model'],
      })
    )
    assert.deepEqual(steps.at(-1)?.noteParams, {
      count: 2,
      models: 'unknown-model',
    })
  })

  test('a line from a server without the fields has no own use', () => {
    const old = line({
      internal_requests: undefined,
      internal_cost_usd: undefined,
      net_margin_usd: undefined,
    })
    assert.equal(hasOwnUse(old), false)
    assert.equal(isOwnUseOnly(old), false)
    assert.equal(netMargin(old), 6)
  })
})

describe('profit headline', () => {
  test('keeps three tiles while there is no own use', () => {
    const html = render([line()], line())
    assert.ok(html.includes('Billed to customers'))
    assert.ok(!html.includes('Upstream cost (customers)'))
    assert.ok(!html.includes('Our own use (cost)'))
    assert.ok(!html.includes('Net after own use'))
  })

  test('shows own use and what is left after it', () => {
    const html = render([line(withOwnUse), ownUseOnly], line(withOwnUse))
    for (const text of [
      'Upstream cost (customers)',
      'Our own use (cost)',
      'Net after own use',
      '-$2.00',
      '60.0%',
      'own use $8.00',
      'Internal (own use)',
    ]) {
      assert.ok(html.includes(text), `missing ${text}`)
    }
    assert.ok(!html.includes('losing money'), 'own use is not a loss')
  })

  test('shows the configured account ids', () => {
    assert.ok(render([line()], line()).includes('value="7, 42"'))
  })
})

describe('own use translations', () => {
  const KEYS = [
    'Upstream cost (customers)',
    'Our own use (cost)',
    'Net after own use',
    'own use {{cost}}',
    'Internal (own use)',
    'Own use not costable',
    'Our own account IDs',
    'User IDs, separated by commas. Their usage counts as cost, never as revenue. Billing is not affected.',
    'Our own use: counted as cost only',
  ]
  for (const locale of ['zh', 'zh-TW', 'fr', 'ja', 'ru', 'vi']) {
    test(`${locale} translates every own-use string`, () => {
      const file = join(
        import.meta.dir,
        `../../../../i18n/locales/${locale}.json`
      )
      const strings = JSON.parse(readFileSync(file, 'utf8')).translation
      for (const key of KEYS) {
        assert.ok(strings[key], `${key} is missing`)
        assert.notEqual(strings[key], key, `${key} is still English`)
      }
    })
  }
})
