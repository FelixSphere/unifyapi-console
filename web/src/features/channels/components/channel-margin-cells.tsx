/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: the root-only purchase price, selling price and margin
// columns of the admin channel list, and the per model x group breakdown
// behind them. See lib/channel-margin.ts.
import { useContext, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { cn } from '@/lib/utils'

import {
  formatFractionRange,
  formatListFraction,
  formatMarginPercent,
  formatSignedFraction,
  formatZhe,
  MARGIN_TONE_CLASS,
  marginTone,
  type ChannelMargin,
  type ChannelMarginRow,
} from '../lib/channel-margin'
import type { Channel } from '../types'
import { ChannelMarginContext } from './channel-margin-context'

function useChannelMargin(channelId: number): {
  margin: ChannelMargin | undefined
  isLoading: boolean
} {
  const context = useContext(ChannelMarginContext)
  return {
    margin: context.margins?.[String(channelId)],
    isLoading: context.isLoading,
  }
}

/** "0.70 (30% off)"; the zh locale renders it as 0.70 with its 折. */
function useListFractionLabel(): (value: number) => string {
  const { t } = useTranslation()
  return (value: number) => {
    const ratio = formatListFraction(value)
    if (Math.abs(value - 1) < 1e-9) {
      return t('{{ratio}} (list price)', { ratio })
    }
    if (value > 1) {
      return t('{{ratio}} (above list)', { ratio })
    }
    return t('{{ratio}} ({{off}} off)', {
      ratio,
      off: `${Number(((1 - value) * 100).toFixed(2))}%`,
      zhe: formatZhe(value),
    })
  }
}

function MarginBreakdownTable(props: { margin: ChannelMargin }) {
  const { t } = useTranslation()
  const rows = props.margin.rows
  return (
    <div className='max-h-80 overflow-auto'>
      <table className='w-full text-xs'>
        <thead className='text-muted-foreground'>
          <tr className='text-left'>
            <th className='py-1 pr-2 font-medium'>{t('Model')}</th>
            <th className='py-1 pr-2 font-medium'>{t('Group')}</th>
            <th className='py-1 pr-2 text-right font-medium'>
              {t('Supplier cost')}
            </th>
            <th className='py-1 pr-2 text-right font-medium'>
              {t('Sell price')}
            </th>
            <th className='py-1 text-right font-medium'>{t('Margin')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <MarginBreakdownRow
              key={`${row.model}\u0000${row.group}`}
              row={row}
            />
          ))}
        </tbody>
      </table>
    </div>
  )
}

function MarginBreakdownRow(props: { row: ChannelMarginRow }) {
  const { t } = useTranslation()
  const row = props.row
  const inactive = row.model_disabled
  let marginText: ReactNode = <span className='text-muted-foreground'>—</span>
  if (row.margin !== null) {
    const pct =
      row.margin_pct === null ? '' : ` (${formatMarginPercent(row.margin_pct)})`
    marginText = (
      <span className={MARGIN_TONE_CLASS[marginTone(row.margin)]}>
        {formatSignedFraction(row.margin)}
        {pct}
      </span>
    )
  }
  return (
    <tr className={cn('border-border/60 border-t', inactive && 'opacity-50')}>
      <td className='py-1 pr-2 font-mono break-all'>
        {row.model}
        {inactive && (
          <span className='text-muted-foreground ml-1 font-sans'>
            ({t('Disabled')})
          </span>
        )}
      </td>
      <td className='py-1 pr-2'>{row.group}</td>
      <td className='py-1 pr-2 text-right tabular-nums'>
        {row.cost === null ? (
          <span className='text-muted-foreground'>{t('Not registered')}</span>
        ) : (
          formatListFraction(row.cost)
        )}
      </td>
      <td className='py-1 pr-2 text-right tabular-nums'>
        {formatListFraction(row.sell)}
        {row.sell_source === 'group_model_discount' && (
          <span
            className='text-muted-foreground ml-0.5'
            title={t('Negotiated price for this group and model')}
          >
            *
          </span>
        )}
      </td>
      <td className='py-1 text-right tabular-nums'>{marginText}</td>
    </tr>
  )
}

/**
 * Wraps a cell so hovering or clicking it shows the per model x group rows.
 */
function MarginBreakdownTrigger(props: {
  margin: ChannelMargin
  children: ReactNode
}) {
  const { t } = useTranslation()
  const summary = props.margin.summary
  return (
    <Popover>
      <PopoverTrigger
        openOnHover
        delay={300}
        render={
          <button
            type='button'
            className='hover:bg-muted/60 -mx-1 max-w-full truncate rounded px-1 text-left'
            onClick={(e) => e.stopPropagation()}
          />
        }
      >
        {props.children}
      </PopoverTrigger>
      <PopoverContent
        side='bottom'
        align='start'
        className='w-[34rem] max-w-[90vw]'
      >
        <div className='flex flex-col gap-1'>
          <p className='text-sm font-medium'>
            {t('Supplier cost, sell price and margin per model and group')}
          </p>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Fractions of the official list price. * is a negotiated price. Disabled models are left out of the summary.'
            )}
          </p>
          {summary.loss_rows > 0 && (
            <p className={cn('text-xs', MARGIN_TONE_CLASS.loss)}>
              {t('{{count}} at a loss', { count: summary.loss_rows })}
            </p>
          )}
          {summary.zero_rows > 0 && (
            <p className={cn('text-xs', MARGIN_TONE_CLASS.zero)}>
              {t('{{count}} at zero margin', { count: summary.zero_rows })}
            </p>
          )}
        </div>
        <MarginBreakdownTable margin={props.margin} />
      </PopoverContent>
    </Popover>
  )
}

function MarginPlaceholder(props: { isLoading: boolean }) {
  return (
    <span className='text-muted-foreground text-xs'>
      {props.isLoading ? '…' : '—'}
    </span>
  )
}

export function ChannelCostCell(props: { channel: Channel }) {
  const { t } = useTranslation()
  const label = useListFractionLabel()
  const { margin, isLoading } = useChannelMargin(props.channel.id)
  if (!margin || margin.summary.rows === 0) {
    return <MarginPlaceholder isLoading={isLoading} />
  }
  const summary = margin.summary
  let text: ReactNode
  if (summary.cost_min === null || summary.cost_max === null) {
    text = <span className='text-muted-foreground'>{t('Not registered')}</span>
  } else if (summary.cost_min === summary.cost_max) {
    text = label(summary.cost_min)
  } else {
    text = formatFractionRange(summary.cost_min, summary.cost_max)
  }
  return (
    <MarginBreakdownTrigger margin={margin}>
      <span className='tabular-nums'>{text}</span>
      {summary.unregistered_rows > 0 && summary.cost_min !== null && (
        <span className='text-muted-foreground ml-1 text-xs'>
          {t('{{count}} not registered', { count: summary.unregistered_rows })}
        </span>
      )}
    </MarginBreakdownTrigger>
  )
}

export function ChannelSellCell(props: { channel: Channel }) {
  const label = useListFractionLabel()
  const { margin, isLoading } = useChannelMargin(props.channel.id)
  if (
    !margin ||
    margin.summary.sell_min === null ||
    margin.summary.sell_max === null
  ) {
    return <MarginPlaceholder isLoading={isLoading} />
  }
  const sellMin = margin.summary.sell_min
  const sellMax = margin.summary.sell_max
  const text =
    sellMin === sellMax ? label(sellMin) : formatFractionRange(sellMin, sellMax)
  return (
    <MarginBreakdownTrigger margin={margin}>
      <span className='tabular-nums'>{text}</span>
    </MarginBreakdownTrigger>
  )
}

export function ChannelMarginCell(props: { channel: Channel }) {
  const { t } = useTranslation()
  const { margin, isLoading } = useChannelMargin(props.channel.id)
  if (!margin || margin.summary.rows === 0) {
    return <MarginPlaceholder isLoading={isLoading} />
  }
  const summary = margin.summary
  if (summary.worst_margin === null) {
    return (
      <MarginBreakdownTrigger margin={margin}>
        <span className='text-muted-foreground'>{t('Not registered')}</span>
      </MarginBreakdownTrigger>
    )
  }
  const pct =
    summary.worst_margin_pct === null
      ? ''
      : formatMarginPercent(summary.worst_margin_pct)
  const flagged = summary.loss_rows + summary.zero_rows
  return (
    <MarginBreakdownTrigger margin={margin}>
      <span
        className={cn(
          'tabular-nums',
          MARGIN_TONE_CLASS[marginTone(summary.worst_margin)]
        )}
      >
        {pct
          ? t('{{margin}} ({{percent}})', {
              margin: formatSignedFraction(summary.worst_margin),
              percent: pct,
            })
          : formatSignedFraction(summary.worst_margin)}
      </span>
      {flagged > 0 && summary.rows > 1 && (
        <span className='text-muted-foreground ml-1 text-xs'>
          {t('{{count}} of {{total}}', { count: flagged, total: summary.rows })}
        </span>
      )}
    </MarginBreakdownTrigger>
  )
}
