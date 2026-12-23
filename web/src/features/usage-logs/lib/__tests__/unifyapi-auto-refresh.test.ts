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
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'

import {
  autoRefreshInterval,
  isAutoRefreshSeconds,
  withLiveEndTime,
} from '../unifyapi-auto-refresh'

const NOW = 1_800_000_000_000
const HOUR = 3600 * 1000

describe('logs auto refresh', () => {
  test('off means no polling; on polls at the chosen interval', () => {
    assert.equal(autoRefreshInterval(0), false)
    assert.equal(autoRefreshInterval(10), 10_000)
    assert.equal(autoRefreshInterval(60), 60_000)
  })

  test('only the offered intervals are accepted', () => {
    assert.equal(isAutoRefreshSeconds('30'), true)
    assert.equal(isAutoRefreshSeconds('5'), false)
    assert.equal(isAutoRefreshSeconds('abc'), false)
  })

  test('a passed end time moves to an hour from now while refreshing', () => {
    const params = {
      startTime: NOW - 5 * HOUR,
      endTime: NOW - HOUR,
      model: 'x',
    }
    assert.deepEqual(withLiveEndTime(params, 10, NOW), {
      startTime: NOW - 5 * HOUR,
      endTime: NOW + HOUR,
      model: 'x',
    })
  })

  test('the chosen range is kept when refresh is off or the end is ahead', () => {
    const past = { startTime: NOW - 5 * HOUR, endTime: NOW - HOUR }
    assert.equal(withLiveEndTime(past, 0, NOW), past)
    const ahead = { startTime: NOW - HOUR, endTime: NOW + 10 }
    assert.equal(withLiveEndTime(ahead, 30, NOW), ahead)
    const none = { model: 'x' }
    assert.equal(withLiveEndTime(none, 30, NOW), none)
  })
})
