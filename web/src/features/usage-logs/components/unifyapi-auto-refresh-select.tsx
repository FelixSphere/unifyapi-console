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
import { RefreshCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

import {
  AUTO_REFRESH_OPTIONS,
  isAutoRefreshSeconds,
  useLogsAutoRefresh,
  type AutoRefreshSeconds,
} from '../lib/unifyapi-auto-refresh'

// compact is the phone toolbar: icon only, the size of the buttons beside it,
// so the row keeps its width (the labelled trigger pushed it off-screen).
export function AutoRefreshSelect(props: { compact?: boolean }) {
  const { t } = useTranslation()
  const seconds = useLogsAutoRefresh((s) => s.seconds)
  const setSeconds = useLogsAutoRefresh((s) => s.setSeconds)

  const label = (value: AutoRefreshSeconds) =>
    value === 0
      ? t('Auto refresh: off')
      : value < 60
        ? t('Auto refresh: every {{count}}s', { count: value })
        : t('Auto refresh: every {{count}} min', { count: value / 60 })

  return (
    <Select
      value={String(seconds)}
      onValueChange={(value) => {
        if (isAutoRefreshSeconds(value))
          setSeconds(Number(value) as AutoRefreshSeconds)
      }}
    >
      <SelectTrigger
        size={props.compact ? 'sm' : 'default'}
        aria-label={props.compact ? label(seconds) : t('Auto refresh')}
        className={cn(
          'h-8 gap-1.5 text-sm',
          props.compact &&
            'size-7 justify-center border-0 p-0 [&>svg:last-child]:hidden',
          seconds > 0 && 'text-primary'
        )}
      >
        <RefreshCw
          className={cn(
            'size-3.5',
            seconds > 0 && 'animate-[spin_3s_linear_infinite]'
          )}
        />
        <SelectValue className={cn(props.compact && 'sr-only')}>
          {label(seconds)}
        </SelectValue>
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false}>
        <SelectGroup>
          {AUTO_REFRESH_OPTIONS.map((value) => (
            <SelectItem key={value} value={String(value)}>
              {label(value)}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}
