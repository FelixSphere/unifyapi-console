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
import { parseCurrencyDisplayType } from '@/lib/currency'

import { CheckinSettingsSection } from '../general/checkin-settings-section'
import { PricingSection } from '../general/pricing-section'
import { QuotaSettingsSection } from '../general/quota-settings-section'
import { BinancePaySettingsSection } from '../integrations/binance-pay-settings-section'
import { PaymentSettingsSection } from '../integrations/payment-settings-section'
import { ProfitSection } from '../models/profit-section'
import { RatioSettingsCard } from '../models/ratio-settings-card'
import { SettlementSection } from '../models/settlement-section'
import type { BillingSettings } from '../types'
import { createSectionRegistry } from '../utils/section-registry'
import { CreditSupplySection } from './credit-supply-section'
import { PartnershipProgramsSection } from './partnership-programs-section'

const getModelDefaults = (settings: BillingSettings) => ({
  ModelPrice: settings.ModelPrice,
  ModelRatio: settings.ModelRatio,
  CacheRatio: settings.CacheRatio,
  CreateCacheRatio: settings.CreateCacheRatio,
  CompletionRatio: settings.CompletionRatio,
  ImageRatio: settings.ImageRatio,
  AudioRatio: settings.AudioRatio,
  AudioCompletionRatio: settings.AudioCompletionRatio,
  ExposeRatioEnabled: settings.ExposeRatioEnabled,
  BillingMode: settings['billing_setting.billing_mode'],
  BillingExpr: settings['billing_setting.billing_expr'],
})

const getGroupDefaults = (settings: BillingSettings) => ({
  TopupGroupRatio: settings.TopupGroupRatio,
  GroupRatio: settings.GroupRatio,
  UserUsableGroups: settings.UserUsableGroups,
  GroupGroupRatio: settings.GroupGroupRatio,
  AutoGroups: settings.AutoGroups,
  MaxTokenAutoGroups: settings.MaxTokenAutoGroups,
  DefaultUseAutoGroup: settings.DefaultUseAutoGroup,
  GroupSpecialUsableGroup:
    settings['group_ratio_setting.group_special_usable_group'],
})

const BILLING_SECTIONS = [
  {
    id: 'quota',
    titleKey: 'Quota Settings',
    build: (settings: BillingSettings) => (
      <QuotaSettingsSection
        defaultValues={{
          QuotaForNewUser: settings.QuotaForNewUser,
          PreConsumedQuota: settings.PreConsumedQuota,
          QuotaForInviter: settings.QuotaForInviter,
          QuotaForInvitee: settings.QuotaForInvitee,
          TopUpLink: settings.TopUpLink,
          general_setting: {
            docs_link: settings['general_setting.docs_link'],
          },
          quota_setting: {
            enable_free_model_pre_consume:
              settings['quota_setting.enable_free_model_pre_consume'],
          },
        }}
        complianceConfirmed={
          (settings['payment_setting.compliance_confirmed'] ?? false) &&
          settings['payment_setting.compliance_terms_version'] === 'v1'
        }
      />
    ),
  },
  {
    id: 'currency',
    titleKey: 'Currency & Display',
    build: (settings: BillingSettings) => (
      <PricingSection
        defaultValues={{
          QuotaPerUnit: settings.QuotaPerUnit,
          USDExchangeRate: settings.USDExchangeRate,
          DisplayInCurrencyEnabled: settings.DisplayInCurrencyEnabled,
          DisplayTokenStatEnabled: settings.DisplayTokenStatEnabled,
          general_setting: {
            quota_display_type: parseCurrencyDisplayType(
              settings['general_setting.quota_display_type']
            ),
            custom_currency_symbol:
              settings['general_setting.custom_currency_symbol'] ?? '¤',
            custom_currency_exchange_rate:
              settings['general_setting.custom_currency_exchange_rate'] ?? 1,
          },
        }}
      />
    ),
  },
  {
    id: 'model-pricing',
    titleKey: 'Model Pricing',
    build: (settings: BillingSettings) => (
      <RatioSettingsCard
        titleKey='Model Pricing'
        modelDefaults={getModelDefaults(settings)}
        groupDefaults={getGroupDefaults(settings)}
        toolPricesDefault={settings['tool_price_setting.prices']}
        visibleTabs={[
          /*
            UNIFYAPI-FORK: the raw-ratio tabs are deliberately gone, replaced by
            'extra-models'.

            'models', 'unset-models' and 'upstream-sync' all wrote the
            ModelRatio / CompletionRatio / CacheRatio / ModelPrice options rows,
            and types.LoadFromJsonString is replace-not-merge -- so one save
            discarded the entire code catalog. Production held such a row with
            2,877 keys. 'upstream-sync' was the worst: it bulk-copied a ratio map
            out of ANOTHER new-api deployment, which is how a row that size gets
            recreated in one click.

            'extra-models' does the one thing they were kept for -- pricing a
            model the catalog does not carry, without a release -- and merges
            instead of replacing, so it cannot touch a catalogued price.
          */
          'baseline',
          'extra-models',
          'channel-cost',
          'tool-prices',
        ]}
      />
    ),
  },
  {
    id: 'group-pricing',
    titleKey: 'Group Pricing',
    build: (settings: BillingSettings) => (
      <RatioSettingsCard
        titleKey='Group Pricing'
        modelDefaults={getModelDefaults(settings)}
        groupDefaults={getGroupDefaults(settings)}
        toolPricesDefault={settings['tool_price_setting.prices']}
        visibleTabs={['groups']}
      />
    ),
  },
  {
    // UNIFYAPI-FORK: sits right after the two pricing sections on purpose --
    // someone who has just set a discount or a purchasing cost is one click
    // from seeing what it did to margin.
    id: 'profit',
    titleKey: 'Profit',
    build: (settings: BillingSettings) => (
      <ProfitSection internalUserIds={settings.InternalUserIds} />
    ),
  },
  {
    // UNIFYAPI-FORK: right after Profit, because it is the next question --
    // "we made this much, now bill for it and pay for it".
    id: 'settlement',
    titleKey: 'Settlement',
    build: () => <SettlementSection />,
  },
  {
    // UNIFYAPI-FORK: after Settlement because it is the supply side of the
    // same question -- what we owe the people whose credits we resold.
    id: 'credit-supply',
    titleKey: 'Credit Supply',
    build: () => <CreditSupplySection />,
  },
  {
    id: 'payment',
    titleKey: 'Payment Gateway',
    // UNIFYAPI-FORK: Binance Pay is a gateway like Stripe or Waffo, so it is
    // a tab on this page. Its form is independent of the upstream gateway
    // form and nesting one <form> in another is not HTML, so the tab renders
    // it in embedded mode: no <form>, its own save button. The old
    // `binance-pay` section id redirects here.
    build: (settings: BillingSettings) => (
      <PaymentSettingsSection
        defaultValues={{
          PayAddress: settings.PayAddress,
          EpayId: settings.EpayId,
          EpayKey: settings.EpayKey,
          Price: settings.Price,
          MinTopUp: settings.MinTopUp,
          CustomCallbackAddress: settings.CustomCallbackAddress,
          PayMethods: settings.PayMethods,
          AmountOptions: settings['payment_setting.amount_options'],
          AmountDiscount: settings['payment_setting.amount_discount'],
          StripeApiSecret: settings.StripeApiSecret,
          StripeWebhookSecret: settings.StripeWebhookSecret,
          StripePriceId: settings.StripePriceId,
          StripeProductId: settings.StripeProductId,
          StripeCurrencies: settings.StripeCurrencies,
          StripeUnitPrice: settings.StripeUnitPrice,
          StripeMinTopUp: settings.StripeMinTopUp,
          StripePromotionCodesEnabled: settings.StripePromotionCodesEnabled,
          CreemApiKey: settings.CreemApiKey,
          CreemWebhookSecret: settings.CreemWebhookSecret,
          CreemTestMode: settings.CreemTestMode,
          CreemProducts: settings.CreemProducts,
        }}
        waffoDefaultValues={{
          WaffoEnabled: settings.WaffoEnabled ?? false,
          WaffoApiKey: settings.WaffoApiKey ?? '',
          WaffoPrivateKey: settings.WaffoPrivateKey ?? '',
          WaffoPublicCert: settings.WaffoPublicCert ?? '',
          WaffoSandboxPublicCert: settings.WaffoSandboxPublicCert ?? '',
          WaffoSandboxApiKey: settings.WaffoSandboxApiKey ?? '',
          WaffoSandboxPrivateKey: settings.WaffoSandboxPrivateKey ?? '',
          WaffoSandbox: settings.WaffoSandbox ?? false,
          WaffoMerchantId: settings.WaffoMerchantId ?? '',
          WaffoCurrency: settings.WaffoCurrency ?? 'USD',
          WaffoUnitPrice: settings.WaffoUnitPrice ?? 1,
          WaffoMinTopUp: settings.WaffoMinTopUp ?? 1,
          WaffoNotifyUrl: settings.WaffoNotifyUrl ?? '',
          WaffoReturnUrl: settings.WaffoReturnUrl ?? '',
          WaffoPayMethods: settings.WaffoPayMethods ?? '[]',
        }}
        waffoPancakeDefaultValues={{
          WaffoPancakeMerchantID: settings.WaffoPancakeMerchantID ?? '',
          WaffoPancakePrivateKey: settings.WaffoPancakePrivateKey ?? '',
          WaffoPancakeReturnURL: settings.WaffoPancakeReturnURL ?? '',
        }}
        waffoPancakeProvisionedStoreID={settings.WaffoPancakeStoreID ?? ''}
        waffoPancakeProvisionedProductID={settings.WaffoPancakeProductID ?? ''}
        complianceDefaults={{
          confirmed: settings['payment_setting.compliance_confirmed'] ?? false,
          termsVersion:
            settings['payment_setting.compliance_terms_version'] ?? '',
          confirmedAt: settings['payment_setting.compliance_confirmed_at'] ?? 0,
          confirmedBy: settings['payment_setting.compliance_confirmed_by'] ?? 0,
        }}
        binancePaySlot={
          <BinancePaySettingsSection
            embedded
            defaultValues={{
              BinancePayEnabled: settings.BinancePayEnabled ?? false,
              BinancePayReceiverId: settings.BinancePayReceiverId ?? '',
              BinancePayReceiverNickname:
                settings.BinancePayReceiverNickname ?? '',
              BinancePayDepositNetworks:
                settings.BinancePayDepositNetworks ?? '[]',
              BinancePayUSEnabled: settings.BinancePayUSEnabled ?? false,
              BinancePayUSReceiverNickname:
                settings.BinancePayUSReceiverNickname ?? '',
              BinancePayUSDepositNetworks:
                settings.BinancePayUSDepositNetworks ?? '[]',
              BinancePayCurrency: settings.BinancePayCurrency ?? 'USDT',
              BinancePayUnitPrice: settings.BinancePayUnitPrice ?? 1,
              BinancePayMinTopUp: settings.BinancePayMinTopUp ?? 1,
              BinancePayOrderTTLMinutes:
                settings.BinancePayOrderTTLMinutes ?? 60,
              BinancePayRecommendForPartners:
                settings.BinancePayRecommendForPartners ?? true,
              BinancePayOverpayTolerancePercent:
                settings.BinancePayOverpayTolerancePercent ?? 5,
            }}
          />
        }
      />
    ),
  },
  {
    id: 'partnerships',
    titleKey: 'Partnership Programs',
    build: (settings: BillingSettings) => (
      <PartnershipProgramsSection quotaPerUnit={settings.QuotaPerUnit} />
    ),
  },
  {
    id: 'checkin',
    titleKey: 'Check-in Rewards',
    build: (settings: BillingSettings) => (
      <CheckinSettingsSection
        defaultValues={{
          enabled: settings['checkin_setting.enabled'],
          minQuota: settings['checkin_setting.min_quota'],
          maxQuota: settings['checkin_setting.max_quota'],
        }}
      />
    ),
  },
] as const

export type BillingSectionId = (typeof BILLING_SECTIONS)[number]['id']

const billingRegistry = createSectionRegistry<
  BillingSectionId,
  BillingSettings
>({
  sections: BILLING_SECTIONS,
  defaultSection: 'quota',
  basePath: '/system-settings/billing',
  urlStyle: 'path',
})

export const BILLING_SECTION_IDS = billingRegistry.sectionIds
export const BILLING_DEFAULT_SECTION = billingRegistry.defaultSection
export const getBillingSectionNavItems = billingRegistry.getSectionNavItems
export const getBillingSectionContent = billingRegistry.getSectionContent
export const getBillingSectionMeta = billingRegistry.getSectionMeta
