/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { cn } from '@/lib/utils'

import { getContractSLAOverview, type ContractSLALevel } from '../api'
import { formatCount } from '../lib/rows'

const levelClass: Record<ContractSLALevel, string> = {
  ok: 'text-emerald-600 dark:text-emerald-400',
  warning: 'text-amber-600 dark:text-amber-400',
  critical: 'text-destructive',
}

// UNIFYAPI-FORK: month-to-date availability under the customer contract's
// SLA, per pricing group and model. See controller/unifyapi_sla_contract.go.
export function ContractSLASection() {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['sla-contract', 'overview'],
    queryFn: getContractSLAOverview,
    refetchInterval: 300_000,
  })
  const data = query.data
  const levelLabel: Record<ContractSLALevel, string> = {
    ok: t('OK'),
    warning: t('Warning'),
    critical: t('Critical'),
  }

  return (
    <Card size='sm'>
      <CardHeader>
        <CardTitle>
          {t('Contract SLA, month to date')}
          {data ? ` · ${data.period.month}` : ''}
        </CardTitle>
        <CardDescription>
          {t(
            'Availability per pricing group and model: failed ÷ valid requests per five minutes, a window with fewer than 5 valid requests counts as 0. Below {{warning}}% is a warning; below {{critical}}% the commitment is broken.',
            {
              warning: data?.thresholds.warning_below_percent ?? '99.8',
              critical: data?.thresholds.critical_below_percent ?? '99.5',
            }
          )}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {query.error ? (
          <p className='text-destructive text-sm'>
            {(query.error as Error).message}
          </p>
        ) : null}
        {query.isLoading ? <Skeleton className='h-24 w-full' /> : null}
        {data && data.rows.length === 0 ? (
          <p className='text-muted-foreground text-sm'>
            {t('No contract SLA traffic this month yet.')}
          </p>
        ) : null}
        {data && data.rows.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Group')}</TableHead>
                <TableHead>{t('Model')}</TableHead>
                <TableHead className='text-right'>
                  {t('Valid requests')}
                </TableHead>
                <TableHead className='text-right'>
                  {t('Failed requests')}
                </TableHead>
                <TableHead className='text-right'>
                  {t('Windows with failures')}
                </TableHead>
                <TableHead className='text-right'>
                  {t('Availability to date')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.rows.map((row) => (
                <TableRow key={`${row.group}/${row.model}`}>
                  <TableCell>{row.group}</TableCell>
                  <TableCell className='font-mono text-xs'>
                    {row.model}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatCount(row.valid)}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatCount(row.failed)}
                  </TableCell>
                  <TableCell className='text-right tabular-nums'>
                    {formatCount(row.failure_windows)}
                  </TableCell>
                  <TableCell
                    className={cn(
                      'text-right font-medium tabular-nums',
                      levelClass[row.level]
                    )}
                  >
                    {row.availability_to_date_percent}%{' '}
                    <Badge variant='outline'>{levelLabel[row.level]}</Badge>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        ) : null}
        {data && data.unattributed_platform_refusals_total > 0 ? (
          <p className='text-muted-foreground mt-3 text-sm'>
            {t(
              'Unattributed platform refusals (refused before the key was read, so no customer is counted): {{count}} in {{windows}} five-minute windows.',
              {
                count: data.unattributed_platform_refusals_total,
                windows: data.unattributed_platform_refusals.length,
              }
            )}
          </p>
        ) : null}
      </CardContent>
    </Card>
  )
}
