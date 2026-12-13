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

import type { TagRow } from '../lib'
import {
  formatFractionRange,
  formatListFraction,
  formatMarginPercent,
  formatSignedFraction,
  formatZhe,
  MARGIN_TONE_CLASS,
  marginTone,
  aggregateTagMargin,
  type ChannelMargin,
  type TagMarginSummary,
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
      <td className='py-1 pr-2'>
        {row.group}
        {!inactive && row.enabled && (
          <span
            className={cn(
              'ml-1 rounded px-1 text-[10px]',
              row.first_tier
                ? 'bg-primary/10 text-primary'
                : 'text-muted-foreground'
            )}
            title={
              row.first_tier
                ? t(
                    'Highest priority for this group and model: carries the traffic'
                  )
                : t('Tried only after the primary route fails')
            }
          >
            {row.first_tier ? t('Primary') : t('Fallback')}
          </span>
        )}
      </td>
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
// The formatted value may wrap onto a second line rather than be cut off.
function MarginPopover(props: { children: ReactNode; content: ReactNode }) {
  return (
    <Popover>
      <PopoverTrigger
        openOnHover
        delay={300}
        render={
          <button
            type='button'
            className='hover:bg-muted/60 -mx-1 min-w-[7rem] rounded px-1 text-left leading-snug whitespace-normal'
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
        {props.content}
      </PopoverContent>
    </Popover>
  )
}

function MarginBreakdownTrigger(props: {
  margin: ChannelMargin
  children: ReactNode
}) {
  const { t } = useTranslation()
  const summary = props.margin.summary
  return (
    <MarginPopover
      content={
        <>
          <div className='flex flex-col gap-1'>
            <p className='text-sm font-medium'>
              {t('Supplier cost, sell price and margin per model and group')}
            </p>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Fractions of the official list price. * is a negotiated price. Disabled models are left out of the summary.'
              )}
            </p>
            {summary.first_tier_problem_rows > 0 && (
              <p className={cn('text-xs', MARGIN_TONE_CLASS.loss)}>
                {t('{{count}} on the primary route', {
                  count: summary.first_tier_problem_rows,
                })}
              </p>
            )}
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
        </>
      }
    >
      {props.children}
    </MarginPopover>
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
        <span className='text-muted-foreground ml-1 inline-block text-xs'>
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
        <span className='text-muted-foreground ml-1 inline-block text-xs'>
          {t('{{count}} of {{total}}', { count: flagged, total: summary.rows })}
        </span>
      )}
      {summary.first_tier_problem_rows > 0 && (
        <span
          className={cn('block text-xs', MARGIN_TONE_CLASS.loss)}
          title={t(
            'Highest priority for this group and model: carries the traffic'
          )}
        >
          {t('{{count}} on the primary route', {
            count: summary.first_tier_problem_rows,
          })}
        </span>
      )}
    </MarginBreakdownTrigger>
  )
}

// UNIFYAPI-FORK: Tag Mode. A tag row stands for all its channels; it shows
// their ranges, the worst margin and how many channels are flagged, with the
// per-channel figures behind it.

function useTagMargins(channel: Channel): {
  children: Channel[]
  margins: Array<ChannelMargin | undefined>
  summary: TagMarginSummary | null
  isLoading: boolean
} {
  const context = useContext(ChannelMarginContext)
  const children = (channel as TagRow).children ?? []
  const margins = children.map((child) => context.margins?.[String(child.id)])
  return {
    children,
    margins,
    summary: aggregateTagMargin(margins),
    isLoading: context.isLoading,
  }
}

function formatSummaryMargin(
  t: (key: string, options?: Record<string, unknown>) => string,
  margin: number,
  pct: number | null
): string {
  if (pct === null) return formatSignedFraction(margin)
  return t('{{margin}} ({{percent}})', {
    margin: formatSignedFraction(margin),
    percent: formatMarginPercent(pct),
  })
}

function TagMarginTable(props: {
  channels: Channel[]
  margins: Array<ChannelMargin | undefined>
}) {
  const { t } = useTranslation()
  return (
    <div className='max-h-80 overflow-auto'>
      <table className='w-full text-xs'>
        <thead className='text-muted-foreground'>
          <tr className='text-left'>
            <th className='py-1 pr-2 font-medium'>{t('Channel')}</th>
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
          {props.channels.map((channel, index) => {
            const s = props.margins[index]?.summary
            let cost: ReactNode = t('Not registered')
            if (s && s.cost_min !== null && s.cost_max !== null) {
              cost = formatFractionRange(s.cost_min, s.cost_max)
            }
            let sell: ReactNode = '—'
            if (s && s.sell_min !== null && s.sell_max !== null) {
              sell = formatFractionRange(s.sell_min, s.sell_max)
            }
            let margin: ReactNode = (
              <span className='text-muted-foreground'>—</span>
            )
            if (s && s.worst_margin !== null) {
              margin = (
                <span className={MARGIN_TONE_CLASS[marginTone(s.worst_margin)]}>
                  {formatSummaryMargin(t, s.worst_margin, s.worst_margin_pct)}
                </span>
              )
            }
            return (
              <tr key={channel.id} className='border-border/60 border-t'>
                <td className='py-1 pr-2'>
                  <span className='text-muted-foreground mr-1'>
                    #{channel.id}
                  </span>
                  {channel.name}
                </td>
                <td className='py-1 pr-2 text-right tabular-nums'>{cost}</td>
                <td className='py-1 pr-2 text-right tabular-nums'>{sell}</td>
                <td className='py-1 text-right tabular-nums'>{margin}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function TagMarginPopover(props: { channel: Channel; children: ReactNode }) {
  const { t } = useTranslation()
  const tag = useTagMargins(props.channel)
  return (
    <MarginPopover
      content={
        <>
          <div className='flex flex-col gap-1'>
            <p className='text-sm font-medium'>
              {t('Supplier cost, sell price and worst margin per channel')}
            </p>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Fractions of the official list price. Open a channel row for its models and groups.'
              )}
            </p>
          </div>
          <TagMarginTable channels={tag.children} margins={tag.margins} />
        </>
      }
    >
      {props.children}
    </MarginPopover>
  )
}

export function TagCostCell(props: { channel: Channel }) {
  const { t } = useTranslation()
  const { summary, isLoading } = useTagMargins(props.channel)
  if (!summary) return <MarginPlaceholder isLoading={isLoading} />
  let text: ReactNode = (
    <span className='text-muted-foreground'>{t('Not registered')}</span>
  )
  if (summary.cost_min !== null && summary.cost_max !== null) {
    text = formatFractionRange(summary.cost_min, summary.cost_max)
  }
  return (
    <TagMarginPopover channel={props.channel}>
      <span className='tabular-nums'>{text}</span>
    </TagMarginPopover>
  )
}

export function TagSellCell(props: { channel: Channel }) {
  const { summary, isLoading } = useTagMargins(props.channel)
  if (!summary || summary.sell_min === null || summary.sell_max === null) {
    return <MarginPlaceholder isLoading={isLoading} />
  }
  return (
    <TagMarginPopover channel={props.channel}>
      <span className='tabular-nums'>
        {formatFractionRange(summary.sell_min, summary.sell_max)}
      </span>
    </TagMarginPopover>
  )
}

export function TagMarginCell(props: { channel: Channel }) {
  const { t } = useTranslation()
  const { summary, isLoading } = useTagMargins(props.channel)
  if (!summary) return <MarginPlaceholder isLoading={isLoading} />
  const counts: ReactNode[] = []
  if (summary.first_tier_problem_channels > 0) {
    counts.push(
      <span key='first-tier' className={MARGIN_TONE_CLASS.loss}>
        {t('{{count}} on the primary route', {
          count: summary.first_tier_problem_channels,
        })}
      </span>
    )
  }
  if (summary.loss_channels > 0) {
    counts.push(
      <span key='loss'>
        {t('{{count}} at a loss', { count: summary.loss_channels })}
      </span>
    )
  }
  if (summary.zero_channels > 0) {
    counts.push(
      <span key='zero' className={MARGIN_TONE_CLASS.zero}>
        {t('{{count}} zero', { count: summary.zero_channels })}
      </span>
    )
  }
  if (summary.unregistered_channels > 0) {
    counts.push(
      <span key='unregistered'>
        {t('{{count}} not registered', {
          count: summary.unregistered_channels,
        })}
      </span>
    )
  }
  return (
    <TagMarginPopover channel={props.channel}>
      {summary.worst_margin === null ? (
        <span className='text-muted-foreground'>{t('Not registered')}</span>
      ) : (
        <span
          className={cn(
            'tabular-nums',
            MARGIN_TONE_CLASS[marginTone(summary.worst_margin)]
          )}
        >
          {formatSummaryMargin(
            t,
            summary.worst_margin,
            summary.worst_margin_pct
          )}
        </span>
      )}
      {counts.length > 0 && (
        <span className='text-muted-foreground block text-xs'>
          {counts.flatMap((node, index) =>
            index === 0 ? [node] : [' · ', node]
          )}
        </span>
      )}
    </TagMarginPopover>
  )
}
