/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import { MALAYSIAN_COMPANY_ADDRESS, malaysianCompanyLine } from './company'

/**
 * UNIFYAPI-BRAND: the Malaysian company block that closes every signed-out
 * page (UI-STANDARD.md, 2026-12-31). The signed-in app has no page footer, so
 * it is not mounted there.
 */
export function MalaysianCompany(props: { className?: string }) {
  const { t } = useTranslation()
  return (
    <address
      className={cn(
        'text-muted-foreground text-start text-xs not-italic',
        props.className
      )}
    >
      <p>
        <bdi dir='ltr'>{malaysianCompanyLine(t('Malaysia'))}</bdi>
      </p>
      <p>
        <bdi dir='ltr'>{MALAYSIAN_COMPANY_ADDRESS}</bdi>
      </p>
    </address>
  )
}
