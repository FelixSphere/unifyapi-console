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
// UNIFYAPI-FORK: the vendor's mark, from the @lobehub/icons set the console
// already ships; a monogram where it has none.
//
// The icon set is imported on first use rather than with this module: it
// pulls in antd-style, which calls window.matchMedia while it loads, and that
// does not exist where the key drawer is rendered without a browser (the
// unit tests). There the monogram stands in.
import { useEffect, useState } from 'react'

import { cn } from '@/lib/utils'

type LobeIconLoader = (typeof import('@/lib/lobe-icon'))['getLobeIcon']

let loadedGetLobeIcon: LobeIconLoader | null = null

function canLoadBrandIcons(): boolean {
  return (
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
  )
}

const VENDOR_ICONS: Record<string, string> = {
  anthropic: 'Claude.Color',
  'anthropic-cvp': 'Claude.Color',
  openai: 'OpenAI',
  google: 'Gemini.Color',
  zai: 'Zhipu.Color',
  moonshotai: 'Kimi.Color',
  deepseek: 'DeepSeek.Color',
  alibaba: 'Qwen.Color',
  minimax: 'Minimax.Color',
  xai: 'XAI',
  bytedance: 'ByteDance.Color',
}

export function TokenVendorIcon(props: {
  vendorId: string
  size?: number
  className?: string
}) {
  const size = props.size ?? 20
  const icon = VENDOR_ICONS[props.vendorId]
  const [getLobeIcon, setGetLobeIcon] = useState<LobeIconLoader | null>(
    () => loadedGetLobeIcon
  )
  useEffect(() => {
    if (getLobeIcon || !icon || !canLoadBrandIcons()) return
    let active = true
    void import('@/lib/lobe-icon').then((module) => {
      loadedGetLobeIcon = module.getLobeIcon
      if (active) setGetLobeIcon(() => module.getLobeIcon)
    })
    return () => {
      active = false
    }
  }, [getLobeIcon, icon])
  return (
    <span
      aria-hidden='true'
      className={cn(
        'bg-muted/60 text-foreground inline-flex shrink-0 items-center justify-center rounded-md',
        props.className
      )}
      style={{ width: size + 12, height: size + 12 }}
    >
      {icon && getLobeIcon ? (
        getLobeIcon(icon, size)
      ) : (
        <span className='text-muted-foreground text-[11px] font-semibold uppercase'>
          {props.vendorId.slice(0, 2)}
        </span>
      )}
    </span>
  )
}
