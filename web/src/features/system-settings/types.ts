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
export type SystemOption = {
  key: string
  value: string
}

export type SystemOptionKey = string

export type SystemOptionsResponse = {
  success: boolean
  message: string
  data: SystemOption[]
}

export type UpdateOptionRequest = {
  key: string
  value: string | boolean | number
}

export type UpdateOptionResponse = {
  success: boolean
  message: string
}

export type ConfirmPaymentComplianceResponse = {
  success: boolean
  message: string
  data?: {
    confirmed: boolean
    terms_version: string
    confirmed_at: number
    confirmed_by: number
  }
}

export type SystemTaskStatus = 'pending' | 'running' | 'succeeded' | 'failed'

export type SystemTask<
  TPayload = Record<string, unknown>,
  TState = Record<string, unknown>,
  TResult = Record<string, unknown>,
> = {
  id: number
  task_id: string
  type: string
  status: SystemTaskStatus
  active_key?: string
  payload?: TPayload
  state?: TState
  result?: TResult
  error?: string
  locked_by?: string
  locked_until?: number
  created_at: number
  updated_at: number
}

export type LogCleanupTaskPayload = {
  target_timestamp: number
  batch_size: number
}

export type LogCleanupTaskState = {
  total: number
  processed: number
  progress: number
  remaining: number
}

export type LogCleanupTaskResult = {
  deleted_count: number
}

export type LogCleanupTask = SystemTask<
  LogCleanupTaskPayload,
  LogCleanupTaskState,
  LogCleanupTaskResult
>

export type SystemTaskResponse<TTask = SystemTask | null> = {
  success: boolean
  message: string
  data?: TTask
}

export type SystemTaskListResponse = {
  success: boolean
  message: string
  data?: SystemTask[]
}

export type SiteSettings = {
  Notice: string
  SystemName: string
  Logo: string
  Footer: string
  About: string
  HomePageContent: string
  ServerAddress: string
  'legal.user_agreement': string
  'legal.privacy_policy': string
  HeaderNavModules: string
  SidebarModulesAdmin: string
}

export type AuthSettings = {
  PasswordLoginEnabled: boolean
  PasswordRegisterEnabled: boolean
  EmailVerificationEnabled: boolean
  RegisterEnabled: boolean
  EmailDomainRestrictionEnabled: boolean
  EmailAliasRestrictionEnabled: boolean
  EmailDomainWhitelist: string
  EmailDomainBlocklistEnabled: boolean
  EmailDomainBlocklist: string
  RegisterIPDailyLimit: number
  ServerAddress: string
  GitHubOAuthEnabled: boolean
  GitHubClientId: string
  GitHubClientSecret: string
  'discord.enabled': boolean
  'discord.client_id': string
  'discord.client_secret': string
  'oidc.enabled': boolean
  'oidc.display_name': string
  'oidc.client_id': string
  'oidc.client_secret': string
  'oidc.well_known': string
  'oidc.authorization_endpoint': string
  'oidc.token_endpoint': string
  'oidc.user_info_endpoint': string
  TelegramOAuthEnabled: boolean
  TelegramBotToken: string
  TelegramBotName: string
  LinuxDOOAuthEnabled: boolean
  LinuxDOClientId: string
  LinuxDOClientSecret: string
  LinuxDOMinimumTrustLevel: string
  WeChatAuthEnabled: boolean
  WeChatServerAddress: string
  WeChatServerToken: string
  WeChatAccountQRCodeImageURL: string
  TurnstileCheckEnabled: boolean
  TurnstileSiteKey: string
  TurnstileSecretKey: string
  'passkey.enabled': boolean
  'passkey.rp_display_name': string
  'passkey.rp_id': string
  'passkey.origins': string
  'passkey.allow_insecure_origin': boolean
  'passkey.user_verification': 'required' | 'preferred' | 'discouraged'
  'passkey.attachment_preference': '' | 'platform' | 'cross-platform'
}

export type ContentSettings = {
  'console_setting.api_info': string
  'console_setting.announcements': string
  'console_setting.faq': string
  'console_setting.uptime_kuma_groups': string
  'console_setting.api_info_enabled': boolean
  'console_setting.announcements_enabled': boolean
  'console_setting.faq_enabled': boolean
  'console_setting.uptime_kuma_enabled': boolean
  DataExportEnabled: boolean
  DataExportDefaultTime: string
  DataExportInterval: number
  Chats: string
  DrawingEnabled: boolean
  MjNotifyEnabled: boolean
  MjAccountFilterEnabled: boolean
  MjForwardUrlEnabled: boolean
  MjModeClearEnabled: boolean
  MjActionCheckSuccessEnabled: boolean
}

export type ModelSettings = {
  'global.pass_through_request_enabled': boolean
  'global.thinking_model_blacklist': string
  'global.chat_completions_to_responses_policy': string
  'general_setting.ping_interval_enabled': boolean
  'general_setting.ping_interval_seconds': number
  'gemini.safety_settings': string
  'gemini.version_settings': string
  'gemini.supported_imagine_models': string
  'gemini.thinking_adapter_enabled': boolean
  'gemini.thinking_adapter_budget_tokens_percentage': number
  'gemini.function_call_thought_signature_enabled': boolean
  'gemini.remove_function_response_id_enabled': boolean
  'claude.model_headers_settings': string
  'claude.default_max_tokens': string
  'claude.thinking_adapter_enabled': boolean
  'claude.thinking_adapter_budget_tokens_percentage': number
  'grok.violation_deduction_enabled': boolean
  'grok.violation_deduction_amount': number
  ModelPrice: string
  ModelRatio: string
  CacheRatio: string
  CreateCacheRatio: string
  CompletionRatio: string
  ImageRatio: string
  AudioRatio: string
  AudioCompletionRatio: string
  ExposeRatioEnabled: boolean
  'billing_setting.billing_mode': string
  'billing_setting.billing_expr': string
  'tool_price_setting.prices': string
  TopupGroupRatio: string
  GroupRatio: string
  UserUsableGroups: string
  GroupGroupRatio: string
  AutoGroups: string
  MaxTokenAutoGroups: number
  DefaultUseAutoGroup: boolean
  'group_ratio_setting.group_special_usable_group': string
  RetryTimes: number
  ChannelDisableThreshold: string
  // UNIFYAPI-FORK: model-level automatic disabling.
  ChannelModelDisableMinutes: number
  ChannelModelDisableEscalateMinutes: number
  AutomaticDisableChannelEnabled: boolean
  AutomaticEnableChannelEnabled: boolean
  AutomaticDisableKeywords: string
  AutomaticDisableStatusCodes: string
  AutomaticRetryStatusCodes: string
  'monitor_setting.auto_test_channel_enabled': boolean
  'monitor_setting.auto_test_channel_minutes': number
  'monitor_setting.channel_test_mode': 'scheduled_all' | 'passive_recovery'
  'channel_affinity_setting.enabled': boolean
  'channel_affinity_setting.switch_on_success': boolean
  'channel_affinity_setting.keep_on_channel_disabled': boolean
  'channel_affinity_setting.max_entries': number
  'channel_affinity_setting.default_ttl_seconds': number
  'channel_affinity_setting.rules': string
  'model_deployment.ionet.api_key': string
  'model_deployment.ionet.enabled': boolean
}

export type BillingSettings = {
  QuotaForNewUser: number
  PreConsumedQuota: number
  QuotaForInviter: number
  QuotaForInvitee: number
  TopUpLink: string
  'general_setting.docs_link': string
  'quota_setting.enable_free_model_pre_consume': boolean
  QuotaPerUnit: number
  USDExchangeRate: number
  'general_setting.quota_display_type': string
  'general_setting.custom_currency_symbol': string
  'general_setting.custom_currency_exchange_rate': number
  DisplayInCurrencyEnabled: boolean
  DisplayTokenStatEnabled: boolean
  /** UNIFYAPI-FORK: our own accounts; their usage is cost, never revenue. */
  InternalUserIds: string
  ModelPrice: string
  ModelRatio: string
  CacheRatio: string
  CreateCacheRatio: string
  CompletionRatio: string
  ImageRatio: string
  AudioRatio: string
  AudioCompletionRatio: string
  ExposeRatioEnabled: boolean
  'billing_setting.billing_mode': string
  'billing_setting.billing_expr': string
  'tool_price_setting.prices': string
  TopupGroupRatio: string
  GroupRatio: string
  UserUsableGroups: string
  GroupGroupRatio: string
  AutoGroups: string
  MaxTokenAutoGroups: number
  DefaultUseAutoGroup: boolean
  'group_ratio_setting.group_special_usable_group': string
  PayAddress: string
  EpayId: string
  EpayKey: string
  Price: number
  MinTopUp: number
  CustomCallbackAddress: string
  PayMethods: string
  'payment_setting.amount_options': string
  'payment_setting.amount_discount': string
  'payment_setting.compliance_confirmed': boolean
  'payment_setting.compliance_terms_version': string
  'payment_setting.compliance_confirmed_at': number
  'payment_setting.compliance_confirmed_by': number
  'payment_setting.compliance_confirmed_ip': string
  StripeApiSecret: string
  StripeWebhookSecret: string
  StripePriceId: string
  StripeProductId: string
  StripeCurrencies: string
  StripeUnitPrice: number
  StripeMinTopUp: number
  StripePromotionCodesEnabled: boolean
  CreemApiKey: string
  CreemWebhookSecret: string
  CreemTestMode: boolean
  CreemProducts: string
  WaffoEnabled: boolean
  WaffoApiKey: string
  WaffoPrivateKey: string
  WaffoPublicCert: string
  WaffoSandboxPublicCert: string
  WaffoSandboxApiKey: string
  WaffoSandboxPrivateKey: string
  WaffoSandbox: boolean
  WaffoMerchantId: string
  WaffoCurrency: string
  WaffoUnitPrice: number
  WaffoMinTopUp: number
  WaffoNotifyUrl: string
  WaffoReturnUrl: string
  WaffoPayMethods: string
  WaffoPancakeMerchantID: string
  WaffoPancakePrivateKey: string
  WaffoPancakeReturnURL: string
  // Bound by the operator through the catalog flow in the admin Pancake
  // section (saved via /api/option/waffo-pancake/save).
  WaffoPancakeStoreID: string
  WaffoPancakeProductID: string
  // UNIFYAPI-FORK: Binance Pay (personal account) gateway.
  BinancePayEnabled: boolean
  BinancePayApiKey: string
  BinancePaySecretKey: string
  BinancePayReceiverId: string
  BinancePayReceiverNickname: string
  BinancePayCurrency: string
  BinancePayUnitPrice: number
  BinancePayMinTopUp: number
  BinancePayOrderTTLMinutes: number
  BinancePayDepositAddresses: string
  BinancePayRecommendForPartners: boolean
  BinancePayOverpayTolerancePercent: number
  BinancePayUSEnabled: boolean
  BinancePayUSApiKey: string
  BinancePayUSSecretKey: string
  BinancePayUSReceiverNickname: string
  BinancePayUSDepositAddresses: string
  BinancePayDepositNetworks: string
  BinancePayUSDepositNetworks: string
  'checkin_setting.enabled': boolean
  'checkin_setting.min_quota': number
  'checkin_setting.max_quota': number
}

export type OperationsSettings = {
  DefaultCollapseSidebar: boolean
  DemoSiteEnabled: boolean
  SelfUseModeEnabled: boolean
  QuotaRemindThreshold: string
  SMTPServer: string
  SMTPPort: string
  SMTPAccount: string
  SMTPFrom: string
  SMTPToken: string
  SMTPSSLEnabled: boolean
  SMTPStartTLSEnabled: boolean
  SMTPInsecureSkipVerify: boolean
  SMTPForceAuthLogin: boolean
  WorkerUrl: string
  WorkerValidKey: string
  WorkerAllowHttpImageRequestEnabled: boolean
  LogConsumeEnabled: boolean
  'performance_setting.disk_cache_enabled': boolean
  'performance_setting.disk_cache_threshold_mb': number
  'performance_setting.disk_cache_max_size_mb': number
  'performance_setting.disk_cache_path': string
  'performance_setting.monitor_enabled': boolean
  'performance_setting.monitor_cpu_threshold': number
  'performance_setting.monitor_memory_threshold': number
  'performance_setting.monitor_disk_threshold': number
  'perf_metrics_setting.enabled': boolean
  'perf_metrics_setting.flush_interval': number
  'perf_metrics_setting.bucket_time': 'hour' | 'minute' | '5min'
  'perf_metrics_setting.retention_days': number
}

export type SecuritySettings = {
  ModelRequestRateLimitEnabled: boolean
  ModelRequestRateLimitCount: number
  ModelRequestRateLimitSuccessCount: number
  ModelRequestRateLimitDurationMinutes: number
  ModelRequestRateLimitGroup: string
  // UNIFYAPI-BRAND: token allowance. Requests and tokens are different
  // dimensions -- one 200k-context call costs the same as "hello" to the
  // request counter above.
  ModelRequestTokenLimitCount: number
  ModelRequestTokenLimitGroup: string
  CheckSensitiveEnabled: boolean
  CheckSensitiveOnPromptEnabled: boolean
  SensitiveWords: string
  'fetch_setting.enable_ssrf_protection': boolean
  'fetch_setting.allow_private_ip': boolean
  'fetch_setting.domain_filter_mode': boolean
  'fetch_setting.ip_filter_mode': boolean
  'fetch_setting.domain_list': string[]
  'fetch_setting.ip_list': string[]
  'fetch_setting.allowed_ports': number[]
  'fetch_setting.apply_ip_filter_for_domain': boolean
  'token_setting.max_user_tokens': number
}

export type UpstreamChannel = {
  id: number
  name: string
  base_url: string
  status: number
  type?: number
}

export type RatioType =
  | 'model_ratio'
  | 'completion_ratio'
  | 'cache_ratio'
  | 'create_cache_ratio'
  | 'image_ratio'
  | 'audio_ratio'
  | 'audio_completion_ratio'
  | 'model_price'
  | 'billing_mode'
  | 'billing_expr'

export type RatioDifference = {
  current: number | string | null
  upstreams: Record<string, number | string | 'same'>
  confidence: Record<string, boolean>
}

export type DifferencesMap = Record<
  string,
  Partial<Record<RatioType, RatioDifference>>
>

export type UpstreamChannelsResponse = {
  success: boolean
  message: string
  data: UpstreamChannel[]
}

export type UpstreamConfig = {
  id: number
  name: string
  base_url: string
  endpoint: string
}

export type FetchUpstreamRatiosRequest = {
  upstreams: UpstreamConfig[]
  timeout: number
}

export type TestResult = {
  name: string
  status: 'success' | 'error'
  error?: string
}

export type UpstreamRatiosResponse = {
  success: boolean
  message: string
  data: {
    differences: DifferencesMap
    test_results: TestResult[]
  }
}

/*
 * UNIFYAPI-FORK: pricing baseline types.
 *
 * Prices are USD per 1M tokens -- the unit the vendors publish and the unit an
 * operator can sanity-check. Billing ratios are derived from them server-side;
 * the UI never asks anyone to reason in ratio units, which is how the
 * claude-opus-4-8 typo (0.2125 where 2.5 was meant) survived review.
 */
export type PricingBaselineGroupPrice = {
  group_ratio: number
  customer_multiplier?: number
  input_usd: number
  output_usd: number
}

export type PricingBaselineModel = {
  model: string
  vendor: string
  upstream_model?: string
  unverified: boolean
  official_input_usd: number
  official_output_usd: number
  official_cache_read_usd?: number
  official_cache_write_usd?: number
  discount: number
  model_ratio: number
  completion_ratio: number
  group_prices: Record<string, PricingBaselineGroupPrice>
}

export type PricingBaselineShadow = {
  option: string
  model: string
  baseline: number
  live: number
  reason: string
}

export type PricingBaselineResponse = {
  success: boolean
  message?: string
  data: {
    models: PricingBaselineModel[]
    group_ratios: Record<string, number>
    snapshot_date: string
    discounts: Record<string, number>
    shadows: PricingBaselineShadow[]
    shadow_warning: string
  }
}

export type UpdatePricingDiscountResponse = {
  success: boolean
  message?: string
  errors?: string[]
  markups?: string[]
}

export type GroupModelPricingModel = {
  model: string
  vendor: string
  official_input_usd: number
  official_output_usd: number
  official_cache_read_usd?: number
  official_cache_write_usd?: number
}

export type GroupModelPricingResponse = {
  success: boolean
  message?: string
  data: {
    groups: string[]
    models: GroupModelPricingModel[]
    discounts: Record<string, Record<string, number>>
    fallback_discounts: Record<string, number>
    group_ratios: Record<string, number>
  }
}

export type UpdateGroupModelPricingResponse = {
  success: boolean
  message?: string
  errors?: string[]
}

/* UNIFYAPI-FORK: the result of renaming a pricing group. */
export type RenamePricingGroupResponse = {
  success: boolean
  message?: string
  data?: {
    from: string
    to: string
    options: string[]
    rows: Record<string, number>
    warnings?: string[]
  }
}

/*
 * UNIFYAPI-FORK: the pricing groups marked as access tiers, whose logins keep
 * their own wallets. See model/unifyapi_access_tier_group.go.
 */
export type AccessTierGroupsResponse = {
  success: boolean
  message?: string
  data?: { groups?: string[] }
}

export type SetAccessTierGroupResponse = {
  success: boolean
  message?: string
  data?: {
    group: string
    access_tier: boolean
    changed: boolean
    released_wallet_tenant?: number
    groups: string[]
  }
}

/* UNIFYAPI-FORK: per-channel upstream cost types. */
export type ChannelCostRow = {
  id: number
  name: string
  status: number
  group: string
  cost_ratio: number
  configured: boolean
  vendors: string[]
  model_count: number
  uncatalogued_count: number
  uncatalogued_models?: string[]
}

export type ChannelCostResponse = {
  success: boolean
  message?: string
  data: {
    channels: ChannelCostRow[]
    note: string
  }
}

export type UpdateChannelCostResponse = {
  success: boolean
  message?: string
  errors?: string[]
}

/* UNIFYAPI-FORK: profit / reconciliation types. */
export type ReconcileGroupBy =
  | 'model'
  | 'vendor'
  | 'customer'
  | 'channel'
  | 'group'
  | 'day'

export type ReconcileParams = {
  start: string
  end: string
  group_by: ReconcileGroupBy
}

export type ReconcileLine = {
  key: string
  label: string
  requests: number
  prompt_tokens: number
  cached_tokens: number
  completion_tokens: number
  revenue_usd: number
  cost_usd: number
  margin_usd: number
  margin_pct: number
  unpriced_requests: number
  unpriced_models?: string[]
  /**
   * Usage by our own accounts (option InternalUserIds): cost only, and counted
   * in none of the fields above. Absent from servers that predate the option.
   */
  internal_requests?: number
  internal_cost_usd?: number
  net_margin_usd?: number
  internal_unpriced_requests?: number
  internal_unpriced_models?: string[]
}

export type ReconcileReport = {
  group_by: ReconcileGroupBy
  /** Null from servers that encode a period with no usage as null. */
  lines: ReconcileLine[] | null
  total: ReconcileLine
  loss_makers?: ReconcileLine[]
}

export type ReconcileResponse = {
  success: boolean
  message?: string
  warning?: string
  data: ReconcileReport
  cost_basis: {
    description: string
    snapshot_date: string
    channel_cost_ratios: Record<string, number>
    unconfigured_channel: string
  }
}

export type ReconcileAlert = {
  severity: 'critical' | 'warning'
  kind: string
  subject: string
  detail: string
  action: string
  revenue_usd: number
  cost_usd: number
  margin_usd: number
  margin_pct: number
}

export type ReconcileSnapshotRow = {
  id: number
  group_by: string
  period_start: string
  period_end: string
  revenue_usd: number
  cost_usd: number
  margin_usd: number
  margin_pct: number
  /** Our own use; cost_usd + this is what the suppliers charge. */
  internal_cost_usd?: number
  net_margin_usd?: number
  critical_alerts: number
  warning_alerts: number
  alerts: ReconcileAlert[] | null
  created_at: number
}

export type ReconcileSnapshotsResponse = {
  success: boolean
  message?: string
  data: ReconcileSnapshotRow[]
}

/*
 * UNIFYAPI-FORK: settlement -- billing a customer, and paying an upstream.
 *
 * The two directions are asymmetric on purpose. A customer statement's amount
 * is read from the consume-log ledger, so it is defensible line by line. A
 * vendor statement's amount is modelled from token counts, so it is a claim to
 * be checked against the invoice that arrives. See service/statement.go.
 */
export type StatementKind = 'customer' | 'vendor'

export type StatementLine = {
  model: string
  channel_id?: number
  channel_name?: string
  channel_base_url?: string
  cost_ratio?: number
  requests: number
  prompt_tokens: number
  cached_tokens: number
  completion_tokens: number
  amount_usd: number
  /** Vendor side only: this model has no catalog price, so it billed nothing. */
  unpriced?: boolean
}

/** One login's share of a customer statement. Keyed on the log's user id, so a
 *  login deleted since still appears -- its spend was still the customer's. */
export type StatementUserLine = {
  user_id: number
  username: string
  requests: number
  prompt_tokens: number
  cached_tokens: number
  completion_tokens: number
  amount_usd: number
}

/** One login's receipts on a customer statement: gateway top-ups plus operator grants. */
export type StatementFundingLine = {
  user_id: number
  username: string
  orders: number
  grants: number
  credited_usd: number
}

export type Statement = {
  kind: StatementKind
  counterparty: string
  label: string
  group?: string
  period_start: string
  period_end: string
  lines: StatementLine[]
  /** Customer side only: the same total broken down by login. */
  users?: StatementUserLine[]
  /** Customer side only: what the customer's logins paid in this period, by login. */
  funding?: StatementFundingLine[]
  funded_usd?: number
  funding_to_date?: StatementFundingLine[]
  funded_to_date_usd?: number
  requests: number
  prompt_tokens: number
  cached_tokens: number
  completion_tokens: number
  amount_usd: number
  unpriced_requests: number
  unpriced_models?: string[]
}

export type SettlementStatus = 'issued' | 'settled' | 'void' | 'superseded'

export type SettlementRecord = {
  id: number
  kind: StatementKind
  counterparty: string
  label: string
  period_start: string
  period_end: string
  amount_usd: number
  invoiced_usd: number
  /** Distinguishes "their invoice says zero" from "no invoice entered yet". */
  invoice_recorded: boolean
  status: SettlementStatus
  note: string
  statement_json: string
  pricing_snapshot_date: string
  created_at: number
  updated_at: number
  revision: number
  supersedes_ids?: number[]
  superseded_by_id?: number
  replacement_reason?: string
  replacement_compliance_confirmed?: boolean
}

export type SettlementRow = {
  statement: Statement
  settlement?: SettlementRecord
  /** Older per-user/group invoices whose usage now belongs to this Pricing Group. */
  legacy_settlements?: SettlementRecord[]
  /** Replaced frozen documents retained in the current invoice's audit chain. */
  superseded_settlements?: SettlementRecord[]
  /** Active legacy invoices must be voided before issuing the grouped replacement. */
  issuance_blocked?: boolean
  /** Frozen line items that were actually issued; statement remains the live comparison. */
  issued_statement?: Statement
  /** Live minus frozen: non-zero means pricing moved after this was issued. */
  drift_usd?: number
  variance_usd?: number
  variance_pct?: number
}

export type SettlementTotals = {
  counterparties: number
  requests: number
  amount_usd: number
  unpriced_requests: number
}

export type SettlementResponse = {
  success: boolean
  message?: string
  warning?: string
  data: {
    kind: StatementKind
    period_start: string
    period_end: string
    rows: SettlementRow[]
    totals: SettlementTotals
    orphaned?: SettlementRecord[]
  }
  cost_basis?: {
    description: string
    snapshot_date: string
    channel_cost_ratios: Record<string, number>
  }
}

export type IssueSettlementParams = {
  kind: StatementKind
  counterparty: string
  start: string
  end: string
  invoiced_usd?: number
  invoice_recorded?: boolean
  status?: SettlementStatus
  note?: string
  replace_existing?: boolean
  replacement_reason?: string
  replacement_compliance_confirmed?: boolean
}

/*
 * UNIFYAPI-FORK: admin-added model prices.
 *
 * These merge ON TOP of the compiled catalog rather than replacing it, which is
 * the difference between this and the raw-ratio editor it replaced. Prices are
 * USD per 1M tokens, like the catalog — never ratios.
 */
export type ExtraModelRow = {
  model: string
  vendor?: string
  note?: string
  input_usd: number
  output_usd: number
  cache_read_usd?: number
  cache_write_usd?: number
  /** The vendor's price past a context-length threshold, when it has one. */
  context_tier?: ExtraModelContextTier
  /** Effective billing values, so the screen never re-derives what the server knows. */
  discount: number
  model_ratio: number
  completion_ratio: number
}

/** ExtraModelContextTier mirrors ContextTier in
 *  setting/ratio_setting/unifyapi_billing_expr.go: prices in USD per 1M tokens
 *  that apply once the input is longer than threshold_tokens. */
export type ExtraModelContextTier = {
  threshold_tokens: number
  input_usd: number
  output_usd: number
  cache_read_usd?: number
  cache_write_usd?: number
  cache_write_1h_usd?: number
}

/** ExtraModelDraft is the form's shape: strings, because a half-typed number is
 *  not a number and coercing it early loses what the user actually typed. */
export type ExtraModelDraft = {
  model: string
  input_usd: string
  output_usd: string
  cache_read_usd: string
  cache_write_usd: string
  /** Long-context tier. All blank means the model has none. */
  tier_threshold_tokens: string
  tier_input_usd: string
  tier_output_usd: string
  tier_cache_read_usd: string
  tier_cache_write_usd: string
  vendor: string
  note: string
}

export type ExtraModelsResponse = {
  success: boolean
  message?: string
  data: {
    models: ExtraModelRow[]
    /** Names the form must refuse to shadow — the same rule the server enforces. */
    catalogued_models: string[]
    note: string
  }
}

export type UpdateExtraModelsResponse = {
  success: boolean
  message?: string
  errors?: string[]
}

/** One provider's published price for a model, from models.dev. */
export type ModelPriceCandidate = {
  provider: string
  model: string
  input_usd: number
  output_usd: number
  cache_read_usd?: number
  cache_write_usd?: number
  /** Listed under a vendor the compiled catalog already sources prices from. */
  first_party: boolean
}

export type ModelPriceLookupResponse = {
  success: boolean
  message?: string
  note?: string
  data?: { candidates: ModelPriceCandidate[] }
}
