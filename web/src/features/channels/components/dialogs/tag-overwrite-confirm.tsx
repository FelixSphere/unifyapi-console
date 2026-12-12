/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: a tag holds all of one customer's suppliers, so a tag-wide
// edit writes one value over channels that deliberately differ (supplier
// order, each supplier's models). Before such an edit is sent, say how many
// channels it overwrites and that they all get the same value.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'

import { getTagChannelCount } from '../../api'

export function TagOverwriteConfirm(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  tag: string
  fields: string[]
  isLoading?: boolean
  onConfirm: () => void
}) {
  const { t } = useTranslation()
  const countQuery = useQuery({
    queryKey: ['channel-tag-count', props.tag],
    queryFn: () => getTagChannelCount(props.tag),
    enabled: props.open && props.tag !== '',
    staleTime: 0,
  })
  const count = countQuery.data?.data?.count
  return (
    <ConfirmDialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      destructive
      title={t('Overwrite every channel in this tag?')}
      desc={
        <div className='space-y-2'>
          <p>
            {count === undefined
              ? t('Counting the channels with tag "{{tag}}"…', {
                  tag: props.tag,
                })
              : t(
                  'This writes {{fields}} on all {{count}} channels with tag "{{tag}}".',
                  {
                    fields: props.fields.join(', '),
                    count,
                    tag: props.tag,
                  }
                )}
          </p>
          <p className='font-medium'>
            {t(
              'Every one of them gets the SAME value, replacing its own. Differences between them, such as which supplier serves which models, are lost.'
            )}
          </p>
        </div>
      }
      confirmText={t('Overwrite all')}
      disabled={count === undefined}
      isLoading={props.isLoading}
      handleConfirm={props.onConfirm}
    />
  )
}
