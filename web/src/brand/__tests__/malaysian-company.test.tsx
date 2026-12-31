/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { describe, test } from 'bun:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

import { createInstance } from 'i18next'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider, initReactI18next } from 'react-i18next'

import { MalaysianCompany } from '../malaysian-company'

const SRC = join(new URL('.', import.meta.url).pathname, '../..')
const read = (path: string) => readFileSync(join(SRC, path), 'utf8')

const countries = {
  en: 'Malaysia',
  zh: '马来西亚',
  'zh-TW': '馬來西亞',
  fr: 'Malaisie',
  ja: 'マレーシア',
  ru: 'Малайзия',
  vi: 'Malaysia',
}

describe('Malaysian company block', () => {
  for (const [locale, country] of Object.entries(countries)) {
    test(`${locale}: translates the country and nothing else`, async () => {
      const i18n = createInstance()
      await i18n.use(initReactI18next).init({
        lng: locale,
        resources: {
          [locale]: JSON.parse(read(`i18n/locales/${locale}.json`)),
        },
      })
      const html = renderToStaticMarkup(
        <I18nextProvider i18n={i18n}>
          <MalaysianCompany />
        </I18nextProvider>
      )

      assert.match(html, /^<address/)
      assert.deepEqual(
        [...html.matchAll(/<bdi dir="ltr">(.*?)<\/bdi>/g)].map((m) => m[1]),
        [
          `UNIFY AI SDN. BHD. (202601032128) · ${country}`,
          'Lot 02-AD, Level 5, Menara Pandan B, Persiaran MPAJ, Jalan Pandan Utama, Pandan Indah, 55100 Kuala Lumpur',
        ]
      )
    })
  }

  test('closes both signed-out layouts and not the signed-in one', () => {
    const layouts = 'components/layout/components'
    assert.match(read('features/auth/auth-layout.tsx'), /<MalaysianCompany/)
    assert.match(read(`${layouts}/public-layout.tsx`), /<MalaysianCompany/)
    assert.doesNotMatch(
      read(`${layouts}/authenticated-layout.tsx`),
      /MalaysianCompany/
    )
  })
})
