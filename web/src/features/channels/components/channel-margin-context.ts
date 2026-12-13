/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
// UNIFYAPI-FORK: the margins of the channels on the current page, provided
// by channels-table.tsx to the root-only margin cells.
import { createContext } from 'react'

import type { ChannelMarginMap } from '../lib/channel-margin'

export type ChannelMarginContextValue = {
  margins: ChannelMarginMap | undefined
  isLoading: boolean
}

export const ChannelMarginContext = createContext<ChannelMarginContextValue>({
  margins: undefined,
  isLoading: false,
})
