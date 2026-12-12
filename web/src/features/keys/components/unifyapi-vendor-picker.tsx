/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
// UNIFYAPI-FORK: the vendor picker that replaced the group picker when keys
// became vendor-scoped. Each choice shows the customer's own discount for that
// vendor and the models the key will be able to call.
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

import {
  ALL_MODELS_VENDOR,
  formatVendorDiscount,
  tokenVendorName,
} from '../lib/unifyapi-vendors'
import type { TokenVendorOffer } from '../types'

const MODELS_SHOWN = 6

type VendorPickerProps = {
  vendors: TokenVendorOffer[]
  allModelsAllowed: boolean
  value: string
  onValueChange: (vendor: string) => void
}

function VendorChoice(props: {
  selected: boolean
  onSelect: () => void
  title: string
  badge?: string
  detail: string
}) {
  return (
    <button
      type='button'
      role='radio'
      aria-checked={props.selected}
      onClick={props.onSelect}
      className={cn(
        'hover:bg-muted/40 flex w-full flex-col gap-1 rounded-md border px-3 py-2 text-left transition-colors',
        props.selected
          ? 'border-primary ring-primary/30 ring-2'
          : 'border-border'
      )}
    >
      <span className='flex flex-wrap items-center gap-2'>
        <span className='text-sm font-medium'>{props.title}</span>
        {props.badge && (
          <Badge variant='secondary' className='tabular-nums'>
            {props.badge}
          </Badge>
        )}
      </span>
      <span className='text-muted-foreground text-xs break-words'>
        {props.detail}
      </span>
    </button>
  )
}

export function VendorPicker(props: VendorPickerProps) {
  const { t } = useTranslation()

  if (props.vendors.length === 0 && !props.allModelsAllowed) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('No model vendor is available to your account yet.')}
      </p>
    )
  }

  return (
    <div role='radiogroup' className='grid gap-2 sm:grid-cols-2'>
      {props.vendors.map((vendor) => {
        const shown = vendor.models.slice(0, MODELS_SHOWN).join(', ')
        const more = vendor.models.length - MODELS_SHOWN
        return (
          <VendorChoice
            key={vendor.id}
            selected={props.value === vendor.id}
            onSelect={() => props.onValueChange(vendor.id)}
            title={tokenVendorName(t, vendor.id)}
            badge={t('Your discount {{discount}}', {
              discount: formatVendorDiscount(vendor.discount),
            })}
            detail={
              more > 0
                ? t('{{models}} and {{count}} more', {
                    models: shown,
                    count: more,
                  })
                : shown
            }
          />
        )
      })}
      {props.allModelsAllowed && (
        <VendorChoice
          selected={props.value === ALL_MODELS_VENDOR}
          onSelect={() => props.onValueChange(ALL_MODELS_VENDOR)}
          title={t('All models')}
          detail={t('Calls every vendor. Internal use only.')}
        />
      )}
    </div>
  )
}
