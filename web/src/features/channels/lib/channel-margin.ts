/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: purchase price, selling price and margin per channel, as
// fractions of the official list price. Root only; served by
// GET /api/channel/margins (controller/unifyapi_channel_margin.go).

export type ChannelMarginStatus = 'loss' | 'zero' | 'unregistered' | 'ok'

export type ChannelMarginRow = {
  group: string
  model: string
  cost: number | null
  cost_registered: boolean
  cost_source?: 'model' | 'channel'
  sell: number
  sell_source: 'group_model_discount' | 'group_group_ratio' | 'group_ratio'
  margin: number | null
  margin_pct: number | null
  status: ChannelMarginStatus
  enabled: boolean
  model_disabled: boolean
  priority: number
  /** In the highest priority tier of its group x model: carries the traffic. */
  first_tier: boolean
}

export type ChannelMarginSummary = {
  rows: number
  cost_min: number | null
  cost_max: number | null
  unregistered_rows: number
  sell_min: number | null
  sell_max: number | null
  worst_margin: number | null
  worst_margin_pct: number | null
  loss_rows: number
  zero_rows: number
  disabled_model_rows: number
  status: ChannelMarginStatus | ''
  /** First-tier rows at a loss, at zero margin or with no registered cost. */
  first_tier_problem_rows: number
}

export type ChannelMargin = {
  channel_id: number
  summary: ChannelMarginSummary
  rows: ChannelMarginRow[]
}

export type ChannelMarginMap = Record<string, ChannelMargin>

/** Below half a point of list price a channel makes nothing. */
export const MARGIN_ZERO_BAND = 0.005

export type MarginTone = 'loss' | 'zero' | 'ok'

export function marginTone(margin: number): MarginTone {
  if (margin < 0) return 'loss'
  if (margin < MARGIN_ZERO_BAND) return 'zero'
  return 'ok'
}

export const MARGIN_TONE_CLASS: Record<MarginTone, string> = {
  loss: 'text-red-600 dark:text-red-400 font-medium',
  zero: 'text-amber-600 dark:text-amber-400 font-medium',
  ok: '',
}

/**
 * A fraction of list price, with at least two decimals and no more than it
 * needs: 0.7 -> "0.70", 0.765 -> "0.765", 1 -> "1.00".
 */
export function formatListFraction(value: number): string {
  const fixed = value.toFixed(4).replace(/0+$/, '')
  const [whole, decimals = ''] = fixed.split('.')
  return `${whole}.${decimals.padEnd(2, '0')}`
}

/** The Chinese "折": 0.7 -> "7", 0.85 -> "8.5", 0.765 -> "7.65". */
export function formatZhe(value: number): string {
  return String(Number((value * 10).toFixed(2)))
}

/** A whole percentage: 0.176471 -> "18%". */
export function formatMarginPercent(value: number): string {
  return `${Math.round(value * 100)}%`
}

/** A signed margin: 0.15 -> "+0.15", -0.05 -> "-0.05", 0 -> "0.00". */
export function formatSignedFraction(value: number): string {
  const rounded = Number(value.toFixed(4))
  if (rounded === 0) return formatListFraction(0)
  const text = formatListFraction(Math.abs(rounded))
  return rounded > 0 ? `+${text}` : `-${text}`
}

/** "0.85" when both ends agree, "0.85–1.00" otherwise. */
export function formatFractionRange(min: number, max: number): string {
  const low = formatListFraction(min)
  const high = formatListFraction(max)
  return low === high ? low : `${low}–${high}`
}

export function channelHasMarginProblem(
  margin: ChannelMargin | undefined,
  filter: 'problem' | 'first_tier' = 'problem'
): boolean {
  if (!margin) return false
  if (filter === 'first_tier') return margin.summary.first_tier_problem_rows > 0
  return margin.summary.loss_rows > 0 || margin.summary.zero_rows > 0
}

/**
 * A tag row in Tag Mode stands for several channels (all of one customer's
 * suppliers, for example). It shows their ranges, the worst margin among
 * them, and how many channels have a loss, a zero margin, or a model with no
 * registered cost.
 */
export type TagMarginSummary = {
  channels: number
  cost_min: number | null
  cost_max: number | null
  sell_min: number | null
  sell_max: number | null
  worst_margin: number | null
  worst_margin_pct: number | null
  loss_channels: number
  zero_channels: number
  unregistered_channels: number
  first_tier_problem_channels: number
}

export function aggregateTagMargin(
  margins: Array<ChannelMargin | undefined>
): TagMarginSummary | null {
  const out: TagMarginSummary = {
    channels: 0,
    cost_min: null,
    cost_max: null,
    sell_min: null,
    sell_max: null,
    worst_margin: null,
    worst_margin_pct: null,
    loss_channels: 0,
    zero_channels: 0,
    unregistered_channels: 0,
    first_tier_problem_channels: 0,
  }
  const lower = (a: number | null, b: number | null) =>
    b === null || (a !== null && a <= b) ? a : b
  const higher = (a: number | null, b: number | null) =>
    b === null || (a !== null && a >= b) ? a : b
  for (const margin of margins) {
    if (!margin || margin.summary.rows === 0) continue
    const s = margin.summary
    out.channels++
    out.cost_min = lower(s.cost_min, out.cost_min)
    out.cost_max = higher(s.cost_max, out.cost_max)
    out.sell_min = lower(s.sell_min, out.sell_min)
    out.sell_max = higher(s.sell_max, out.sell_max)
    if (
      s.worst_margin !== null &&
      (out.worst_margin === null || s.worst_margin < out.worst_margin)
    ) {
      out.worst_margin = s.worst_margin
      out.worst_margin_pct = s.worst_margin_pct
    }
    if (s.loss_rows > 0) out.loss_channels++
    if (s.zero_rows > 0) out.zero_channels++
    if (s.unregistered_rows > 0) out.unregistered_channels++
    if (s.first_tier_problem_rows > 0) out.first_tier_problem_channels++
  }
  return out.channels > 0 ? out : null
}
