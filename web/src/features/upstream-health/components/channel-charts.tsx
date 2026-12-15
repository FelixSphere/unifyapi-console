/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { useQuery } from '@tanstack/react-query'
import { VChart } from '@visactor/react-vchart'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useChartTheme } from '@/lib/use-chart-theme'
import { VCHART_OPTION } from '@/lib/vchart'

import {
  getUpstreamHealthSeries,
  type HealthHours,
  type HealthPoint,
} from '../api'

type Datum = { time: string; kind: string; value: number }

function timeLabel(ts: number, hours: HealthHours) {
  const d = new Date(ts * 1000)
  if (hours > 24) {
    return d.toLocaleString(undefined, {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
    })
  }
  return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
}

function ChartCard(props: {
  title: string
  values: Datum[]
  type: 'bar' | 'line'
}) {
  const { resolvedTheme, themeReady } = useChartTheme()
  const base = {
    data: [{ id: 'data', values: props.values }],
    xField: 'time',
    yField: 'value',
    seriesField: 'kind',
    legends: { visible: true, orient: 'bottom' as const },
    axes: [
      { orient: 'bottom' as const, label: { autoHide: true } },
      { orient: 'left' as const },
    ],
    tooltip: { visible: true },
    theme: resolvedTheme === 'dark' ? 'dark' : 'light',
    background: 'transparent',
  }
  const spec =
    props.type === 'bar'
      ? { ...base, type: 'bar' as const, stack: true }
      : {
          ...base,
          type: 'line' as const,
          line: { style: { lineWidth: 2 } },
          point: { visible: false },
        }
  return (
    <Card size='sm'>
      <CardHeader>
        <CardTitle className='text-sm'>{props.title}</CardTitle>
      </CardHeader>
      <CardContent>
        <div className='h-56'>
          {themeReady ? <VChart spec={spec} option={VCHART_OPTION} /> : null}
        </div>
      </CardContent>
    </Card>
  )
}

function buildChartData(points: HealthPoint[], hours: HealthHours) {
  const traffic: Datum[] = []
  const success: Datum[] = []
  const ttfb: Datum[] = []
  const tokens: Datum[] = []
  for (const p of points) {
    const time = timeLabel(p.ts, hours)
    traffic.push(
      { time, kind: 'success', value: p.successes },
      { time, kind: '5xx', value: p.errors.upstream_5xx },
      { time, kind: '429', value: p.errors.rate_limited_429 },
      { time, kind: 'timeout', value: p.errors.timeout },
      { time, kind: '401/402', value: p.errors.auth },
      { time, kind: '4xx', value: p.errors.client_4xx },
      { time, kind: 'other', value: p.errors.other }
    )
    if (p.success_rate !== null) {
      success.push({ time, kind: 'success %', value: p.success_rate })
    }
    if (p.ttfb_ms.p50 !== null) {
      ttfb.push({ time, kind: 'p50', value: p.ttfb_ms.p50 / 1000 })
    }
    if (p.ttfb_ms.p95 !== null) {
      ttfb.push({ time, kind: 'p95', value: p.ttfb_ms.p95 / 1000 })
    }
    tokens.push({ time, kind: 'tokens/min', value: p.tokens_per_min })
  }
  return { traffic, success, ttfb, tokens }
}

export function HealthChannelCharts(props: {
  channelId: number
  channelName: string
  hours: HealthHours
  onClose: () => void
}) {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['upstream-health', 'series', props.channelId, props.hours],
    queryFn: () => getUpstreamHealthSeries(props.channelId, props.hours),
    refetchInterval: 60_000,
  })
  const data = useMemo(
    () => buildChartData(query.data?.points ?? [], props.hours),
    [query.data, props.hours]
  )
  return (
    <Card>
      <CardHeader>
        <CardTitle>
          #{props.channelId} {props.channelName}
        </CardTitle>
        <CardAction>
          <Button variant='outline' size='sm' onClick={props.onClose}>
            {t('Close')}
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        {query.isLoading ? <Skeleton className='h-56 w-full' /> : null}
        {query.error ? (
          <p className='text-destructive text-sm'>
            {(query.error as Error).message}
          </p>
        ) : null}
        {query.data ? (
          <div className='grid gap-3 lg:grid-cols-2'>
            <ChartCard
              title={t('Attempts by outcome')}
              values={data.traffic}
              type='bar'
            />
            <ChartCard
              title={t('Success rate')}
              values={data.success}
              type='line'
            />
            <ChartCard
              title={t('Time to first byte (s)')}
              values={data.ttfb}
              type='line'
            />
            <ChartCard
              title={t('Tokens per minute')}
              values={data.tokens}
              type='line'
            />
          </div>
        ) : null}
      </CardContent>
    </Card>
  )
}
