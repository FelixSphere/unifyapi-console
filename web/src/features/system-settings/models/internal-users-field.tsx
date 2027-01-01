/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: the list of our own accounts (option InternalUserIds), edited
// on the profit screen because that is where its effect is read.
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import { useUpdateOption } from '../hooks/use-update-option'

export function InternalUsersField(props: { value: string }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()
  const [draft, setDraft] = useState(props.value)

  useEffect(() => setDraft(props.value), [props.value])

  const save = async () => {
    const result = await updateOption.mutateAsync({
      key: 'InternalUserIds',
      value: draft.trim(),
    })
    // The report is computed from this list, so the numbers above are stale.
    if (result.success) {
      await queryClient.invalidateQueries({ queryKey: ['reconcile'] })
    }
  }

  return (
    <div className='flex flex-col gap-1.5'>
      <Label htmlFor='internal-user-ids' className='text-xs'>
        {t('Our own account IDs')}
      </Label>
      <div className='flex items-center gap-2'>
        <Input
          id='internal-user-ids'
          className='max-w-xs font-mono text-xs'
          placeholder='1,2,3'
          aria-describedby='internal-user-ids-help'
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
        />
        <Button
          variant='outline'
          size='sm'
          disabled={
            updateOption.isPending || draft.trim() === props.value.trim()
          }
          onClick={save}
        >
          {t('Save')}
        </Button>
      </div>
      <p id='internal-user-ids-help' className='text-muted-foreground text-xs'>
        {t(
          'User IDs, separated by commas. Their usage counts as cost, never as revenue. Billing is not affected.'
        )}
      </p>
    </div>
  )
}
