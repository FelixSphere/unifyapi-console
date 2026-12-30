/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { test } from 'bun:test'
import assert from 'node:assert/strict'

import './dom-env'

const { buildSample } = await import('../model-details-api')

const LANGS = ['curl', 'python', 'typescript', 'javascript'] as const
const PATHS: Record<string, string> = {
  'image-generation': '/v1/images/generations',
  gemini: '/v1beta/models/gemini-3.1-flash-image:generateContent',
  openai: '/v1/chat/completions',
}

function sample(
  lang: (typeof LANGS)[number],
  endpointType: string,
  generatesImages: boolean
) {
  return buildSample(lang, endpointType, {
    baseUrl: 'https://api.example.com',
    apiKeyEnv: 'NEW_API_KEY',
    modelName: generatesImages ? 'gemini-3.1-flash-image' : 'gemini-3.8-flash',
    endpointType,
    endpointPath: PATHS[endpointType],
    generatesImages,
  })
}

test('an image model is asked for a picture on every endpoint', () => {
  for (const type of Object.keys(PATHS)) {
    for (const lang of LANGS) {
      const code = sample(lang, type, true)
      assert.match(code, /koi pond/, `${type} ${lang}`)
      assert.doesNotMatch(code, /quantum/, `${type} ${lang}`)
    }
  }
})

test('image samples read the base64 field the API returns, not a url', () => {
  for (const lang of ['python', 'typescript', 'javascript'] as const) {
    const code = sample(lang, 'image-generation', true)
    assert.match(code, /b64_json/, lang)
    assert.doesNotMatch(code, /\]!?\.url/, lang)
    assert.match(sample(lang, 'gemini', true), /inlineData/, lang)
  }
})

test('the curl bodies are valid JSON with the model named where it belongs', () => {
  const body = (code: string) =>
    JSON.parse(code.slice(code.indexOf("-d '") + 4, code.lastIndexOf("'")))
  assert.equal(
    body(sample('curl', 'image-generation', true)).model,
    'gemini-3.1-flash-image'
  )
  assert.deepEqual(
    body(sample('curl', 'gemini', true)).generationConfig.responseModalities,
    ['TEXT', 'IMAGE']
  )
})

test('a text model keeps its text sample', () => {
  const code = sample('curl', 'openai', false)
  assert.match(code, /quantum entanglement/)
  assert.match(code, /"temperature": 0.7/)
})
