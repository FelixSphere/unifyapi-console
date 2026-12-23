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
import { create } from 'zustand'
import { persist } from 'zustand/middleware'

export const AUTO_REFRESH_OPTIONS = [0, 10, 30, 60] as const
export type AutoRefreshSeconds = (typeof AUTO_REFRESH_OPTIONS)[number]

interface AutoRefreshState {
  seconds: AutoRefreshSeconds
  setSeconds: (seconds: AutoRefreshSeconds) => void
}

export const useLogsAutoRefresh = create<AutoRefreshState>()(
  persist(
    (set) => ({
      seconds: 0,
      setSeconds: (seconds) => set({ seconds }),
    }),
    { name: 'usage-logs-auto-refresh' }
  )
)

export function isAutoRefreshSeconds(
  value: unknown
): value is AutoRefreshSeconds {
  return AUTO_REFRESH_OPTIONS.includes(Number(value) as AutoRefreshSeconds)
}

export function autoRefreshInterval(
  seconds: AutoRefreshSeconds
): number | false {
  return seconds > 0 ? seconds * 1000 : false
}

// A window whose end has already passed can never show a new row, so while
// auto-refresh is on such an end is moved to an hour from now, matching the
// page's default range. A start time is never moved.
export function withLiveEndTime<T extends Record<string, unknown>>(
  searchParams: T,
  seconds: AutoRefreshSeconds,
  now: number = Date.now()
): T {
  if (seconds === 0) return searchParams
  const end = Number(searchParams.endTime)
  if (!end || end > now) return searchParams
  return { ...searchParams, endTime: now + 3600 * 1000 }
}
