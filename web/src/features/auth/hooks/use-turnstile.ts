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
import i18next from 'i18next'
import { useCallback, useState } from 'react'
import { toast } from 'sonner'

import { useStatus } from '@/hooks/use-status'

/**
 * Hook for managing Turnstile verification
 */
export function useTurnstile() {
  const { status } = useStatus()
  const [turnstileToken, setTurnstileToken] = useState('')
  // UNIFYAPI: a Turnstile token is single-use. Once the server has passed it
  // to siteverify, every reuse fails ("timeout-or-duplicate") while the widget
  // still shows "Success!". Mount the widget with key={turnstileWidgetKey} and
  // call resetTurnstile() after every request that carried the token, so a
  // retry gets a fresh challenge instead of a spent token.
  const [turnstileWidgetKey, setTurnstileWidgetKey] = useState(0)

  const isTurnstileEnabled = !!(
    status?.turnstile_check && status?.turnstile_site_key
  )
  const turnstileSiteKey = status?.turnstile_site_key || ''

  // Stable identity: <Turnstile> re-renders its widget when a callback changes.
  const clearTurnstileToken = useCallback(() => setTurnstileToken(''), [])

  const resetTurnstile = useCallback(() => {
    setTurnstileToken('')
    setTurnstileWidgetKey((key) => key + 1)
  }, [])

  /**
   * Validate if turnstile is ready when required
   */
  const validateTurnstile = (): boolean => {
    if (isTurnstileEnabled && !turnstileToken) {
      toast.info(
        i18next.t('Please wait a moment, human check is initializing...')
      )
      return false
    }
    return true
  }

  return {
    isTurnstileEnabled,
    turnstileSiteKey,
    turnstileToken,
    setTurnstileToken,
    validateTurnstile,
    turnstileWidgetKey,
    resetTurnstile,
    clearTurnstileToken,
  }
}
