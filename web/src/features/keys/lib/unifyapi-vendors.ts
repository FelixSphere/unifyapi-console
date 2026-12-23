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

// A key's vendor field is one vendor id or several joined by commas
// ("google,zai"), as the server stores them; the form holds the same string.
export function parseTokenVendors(value: string | null | undefined): string[] {
  if (!value) return []
  return value
    .split(',')
    .map((id) => id.trim())
    .filter((id) => id !== '')
}

// The server's spelling: deduplicated and sorted.
export function formatTokenVendors(ids: string[]): string {
  return [...new Set(ids)].sort().join(',')
}

// The picker's next value when vendorId is clicked: vendors toggle and combine;
// the all-models choice excludes every vendor, and choosing a vendor clears it.
export function toggleTokenVendor(value: string, vendorId: string): string {
  if (vendorId === ALL_MODELS_VENDOR) {
    return value === ALL_MODELS_VENDOR ? '' : ALL_MODELS_VENDOR
  }
  const ids = parseTokenVendors(value).filter((id) => id !== ALL_MODELS_VENDOR)
  return formatTokenVendors(
    ids.includes(vendorId)
      ? ids.filter((id) => id !== vendorId)
      : [...ids, vendorId]
  )
}

// The picker's next value for "Select all": every offered vendor, or none
// when every one is already chosen.
export function toggleAllTokenVendors(
  value: string,
  vendorIds: string[]
): string {
  const ids = parseTokenVendors(value)
  const all = vendorIds.length > 0 && vendorIds.every((id) => ids.includes(id))
  return all ? '' : formatTokenVendors(vendorIds)
}

// "GLM key" / "Google + Zhipu GLM key" style label for a key's vendors, in the
// picker's order; a key with no vendor calls every model.
export function tokenVendorKeyLabel(
  t: TFunction,
  vendorId: string | null | undefined
): string {
  const ids = parseTokenVendors(vendorId)
  if (ids.length === 0) return t('All models')
  const order = Object.keys(VENDOR_NAMES)
  const rank = (id: string) =>
    order.includes(id) ? order.indexOf(id) : order.length
  const names = [...ids]
    .sort((a, b) => rank(a) - rank(b))
    .map((id) => tokenVendorName(t, id))
  return t('{{vendor}} key', { vendor: names.join(' + ') })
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
