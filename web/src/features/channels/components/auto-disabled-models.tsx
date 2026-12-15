/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: models automatic disabling took off one channel that serves
// several models, until their expiry (model/unifyapi_channel_model_disable.go).
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { formatTimestampToDate } from '@/lib/format'

import { enableChannelModel } from '../api'
import { channelsQueryKeys } from '../lib/channel-actions'
import type { AutoDisabledModel } from '../types'

type Props = {
  channelId: number
  models: AutoDisabledModel[] | null | undefined
}

function AutoDisabledModelList({ channelId, models }: Props) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const mutation = useMutation({
    mutationFn: (model: string) => enableChannelModel(channelId, model),
    onSuccess: (res) => {
      if (res.success) {
        toast.success(t('Model re-enabled on this channel'))
      } else {
        toast.error(res.message || t('Failed to re-enable the model'))
      }
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.all })
    },
    onError: () => toast.error(t('Failed to re-enable the model')),
  })

  return (
    <ul className='space-y-3'>
      {(models ?? []).map((item) => (
        <li key={item.model} className='space-y-1'>
          <div className='flex items-center justify-between gap-3'>
            <span className='font-mono text-sm break-all'>{item.model}</span>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={mutation.isPending}
              onClick={() => mutation.mutate(item.model)}
            >
              {t('Re-enable')}
            </Button>
          </div>
          <p className='text-muted-foreground text-xs'>
            {t('Routes again at {{time}}', {
              time: formatTimestampToDate(item.expires_at),
            })}
          </p>
          {item.reason && (
            <p className='text-muted-foreground line-clamp-3 text-xs break-all'>
              {t('Reason: {{reason}}', { reason: item.reason })}
            </p>
          )}
        </li>
      ))}
    </ul>
  )
}

/** A warning badge for the channel list; opens the list with re-enable. */
export function AutoDisabledModelsBadge({ channelId, models }: Props) {
  const { t } = useTranslation()
  if (!models?.length) return null
  return (
    <Popover>
      <PopoverTrigger
        render={<button type='button' className='inline-flex items-center' />}
      >
        <StatusBadge
          label={t('{{count}} model(s) disabled', { count: models.length })}
          icon={AlertTriangle}
          variant='warning'
          size='sm'
          copyable={false}
        />
      </PopoverTrigger>
      <PopoverContent className='w-80'>
        <p className='mb-3 text-sm font-medium'>
          {t('Disabled on this channel only')}
        </p>
        <AutoDisabledModelList channelId={channelId} models={models} />
      </PopoverContent>
    </Popover>
  )
}

/** The same list as a warning in the channel editor. */
export function AutoDisabledModelsNotice({ channelId, models }: Props) {
  const { t } = useTranslation()
  if (!models?.length) return null
  return (
    <Alert variant='destructive'>
      <AlertTriangle className='h-4 w-4' />
      <AlertTitle>{t('Disabled on this channel only')}</AlertTitle>
      <AlertDescription className='space-y-3'>
        <p>
          {t(
            'Automatic disabling took these models off this channel after a model-level error. The channel and its other models keep serving.'
          )}
        </p>
        <AutoDisabledModelList channelId={channelId} models={models} />
      </AlertDescription>
    </Alert>
  )
}
