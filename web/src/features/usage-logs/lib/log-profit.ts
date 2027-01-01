/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: what one request earned or lost, from the figures written to
// other.admin_info.profit at settlement (service/unifyapi_log_profit.go).
// Root only: the server strips them for everyone else.
import {
  MARGIN_ZERO_BAND,
  type MarginTone,
} from '@/features/channels/lib/channel-margin'

import type { LogProfit } from '../types'

export type LogProfitView = {
  costQuota: number
  chargedQuota: number
  profitQuota: number
  /** profit / charged; null when nothing was charged. */
  marginPct: number | null
  tone: MarginTone
  costRatio: number | null
  sellRatio: number | null
  promotional: boolean
  /** Our own account's request: a cost, whatever it was charged. */
  internal: boolean
}

function finite(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

/**
 * Null for a row without the figures -- written before they existed, or on a
 * channel with no registered cost. The cell shows "—" for it, never 0.
 */
export function logProfitView(
  profit: LogProfit | null | undefined
): LogProfitView | null {
  if (!profit) return null
  const costQuota = finite(profit.cost_quota)
  const chargedQuota = finite(profit.charged_quota)
  if (costQuota === null || chargedQuota === null) return null
  const internal = profit.internal === true
  // 0 - cost, not -cost: a request that cost nothing must not read "-0".
  const profitQuota = internal
    ? 0 - costQuota
    : (finite(profit.profit_quota) ?? chargedQuota - costQuota)
  const marginPct =
    !internal && chargedQuota > 0 ? profitQuota / chargedQuota : null

  let tone: MarginTone = 'ok'
  if (profitQuota < 0) tone = 'loss'
  else if (marginPct === null || marginPct < MARGIN_ZERO_BAND) tone = 'zero'

  return {
    costQuota,
    chargedQuota,
    profitQuota,
    marginPct,
    tone,
    costRatio: finite(profit.cost_ratio),
    sellRatio: finite(profit.sell_ratio),
    promotional: profit.promotional === true,
    internal,
  }
}
