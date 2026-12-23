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
// UNIFYAPI-FORK: the vendor picker of vendor-scoped API keys. One card per
// vendor: its mark and name, the customer's own price for it as the headline,
// and its newest models (the server sends them newest first) with the rest
// one click away. A new key may hold several vendors, so when creating the
// cards are checkboxes; editing an existing key stays single-select, because
// an existing key may not become multi-vendor (operator, 2026-12-23). The
// all-models card, offered only to the exempt group, excludes the others.
import { Check, ChevronDown, Layers } from 'lucide-react'
import { useState, type KeyboardEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import {
  ALL_MODELS_VENDOR,
  formatVendorDiscount,
  parseTokenVendors,
  toggleAllTokenVendors,
  toggleTokenVendor,
  tokenVendorName,
} from '../lib/unifyapi-vendors'
import type { TokenVendorOffer } from '../types'
import { TokenVendorIcon } from './unifyapi-vendor-icon'

const MODELS_SHOWN = 3

type VendorPickerProps = {
  vendors: TokenVendorOffer[]
  allModelsAllowed: boolean
  // One vendor id, several joined by commas, or ALL_MODELS_VENDOR.
  value: string
  onValueChange: (value: string) => void
  multiple?: boolean
}

function formatRatio(ratio: number): string {
  return `${Number(ratio.toFixed(4))}x`
}

function VendorCard(props: {
  multiple: boolean
  selected: boolean
  onSelect: () => void
  icon: ReactNode
  title: string
  subtitle: string
  aside?: ReactNode
  children?: ReactNode
}) {
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget) return
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault()
      props.onSelect()
    }
  }
  return (
    <div
      role={props.multiple ? 'checkbox' : 'radio'}
      aria-checked={props.selected}
      tabIndex={0}
      onClick={props.onSelect}
      onKeyDown={onKeyDown}
      className={cn(
        'bg-card group relative flex cursor-pointer flex-col gap-3 rounded-lg border p-3 transition-colors outline-none sm:p-4',
        'focus-visible:ring-ring/50 focus-visible:ring-[3px]',
        props.selected
          ? 'border-primary bg-primary/[0.04] dark:bg-primary/10'
          : 'border-border hover:border-foreground/20 hover:bg-muted/30'
      )}
    >
      <div className='flex items-start gap-3'>
        {props.icon}
        <div className='flex min-w-0 flex-1 flex-col gap-0.5'>
          <span className='truncate text-sm leading-tight font-semibold'>
            {props.title}
          </span>
          <span className='text-muted-foreground truncate text-xs'>
            {props.subtitle}
          </span>
        </div>
        {props.aside}
        <span
          aria-hidden='true'
          className={cn(
            'mt-0.5 flex size-5 shrink-0 items-center justify-center border transition-colors',
            props.multiple ? 'rounded-md' : 'rounded-full',
            props.selected
              ? 'border-primary bg-primary text-primary-foreground'
              : 'border-border bg-background'
          )}
        >
          {props.selected && <Check className='size-3' strokeWidth={3} />}
        </span>
      </div>
      {props.children}
    </div>
  )
}

function VendorDiscount(props: { vendor: TokenVendorOffer }) {
  const { t } = useTranslation()
  const exceptions = props.vendor.discount.exceptions ?? []
  return (
    <div
      className='flex shrink-0 flex-col items-end gap-0.5 text-right'
      aria-label={t('Your price {{discount}} of list price', {
        discount: formatVendorDiscount(props.vendor.discount),
      })}
    >
      <span className='text-xl leading-none font-semibold tracking-tight tabular-nums'>
        {formatRatio(props.vendor.discount.ratio)}
      </span>
      <span className='text-muted-foreground text-[11px] leading-tight'>
        {t('of list price')}
      </span>
      {exceptions.map((exception) => (
        <span
          key={exception.model}
          className='text-muted-foreground max-w-[11rem] truncate font-mono text-[11px] leading-tight'
          title={`${exception.model} ${formatRatio(exception.ratio)}`}
        >
          {exception.model} {formatRatio(exception.ratio)}
        </span>
      ))}
    </div>
  )
}

function ModelChips(props: { models: string[] }) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const hidden = props.models.length - MODELS_SHOWN
  const shown = expanded ? props.models : props.models.slice(0, MODELS_SHOWN)
  return (
    <div className='flex flex-wrap items-center gap-1.5 pl-11'>
      {shown.map((model, index) => (
        <span
          key={model}
          title={model}
          className={cn(
            'inline-flex h-6 max-w-[13rem] items-center gap-1 truncate rounded-md border px-2 font-mono text-[11px]',
            index === 0
              ? 'border-primary/30 bg-primary/5 text-foreground'
              : 'border-border bg-muted/40 text-muted-foreground'
          )}
        >
          <span className='truncate'>{model}</span>
          {index === 0 && (
            <span className='text-primary font-sans text-[10px] font-semibold tracking-wide uppercase'>
              {t('Newest')}
            </span>
          )}
        </span>
      ))}
      {hidden > 0 && (
        <button
          type='button'
          onClick={(event) => {
            event.stopPropagation()
            setExpanded((value) => !value)
          }}
          aria-expanded={expanded}
          className='text-muted-foreground hover:text-foreground inline-flex h-6 items-center gap-0.5 rounded-md px-1.5 text-[11px] font-medium'
        >
          {expanded ? t('Show less') : t('+{{count}} more', { count: hidden })}
          <ChevronDown
            className={cn(
              'size-3 transition-transform',
              expanded && 'rotate-180'
            )}
          />
        </button>
      )}
    </div>
  )
}

export function VendorPicker(props: VendorPickerProps) {
  const { t } = useTranslation()
  const multiple = props.multiple === true
  const selected = parseTokenVendors(props.value)
  const toggle = (vendorId: string) =>
    props.onValueChange(
      multiple ? toggleTokenVendor(props.value, vendorId) : vendorId
    )

  if (props.vendors.length === 0 && !props.allModelsAllowed) {
    return (
      <p className='text-muted-foreground rounded-lg border border-dashed p-4 text-sm'>
        {t('No model vendor is available to your account yet.')}
      </p>
    )
  }

  return (
    <div
      role={multiple ? 'group' : 'radiogroup'}
      className='flex flex-col gap-2.5'
    >
      {multiple && props.vendors.length > 1 && (
        <div className='flex justify-end'>
          <button
            type='button'
            className='text-primary text-sm font-medium hover:underline'
            onClick={() =>
              props.onValueChange(
                toggleAllTokenVendors(
                  props.value,
                  props.vendors.map((vendor) => vendor.id)
                )
              )
            }
          >
            {props.vendors.every((vendor) => selected.includes(vendor.id))
              ? t('Clear all')
              : t('Select all')}
          </button>
        </div>
      )}
      {props.vendors.map((vendor) => (
        <VendorCard
          key={vendor.id}
          multiple={multiple}
          selected={selected.includes(vendor.id)}
          onSelect={() => toggle(vendor.id)}
          icon={<TokenVendorIcon vendorId={vendor.id} />}
          title={tokenVendorName(t, vendor.id)}
          subtitle={t('{{count}} models', { count: vendor.models.length })}
          aside={<VendorDiscount vendor={vendor} />}
        >
          <ModelChips models={vendor.models} />
        </VendorCard>
      ))}
      {props.allModelsAllowed && (
        <VendorCard
          multiple={multiple}
          selected={props.value === ALL_MODELS_VENDOR}
          onSelect={() => toggle(ALL_MODELS_VENDOR)}
          icon={
            <span className='bg-muted/60 inline-flex size-8 shrink-0 items-center justify-center rounded-md'>
              <Layers className='text-muted-foreground size-4' />
            </span>
          }
          title={t('All models')}
          subtitle={t('Calls every vendor. Internal use only.')}
        />
      )}
    </div>
  )
}
