/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

// Reported from production on 2026-12-16: on the sign-up page the Turnstile
// widget said "Success!", yet every submit answered "Turnstile 校验失败，请刷新
// 重试！" until the page was reloaded.
//
// middleware/turnstile-check.go sends the token to Cloudflare siteverify on
// every gated request, and a token is single-use: the second siteverify of the
// same token fails with timeout-or-duplicate. The forms only fetched a fresh
// token after a *successful* send-code, so a wrong email code, a taken
// username, a wrong password or a refused send-code left a spent token behind
// a widget still showing "Success!", and every retry was refused.
//
// The rule these tests hold: every request that carried a token is followed by
// resetTurnstile(), success or not, and an expired or errored widget clears the
// token so validateTurnstile() blocks instead of submitting a stale one.

const SRC = join(import.meta.dir, '..', '..', '..')

function read(file: string) {
  return readFileSync(join(SRC, file), 'utf8')
}

// The body of `async function <name>(` up to the next top-level declaration
// inside the component (two-space indent), or the end of the file.
function functionBody(source: string, name: string) {
  const start = source.indexOf(`async function ${name}(`)
  expect(start).toBeGreaterThan(-1)
  const rest = source.slice(start + 1)
  const next = rest.search(/\n {2}(async function |function |const )/)
  return next === -1 ? rest : rest.slice(0, next)
}

function finallyBlock(body: string) {
  const at = body.indexOf('} finally {')
  expect(at).toBeGreaterThan(-1)
  return body.slice(at)
}

const GATED_SUBMITS = [
  {
    file: 'features/auth/sign-up/components/sign-up-form.tsx',
    what: 'sign-up: register',
  },
  {
    file: 'features/auth/sign-in/components/user-auth-form.tsx',
    what: 'sign-in: login',
  },
  {
    file: 'features/auth/forgot-password/components/forgot-password-form.tsx',
    what: 'forgot-password: send reset email',
  },
]

describe('useTurnstile resets a spent token', () => {
  const hook = read('features/auth/hooks/use-turnstile.ts')

  test('resetTurnstile clears the token and remounts the widget', () => {
    const at = hook.indexOf('const resetTurnstile')
    expect(at).toBeGreaterThan(-1)
    const body = hook.slice(at, hook.indexOf('}, [])', at))
    expect(body).toContain("setTurnstileToken('')")
    expect(body).toContain('setTurnstileWidgetKey((key) => key + 1)')
  })

  test('the hook hands forms the key, the reset and the expiry handler', () => {
    const returned = hook.slice(hook.lastIndexOf('return {'))
    expect(returned).toContain('turnstileWidgetKey')
    expect(returned).toContain('resetTurnstile')
    expect(returned).toContain('clearTurnstileToken')
  })
})

describe('a gated submit never leaves a spent token behind', () => {
  for (const { file, what } of GATED_SUBMITS) {
    test(`${what}: reset runs in finally, on success and failure`, () => {
      const source = read(file)
      expect(finallyBlock(functionBody(source, 'onSubmit'))).toContain(
        'resetTurnstile()'
      )
    })

    test(`${what}: the widget remounts on reset and clears on expiry`, () => {
      const source = read(file)
      const widget = source.slice(
        source.indexOf('<Turnstile'),
        source.indexOf('/>', source.indexOf('<Turnstile'))
      )
      expect(widget).toContain('key={turnstileWidgetKey}')
      expect(widget).toContain('onExpire={clearTurnstileToken}')
    })
  }
})

describe('sign-up send-code', () => {
  const source = read('features/auth/sign-up/components/sign-up-form.tsx')
  const body = functionBody(source, 'handleSendVerificationCode')

  test('a refused send-code also drops the token it spent', () => {
    // The original defect: the reset sat inside `if (await sendCode(...))`.
    expect(body).not.toMatch(/if \(await sendCode/)
    expect(body).toContain('resetTurnstile()')
  })
})

describe('bind-email send-code', () => {
  const source = read(
    'features/profile/components/dialogs/email-bind-dialog.tsx'
  )

  test('the token is dropped in finally, on success and failure', () => {
    const at = source.indexOf('const handleSendCode')
    expect(at).toBeGreaterThan(-1)
    const handler = source.slice(at, source.indexOf('const handleBind', at))
    const fin = finallyBlock(handler)
    expect(fin).toContain("setTurnstileToken('')")
    expect(fin).toContain('setTurnstileWidgetKey((key) => key + 1)')
  })
})
