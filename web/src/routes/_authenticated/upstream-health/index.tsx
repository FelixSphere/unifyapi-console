/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
import { createFileRoute, redirect } from '@tanstack/react-router'

import { UpstreamHealth } from '@/features/upstream-health'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

export const Route = createFileRoute('/_authenticated/upstream-health/')({
  beforeLoad: () => {
    // Root only: the page names every supplier and its host. A routing
    // convenience; RootAuth on /api/upstream-health is the enforcement.
    const { auth } = useAuthStore.getState()
    if ((auth.user?.role ?? 0) < ROLE.SUPER_ADMIN) {
      throw redirect({ to: '/403' })
    }
  },
  component: UpstreamHealth,
})
