/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import type { HealthAlert, HealthChannelRow } from '../api'

export type HealthSortKey =
  | 'worst'
  | 'requests'
  | 'success_rate'
  | 'ttfb_p95'
  | 'total_p95'
  | 'tokens_per_min'
  | 'name'

export type HealthFilters = {
  model: string
  supplier: string
  onlyWithTraffic: boolean
}

// Alert severity of each channel: 2 critical, 1 warning, absent none.
export function alertLevelByChannel(
  alerts: HealthAlert[]
): Map<number, number> {
  const levels = new Map<number, number>()
  for (const alert of alerts) {
    const level = alert.severity === 'critical' ? 2 : 1
    levels.set(
      alert.channel_id,
      Math.max(levels.get(alert.channel_id) ?? 0, level)
    )
  }
  return levels
}

export function filterHealthRows(
  rows: HealthChannelRow[],
  filters: HealthFilters,
  alertLevels: Map<number, number>
): HealthChannelRow[] {
  const model = filters.model.trim().toLowerCase()
  const supplier = filters.supplier.trim().toLowerCase()
  return rows.filter((row) => {
    // A channel with a firing alert stays visible even with no traffic: an
    // auto-disabled channel gets none, and that is the point.
    if (
      filters.onlyWithTraffic &&
      row.requests === 0 &&
      !alertLevels.has(row.id)
    ) {
      return false
    }
    if (model && !row.models.some((m) => m.toLowerCase().includes(model))) {
      return false
    }
    if (supplier) {
      const haystack = `${row.name} ${row.base_host} ${row.tag}`.toLowerCase()
      if (!haystack.includes(supplier)) return false
    }
    return true
  })
}

function nullsLast(a: number | null, b: number | null, desc: boolean) {
  if (a === null && b === null) return 0
  if (a === null) return 1
  if (b === null) return -1
  return desc ? b - a : a - b
}

// sortHealthRows orders a copy. "worst" puts channels with firing alerts
// first (critical before warning), then the highest failure rate, then the
// busiest, so the row that needs attention is at the top.
export function sortHealthRows(
  rows: HealthChannelRow[],
  key: HealthSortKey,
  alertLevels: Map<number, number>
): HealthChannelRow[] {
  const sorted = [...rows]
  sorted.sort((a, b) => {
    switch (key) {
      case 'requests':
        return b.requests - a.requests
      case 'success_rate':
        return nullsLast(a.success_rate, b.success_rate, false)
      case 'ttfb_p95':
        return nullsLast(a.ttfb_ms.p95, b.ttfb_ms.p95, true)
      case 'total_p95':
        return nullsLast(a.total_ms.p95, b.total_ms.p95, true)
      case 'tokens_per_min':
        return b.tokens_per_min - a.tokens_per_min
      case 'name':
        return a.name.localeCompare(b.name)
      default: {
        const level =
          (alertLevels.get(b.id) ?? 0) - (alertLevels.get(a.id) ?? 0)
        if (level !== 0) return level
        const rate = nullsLast(a.error_rate, b.error_rate, true)
        if (rate !== 0) return rate
        return b.requests - a.requests
      }
    }
  })
  return sorted
}

export function formatMs(ms: number | null): string {
  if (ms === null) return '–'
  if (ms < 1000) return `${Math.round(ms)} ms`
  return `${(ms / 1000).toFixed(ms < 10000 ? 2 : 1)} s`
}

export function formatPercent(value: number | null): string {
  if (value === null) return '–'
  return `${value.toFixed(value === 100 || value === 0 ? 0 : 1)}%`
}

export function formatCount(value: number): string {
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}M`
  if (value >= 10_000) return `${(value / 1000).toFixed(1)}k`
  return value.toLocaleString()
}
