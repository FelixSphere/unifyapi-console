/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { api } from '@/lib/api'

export const HEALTH_HOURS = [1, 6, 24, 168] as const
export type HealthHours = (typeof HEALTH_HOURS)[number]

export type HealthLatency = {
  p50: number | null
  p95: number | null
  p99: number | null
}

export type HealthErrors = {
  upstream_5xx: number
  rate_limited_429: number
  timeout: number
  auth: number
  client_4xx: number
  other: number
}

export type HealthChannelStatus =
  | 'enabled'
  | 'manually_disabled'
  | 'auto_disabled'
  | 'deleted'
  | 'unknown'

export type HealthChannelRow = {
  id: number
  name: string
  type: number
  status: HealthChannelStatus
  status_reason: string
  status_time: number
  priority: number
  tag: string
  base_host: string
  models: string[]
  requests: number
  successes: number
  success_rate: number | null
  error_rate: number | null
  errors: HealthErrors
  switched_away: number
  prompt_tokens: number
  completion_tokens: number
  tokens_per_min: number
  ttfb_ms: HealthLatency
  total_ms: HealthLatency
  last_success_ts: number
}

export type HealthAlert = {
  id: string
  rule: 'error_rate' | 'slow_ttfb' | 'no_success' | 'auto_disabled'
  severity: 'critical' | 'warning'
  channel_id: number
  channel_name: string
  value: number | null
  threshold: number | null
  window_minutes: number
  requests: number
  message: string
}

export type HealthAggregator = {
  running: boolean
  last_run_at: number
  last_log_id: number
  data_through: number
  last_error: string
  skipped_busy_cpu: number
}

export type HealthAlertsReport = {
  generated_at: number
  aggregator: HealthAggregator
  rules_error: string
  alerts: HealthAlert[]
}

export type HealthSummary = {
  hours: number
  generated_at: number
  totals: {
    requests: number
    requests_per_min: number
    success_rate: number | null
    error_rate: number | null
    tokens_per_min: number
    ttfb_ms: HealthLatency
    total_ms: HealthLatency
  }
  channels: HealthChannelRow[]
  alerts: HealthAlertsReport
}

export type HealthPoint = {
  ts: number
  requests: number
  successes: number
  errors: HealthErrors
  switched_away: number
  success_rate: number | null
  tokens_per_min: number
  ttfb_ms: HealthLatency
  total_ms: HealthLatency
}

export type HealthSeries = {
  channel_id: number
  hours: number
  step_seconds: number
  points: HealthPoint[]
}

type Envelope<T> = { success: boolean; message: string; data: T }

export async function getUpstreamHealthSummary(
  hours: HealthHours
): Promise<HealthSummary> {
  const res = await api.get<Envelope<HealthSummary>>(
    `/api/upstream-health/summary?hours=${hours}`
  )
  if (!res.data.success) {
    throw new Error(res.data.message || 'failed to load upstream health')
  }
  return res.data.data
}

export async function getUpstreamHealthSeries(
  channelId: number,
  hours: HealthHours
): Promise<HealthSeries> {
  const res = await api.get<Envelope<HealthSeries>>(
    `/api/upstream-health/series?channel_id=${channelId}&hours=${hours}`
  )
  if (!res.data.success) {
    throw new Error(res.data.message || 'failed to load the channel series')
  }
  return res.data.data
}

// UNIFYAPI-FORK: the contract SLA, month to date, per group x model.
export type ContractSLALevel = 'ok' | 'warning' | 'critical'

export type ContractSLARow = {
  group: string
  model: string
  valid: number
  failed: number
  windows_with_min_valid: number
  failure_windows: number
  availability_to_date_percent: string
  level: ContractSLALevel
}

export type ContractSLAOverview = {
  period: {
    month: string
    utc_offset_minutes: number
    windows_total: number
    windows_elapsed: number
    complete: boolean
  }
  thresholds: {
    warning_below_percent: string
    critical_below_percent: string
    window_error_rate_above_percent: string
  }
  rows: ContractSLARow[]
  unattributed_platform_refusals: {
    start: string
    start_ts: number
    refusals: number
    reasons: Record<string, number>
  }[]
  unattributed_platform_refusals_total: number
  aggregator: HealthAggregator
}

export async function getContractSLAOverview(): Promise<ContractSLAOverview> {
  const res = await api.get<Envelope<ContractSLAOverview>>(
    '/api/sla/contract/overview'
  )
  if (!res.data.success) {
    throw new Error(res.data.message || 'failed to load the contract SLA')
  }
  return res.data.data
}
