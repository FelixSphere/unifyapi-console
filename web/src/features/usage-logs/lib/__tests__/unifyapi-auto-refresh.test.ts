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
