/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: the root-only Profit column of the admin usage log. Hovering
// shows the supplier cost, the charge and the margin behind it.
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  formatListFraction,
  formatMarginPercent,
  MARGIN_TONE_CLASS,
} from '@/features/channels/lib/channel-margin'
import { formatLogQuota } from '@/lib/format'
import { cn } from '@/lib/utils'

import { logProfitView } from '../lib/log-profit'
import type { LogProfit } from '../types'

function signedQuota(quota: number): string {
  return quota > 0 ? `+${formatLogQuota(quota)}` : formatLogQuota(quota)
}

export function LogProfitCell(props: { profit: LogProfit | undefined }) {
  const { t } = useTranslation()
  const view = logProfitView(props.profit)
  if (!view) {
    return <span className='text-muted-foreground text-xs'>—</span>
  }

  const ofList = (ratio: number | null) =>
    ratio === null
      ? ''
      : ` (${t('{{ratio}} of list', { ratio: formatListFraction(ratio) })})`

  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              className={cn(
                'cursor-help font-mono text-xs tabular-nums',
                MARGIN_TONE_CLASS[view.tone]
              )}
            />
          }
        >
          {signedQuota(view.profitQuota)}
        </TooltipTrigger>
        <TooltipContent>
          <div className='flex flex-col gap-0.5 text-xs tabular-nums'>
            <span>
              {t('Supplier cost')}: {formatLogQuota(view.costQuota)}
              {ofList(view.costRatio)}
            </span>
            <span>
              {t('Charged')}: {formatLogQuota(view.chargedQuota)}
              {ofList(view.sellRatio)}
            </span>
            <span>
              {t('Margin')}:{' '}
              {view.marginPct === null
                ? '—'
                : formatMarginPercent(view.marginPct)}
            </span>
            {view.internal && (
              <span>{t('Our own use: counted as cost only')}</span>
            )}
            {view.promotional && (
              <span>{t('Paid with promotional credit: no cash charged')}</span>
            )}
          </div>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}
