/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { useQuery } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect } from '@/components/ui/native-select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'

import { getUpstreamHealthSummary, HEALTH_HOURS, type HealthHours } from './api'
import { HealthChannelCharts } from './components/channel-charts'
import { HealthChannelsTable } from './components/channels-table'
import { ContractSLASection } from './components/contract-sla'
import { HealthAlertsBanner, HealthKpis } from './components/health-overview'
import {
  alertLevelByChannel,
  filterHealthRows,
  sortHealthRows,
  type HealthSortKey,
} from './lib/rows'

export function UpstreamHealth() {
  const { t } = useTranslation()
  const [hours, setHours] = useState<HealthHours>(1)
  const [sortKey, setSortKey] = useState<HealthSortKey>('worst')
  const [model, setModel] = useState('')
  const [supplier, setSupplier] = useState('')
  const [onlyWithTraffic, setOnlyWithTraffic] = useState(true)
  const [selectedId, setSelectedId] = useState<number | null>(null)

  const query = useQuery({
    queryKey: ['upstream-health', 'summary', hours],
    queryFn: () => getUpstreamHealthSummary(hours),
    refetchInterval: 60_000,
  })

  const alertLevels = useMemo(
    () => alertLevelByChannel(query.data?.alerts.alerts ?? []),
    [query.data]
  )
  const rows = useMemo(() => {
    const filtered = filterHealthRows(
      query.data?.channels ?? [],
      { model, supplier, onlyWithTraffic },
      alertLevels
    )
    return sortHealthRows(filtered, sortKey, alertLevels)
  }, [query.data, model, supplier, onlyWithTraffic, sortKey, alertLevels])
  const selected = query.data?.channels.find((c) => c.id === selectedId)
  const hoursLabel: Record<HealthHours, string> = {
    1: t('Last hour'),
    6: t('Last 6 hours'),
    24: t('Last 24 hours'),
    168: t('Last 7 days'),
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        <span className='inline-flex min-w-0 items-center gap-2'>
          <span className='truncate'>{t('Upstream Health')}</span>
          <Badge variant='outline' className='shrink-0'>
            Root
          </Badge>
        </span>
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Traffic, reliability and latency of every upstream channel, from the usage log, updated once a minute. An attempt that failed and was retried counts against the channel that failed it.'
            )}
          </p>

          <div className='flex flex-wrap items-center gap-3'>
            <NativeSelect
              value={String(hours)}
              onChange={(e) => setHours(Number(e.target.value) as HealthHours)}
              className='w-40'
              aria-label={t('Time range')}
            >
              {HEALTH_HOURS.map((h) => (
                <option key={h} value={h}>
                  {hoursLabel[h]}
                </option>
              ))}
            </NativeSelect>
            <Input
              value={model}
              onChange={(e) => setModel(e.target.value)}
              placeholder={t('Filter by model')}
              aria-label={t('Filter by model')}
              className='w-48'
            />
            <Input
              value={supplier}
              onChange={(e) => setSupplier(e.target.value)}
              placeholder={t('Filter by supplier, host or tag')}
              aria-label={t('Filter by supplier, host or tag')}
              className='w-56'
            />
            <div className='flex items-center gap-2'>
              <Switch
                id='upstream-health-traffic-only'
                checked={onlyWithTraffic}
                onCheckedChange={setOnlyWithTraffic}
              />
              <Label htmlFor='upstream-health-traffic-only'>
                {t('Only channels with traffic or alerts')}
              </Label>
            </div>
          </div>

          {query.error ? (
            <p className='text-destructive text-sm'>
              {(query.error as Error).message}
            </p>
          ) : null}
          {query.isLoading ? <Skeleton className='h-40 w-full' /> : null}

          {query.data ? (
            <>
              <HealthKpis summary={query.data} />
              {/* UNIFYAPI-FORK: the contract SLA, month to date. */}
              <ContractSLASection />
              <HealthAlertsBanner
                report={query.data.alerts}
                onSelectChannel={setSelectedId}
              />
              {selectedId !== null ? (
                <HealthChannelCharts
                  channelId={selectedId}
                  channelName={selected?.name ?? ''}
                  hours={hours}
                  onClose={() => setSelectedId(null)}
                />
              ) : null}
              <HealthChannelsTable
                rows={rows}
                alertLevels={alertLevels}
                sortKey={sortKey}
                onSort={setSortKey}
                selectedId={selectedId}
                onSelect={setSelectedId}
              />
            </>
          ) : null}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
