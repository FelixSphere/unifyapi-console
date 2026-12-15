/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { CircleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'

import type { HealthAlertsReport, HealthSummary } from '../api'
import { formatCount, formatMs, formatPercent } from '../lib/rows'

type KpiProps = {
  label: string
  value: string
  hint: string
}

function Kpi(props: KpiProps) {
  return (
    <Card size='sm'>
      <CardHeader>
        <CardDescription>{props.label}</CardDescription>
        <CardTitle className='text-2xl tabular-nums'>{props.value}</CardTitle>
      </CardHeader>
      <CardContent className='text-muted-foreground text-xs'>
        {props.hint}
      </CardContent>
    </Card>
  )
}

export function HealthKpis(props: { summary: HealthSummary }) {
  const { t } = useTranslation()
  const totals = props.summary.totals
  const firing = props.summary.alerts.alerts.length
  return (
    <div className='grid grid-cols-2 gap-3 lg:grid-cols-4'>
      <Kpi
        label={t('Attempts per minute')}
        value={formatCount(Math.round(totals.requests_per_min * 10) / 10)}
        hint={t('{{count}} attempts in the window', {
          count: totals.requests,
        })}
      />
      <Kpi
        label={t('Success rate')}
        value={formatPercent(totals.success_rate)}
        hint={t('Upstream failures: {{rate}}', {
          rate: formatPercent(totals.error_rate),
        })}
      />
      <Kpi
        label={t('p95 time to first byte')}
        value={formatMs(totals.ttfb_ms.p95)}
        hint={t('p50 {{p50}} · p99 {{p99}}', {
          p50: formatMs(totals.ttfb_ms.p50),
          p99: formatMs(totals.ttfb_ms.p99),
        })}
      />
      <Kpi
        label={t('Firing alerts')}
        value={String(firing)}
        hint={t('{{count}} tokens per minute', {
          count: Math.round(totals.tokens_per_min),
        })}
      />
    </div>
  )
}

// The aggregator is the only thing filling these numbers; if it has stopped
// the page would show a calm, stale picture, so say so.
const STALE_AFTER_SECONDS = 5 * 60

export function HealthAlertsBanner(props: {
  report: HealthAlertsReport
  onSelectChannel: (channelId: number) => void
}) {
  const { t } = useTranslation()
  const aggregator = props.report.aggregator
  const stale =
    !aggregator.running ||
    props.report.generated_at - aggregator.last_run_at > STALE_AFTER_SECONDS
  return (
    <div className='space-y-2'>
      {stale ? (
        <Alert variant='destructive'>
          <CircleAlert aria-hidden='true' />
          <AlertTitle>{t('Health data is not being updated')}</AlertTitle>
          <AlertDescription>
            {aggregator.last_error ||
              t(
                'The aggregator has not run in the last five minutes on this node.'
              )}
          </AlertDescription>
        </Alert>
      ) : null}
      {props.report.rules_error ? (
        <Alert variant='destructive'>
          <CircleAlert aria-hidden='true' />
          <AlertTitle>
            {t('Alert rules are invalid; defaults are in use')}
          </AlertTitle>
          <AlertDescription>{props.report.rules_error}</AlertDescription>
        </Alert>
      ) : null}
      {props.report.alerts.length > 0 ? (
        <Alert variant='destructive'>
          <CircleAlert aria-hidden='true' />
          <AlertTitle>
            {t('{{count}} alerts firing', {
              count: props.report.alerts.length,
            })}
          </AlertTitle>
          <AlertDescription>
            <ul className='mt-1 space-y-1'>
              {props.report.alerts.map((alert) => (
                <li key={alert.id} className='flex items-start gap-2'>
                  <Badge
                    variant={
                      alert.severity === 'critical' ? 'destructive' : 'warning'
                    }
                    className='shrink-0'
                  >
                    {alert.severity === 'critical'
                      ? t('Critical')
                      : t('Warning')}
                  </Badge>
                  <button
                    type='button'
                    className='text-left underline-offset-4 hover:underline'
                    onClick={() => props.onSelectChannel(alert.channel_id)}
                  >
                    {alert.message}
                  </button>
                </li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      ) : null}
    </div>
  )
}
