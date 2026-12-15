/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { type TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { CHANNEL_TYPES } from '@/features/channels/constants'
import { cn } from '@/lib/utils'

import type { HealthChannelRow, HealthChannelStatus } from '../api'
import {
  formatCount,
  formatMs,
  formatPercent,
  type HealthSortKey,
} from '../lib/rows'

function statusLabel(status: HealthChannelStatus, t: TFunction): string {
  switch (status) {
    case 'enabled':
      return t('Enabled')
    case 'manually_disabled':
      return t('Manually disabled')
    case 'auto_disabled':
      return t('Auto-disabled')
    case 'deleted':
      return t('Deleted')
    default:
      return t('Unknown')
  }
}

function statusVariant(status: HealthChannelStatus) {
  if (status === 'enabled') return 'secondary' as const
  if (status === 'auto_disabled') return 'destructive' as const
  return 'outline' as const
}

function SortHead(props: {
  label: string
  sortKey: HealthSortKey
  current: HealthSortKey
  onSort: (key: HealthSortKey) => void
  className?: string
}) {
  const active = props.current === props.sortKey
  return (
    <TableHead
      className={props.className}
      aria-sort={active ? 'descending' : 'none'}
    >
      <button
        type='button'
        className={cn(
          'hover:text-foreground underline-offset-4',
          active && 'text-foreground underline'
        )}
        onClick={() => props.onSort(props.sortKey)}
      >
        {props.label}
      </button>
    </TableHead>
  )
}

function errorSummary(row: HealthChannelRow): string {
  const parts: string[] = []
  const e = row.errors
  if (e.upstream_5xx) parts.push(`5xx ${e.upstream_5xx}`)
  if (e.rate_limited_429) parts.push(`429 ${e.rate_limited_429}`)
  if (e.timeout) parts.push(`timeout ${e.timeout}`)
  if (e.auth) parts.push(`401/402 ${e.auth}`)
  if (e.client_4xx) parts.push(`4xx ${e.client_4xx}`)
  if (e.other) parts.push(`other ${e.other}`)
  return parts.join(' · ')
}

export function HealthChannelsTable(props: {
  rows: HealthChannelRow[]
  alertLevels: Map<number, number>
  sortKey: HealthSortKey
  onSort: (key: HealthSortKey) => void
  selectedId: number | null
  onSelect: (channelId: number) => void
}) {
  const { t } = useTranslation()
  const typeName = (type: number) =>
    CHANNEL_TYPES[type as keyof typeof CHANNEL_TYPES] ?? String(type)
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <SortHead
            label={t('Channel')}
            sortKey='name'
            current={props.sortKey}
            onSort={props.onSort}
          />
          <TableHead>{t('Status')}</TableHead>
          <SortHead
            label={t('Attempts')}
            sortKey='requests'
            current={props.sortKey}
            onSort={props.onSort}
            className='text-right'
          />
          <SortHead
            label={t('Success rate')}
            sortKey='success_rate'
            current={props.sortKey}
            onSort={props.onSort}
            className='text-right'
          />
          <TableHead>{t('Errors')}</TableHead>
          <SortHead
            label={t('TTFB p50 / p95 / p99')}
            sortKey='ttfb_p95'
            current={props.sortKey}
            onSort={props.onSort}
            className='text-right'
          />
          <SortHead
            label={t('Total p50 / p95')}
            sortKey='total_p95'
            current={props.sortKey}
            onSort={props.onSort}
            className='text-right'
          />
          <SortHead
            label={t('Tokens/min')}
            sortKey='tokens_per_min'
            current={props.sortKey}
            onSort={props.onSort}
            className='text-right'
          />
          <TableHead>{t('Last success')}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {props.rows.length === 0 ? (
          <TableRow>
            <TableCell colSpan={9} className='text-muted-foreground'>
              {t('No channel matches these filters.')}
            </TableCell>
          </TableRow>
        ) : (
          props.rows.map((row) => {
            const level = props.alertLevels.get(row.id) ?? 0
            return (
              <TableRow
                key={row.id}
                data-state={
                  props.selectedId === row.id ? 'selected' : undefined
                }
                className='cursor-pointer'
                onClick={() => props.onSelect(row.id)}
              >
                <TableCell className='max-w-72'>
                  <div className='flex items-center gap-2'>
                    {level > 0 ? (
                      <span
                        className={cn(
                          'size-2 shrink-0 rounded-full',
                          level === 2 ? 'bg-destructive' : 'bg-warning'
                        )}
                        aria-label={level === 2 ? t('Critical') : t('Warning')}
                      />
                    ) : null}
                    <button
                      type='button'
                      className='truncate text-left font-medium underline-offset-4 hover:underline'
                      onClick={(e) => {
                        e.stopPropagation()
                        props.onSelect(row.id)
                      }}
                    >
                      #{row.id} {row.name}
                    </button>
                  </div>
                  <div className='text-muted-foreground truncate text-xs'>
                    {typeName(row.type)}
                    {row.base_host ? ` · ${row.base_host}` : ''}
                    {` · ${t('Priority')} ${row.priority}`}
                  </div>
                </TableCell>
                <TableCell>
                  <Badge
                    variant={statusVariant(row.status)}
                    title={row.status_reason || undefined}
                  >
                    {statusLabel(row.status, t)}
                  </Badge>
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {formatCount(row.requests)}
                  {row.switched_away > 0 ? (
                    <div className='text-muted-foreground text-xs'>
                      {t('{{count}} retried away', {
                        count: row.switched_away,
                      })}
                    </div>
                  ) : null}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {formatPercent(row.success_rate)}
                </TableCell>
                <TableCell className='text-muted-foreground text-xs'>
                  {errorSummary(row) || '–'}
                </TableCell>
                <TableCell className='text-right text-xs whitespace-nowrap tabular-nums'>
                  {formatMs(row.ttfb_ms.p50)} / {formatMs(row.ttfb_ms.p95)} /{' '}
                  {formatMs(row.ttfb_ms.p99)}
                </TableCell>
                <TableCell className='text-right text-xs whitespace-nowrap tabular-nums'>
                  {formatMs(row.total_ms.p50)} / {formatMs(row.total_ms.p95)}
                </TableCell>
                <TableCell className='text-right tabular-nums'>
                  {formatCount(Math.round(row.tokens_per_min))}
                </TableCell>
                <TableCell className='text-xs whitespace-nowrap'>
                  {row.last_success_ts
                    ? new Date(row.last_success_ts * 1000).toLocaleString()
                    : t('None in window')}
                </TableCell>
              </TableRow>
            )
          })
        )}
      </TableBody>
    </Table>
  )
}
