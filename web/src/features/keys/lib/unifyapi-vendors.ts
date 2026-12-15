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
// UNIFYAPI-FORK: vendor-scoped API keys. The server decides which vendors a
// login may use (GET /api/user/self/vendors); this file only names them.
import type { TFunction } from 'i18next'

import type { TokenVendorDiscount } from '../types'

// The value the form holds for an all-models key, which only the server's
// exempt group is offered. It is sent as an empty vendor.
export const ALL_MODELS_VENDOR = '*'

// Same ids and names as service/unifyapi_token_vendor.go.
const VENDOR_NAMES: Record<string, string> = {
  anthropic: 'Anthropic',
  'anthropic-cvp': 'Anthropic CVP',
  openai: 'OpenAI',
  google: 'Google',
  zai: 'Zhipu GLM',
  moonshotai: 'Moonshot Kimi',
  deepseek: 'DeepSeek',
  alibaba: 'Alibaba Qwen',
  minimax: 'MiniMax',
  xai: 'xAI',
  bytedance: 'ByteDance Seed',
  typesafe: 'TypeSafe',
}

export function tokenVendorName(t: TFunction, vendorId: string): string {
  const name = VENDOR_NAMES[vendorId]
  return name ? t(name) : vendorId
}

// "GLM key" style label for a key's vendor; a key with no vendor calls every
// model.
export function tokenVendorKeyLabel(
  t: TFunction,
  vendorId: string | null | undefined
): string {
  if (!vendorId) return t('All models')
  return t('{{vendor}} key', { vendor: tokenVendorName(t, vendorId) })
}

function formatRatio(ratio: number): string {
  return `${Number(ratio.toFixed(4))}x`
}

// "0.85x (grok-4.7 0.9x)": the ratio most of the vendor's models carry, then
// each model that differs.
export function formatVendorDiscount(discount: TokenVendorDiscount): string {
  const exceptions = discount.exceptions ?? []
  if (exceptions.length === 0) return formatRatio(discount.ratio)
  const listed = exceptions
    .map((exception) => `${exception.model} ${formatRatio(exception.ratio)}`)
    .join(', ')
  return `${formatRatio(discount.ratio)} (${listed})`
}
