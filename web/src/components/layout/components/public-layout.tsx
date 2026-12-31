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
import { MalaysianCompany } from '@/brand/malaysian-company'
import { UpstreamAttribution } from '@/brand/upstream-attribution'
import { MARKETING_SITE_URL } from '@/lib/marketing-site'

import type { TopNavLink } from '../types'
import { PublicHeader, type PublicHeaderProps } from './public-header'

type PublicLayoutProps = {
  children: React.ReactNode
  showMainContainer?: boolean
  navContent?: React.ReactNode
  headerProps?: Omit<PublicHeaderProps, 'navContent'>
  navLinks?: TopNavLink[]
  showThemeSwitch?: boolean
  showAuthButtons?: boolean
  showNotifications?: boolean
  logo?: React.ReactNode
  siteName?: string
}

export function PublicLayout(props: PublicLayoutProps) {
  return (
    <div className='bg-background text-foreground relative min-h-svh overflow-x-clip'>
      {/* UNIFYAPI-BRAND: light-only, so showThemeSwitch defaults off below
          (upstream's PublicHeader defaults it on). See BRANDING.md. */}
      <PublicHeader
        navContent={props.navContent}
        navLinks={props.navLinks}
        showThemeSwitch={props.showThemeSwitch ?? false}
        showAuthButtons={props.showAuthButtons}
        showNotifications={props.showNotifications}
        logo={props.logo}
        siteName={props.siteName}
        homeUrl={MARKETING_SITE_URL}
        {...props.headerProps}
      />

      {props.showMainContainer !== false ? (
        <main className='container px-4 py-6 pt-20 md:px-4'>
          {props.children}
        </main>
      ) : (
        props.children
      )}

      {/* UNIFYAPI-BRAND: AGPLv3 s.7(b). Covers every early return in
          features/home and features/about. Do not remove. See BRANDING.md. */}
      <div className='sticky bottom-0'>
        <UpstreamAttribution />
      </div>
      {/* UNIFYAPI-BRAND: after the sticky bar, so it scrolls instead of
          covering the page. See BRANDING.md. */}
      <MalaysianCompany className='px-3 py-3' />
    </div>
  )
}
