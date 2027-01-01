package model

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
)

type Option struct {
	Key   string `json:"key" gorm:"primaryKey"`
	Value string `json:"value"`
}

func AllOption() ([]*Option, error) {
	var options []*Option
	var err error
	err = DB.Find(&options).Error
	return options, err
}

func InitOptionMap() {
	common.OptionMapRWMutex.Lock()
	common.OptionMap = make(map[string]string)

	// 添加原有的系统配置
	common.OptionMap["FileUploadPermission"] = strconv.Itoa(common.FileUploadPermission)
	common.OptionMap["FileDownloadPermission"] = strconv.Itoa(common.FileDownloadPermission)
	common.OptionMap["ImageUploadPermission"] = strconv.Itoa(common.ImageUploadPermission)
	common.OptionMap["ImageDownloadPermission"] = strconv.Itoa(common.ImageDownloadPermission)
	common.OptionMap["PasswordLoginEnabled"] = strconv.FormatBool(common.PasswordLoginEnabled)
	common.OptionMap["PasswordRegisterEnabled"] = strconv.FormatBool(common.PasswordRegisterEnabled)
	common.OptionMap["EmailVerificationEnabled"] = strconv.FormatBool(common.EmailVerificationEnabled)
	common.OptionMap["GitHubOAuthEnabled"] = strconv.FormatBool(common.GitHubOAuthEnabled)
	common.OptionMap["LinuxDOOAuthEnabled"] = strconv.FormatBool(common.LinuxDOOAuthEnabled)
	common.OptionMap["TelegramOAuthEnabled"] = strconv.FormatBool(common.TelegramOAuthEnabled)
	common.OptionMap["WeChatAuthEnabled"] = strconv.FormatBool(common.WeChatAuthEnabled)
	common.OptionMap["TurnstileCheckEnabled"] = strconv.FormatBool(common.TurnstileCheckEnabled)
	common.OptionMap["RegisterEnabled"] = strconv.FormatBool(common.RegisterEnabled)
	common.OptionMap["AutomaticDisableChannelEnabled"] = strconv.FormatBool(common.AutomaticDisableChannelEnabled)
	common.OptionMap["AutomaticEnableChannelEnabled"] = strconv.FormatBool(common.AutomaticEnableChannelEnabled)
	common.OptionMap["LogConsumeEnabled"] = strconv.FormatBool(common.LogConsumeEnabled)
	common.OptionMap["DisplayInCurrencyEnabled"] = strconv.FormatBool(common.DisplayInCurrencyEnabled)
	common.OptionMap["DisplayTokenStatEnabled"] = strconv.FormatBool(common.DisplayTokenStatEnabled)
	common.OptionMap["DrawingEnabled"] = strconv.FormatBool(common.DrawingEnabled)
	common.OptionMap["TaskEnabled"] = strconv.FormatBool(common.TaskEnabled)
	common.OptionMap["DataExportEnabled"] = strconv.FormatBool(common.DataExportEnabled)
	common.OptionMap["ChannelDisableThreshold"] = strconv.FormatFloat(common.ChannelDisableThreshold, 'f', -1, 64)
	// UNIFYAPI-FORK: model-level automatic disabling; see
	// setting/operation_setting/unifyapi_channel_model_disable.go.
	common.OptionMap["ChannelModelDisableMinutes"] = strconv.Itoa(operation_setting.ChannelModelDisableMinutes)
	common.OptionMap["ChannelModelDisableEscalateMinutes"] = strconv.Itoa(operation_setting.ChannelModelDisableEscalateMinutes)
	common.OptionMap["EmailDomainRestrictionEnabled"] = strconv.FormatBool(common.EmailDomainRestrictionEnabled)
	common.OptionMap["EmailAliasRestrictionEnabled"] = strconv.FormatBool(common.EmailAliasRestrictionEnabled)
	common.OptionMap["EmailDomainWhitelist"] = strings.Join(common.EmailDomainWhitelist, ",")
	common.OptionMap["EmailDomainBlocklistEnabled"] = strconv.FormatBool(common.EmailDomainBlocklistEnabled)
	common.OptionMap["EmailDomainBlocklist"] = strings.Join(common.EmailDomainBlocklist, "\n")
	common.OptionMap["RegisterIPDailyLimit"] = strconv.Itoa(common.RegisterIPDailyLimit)
	common.OptionMap["SMTPServer"] = ""
	common.OptionMap["SMTPFrom"] = ""
	common.OptionMap["SMTPPort"] = strconv.Itoa(common.SMTPPort)
	common.OptionMap["SMTPAccount"] = ""
	common.OptionMap["SMTPToken"] = ""
	common.OptionMap["SMTPSSLEnabled"] = strconv.FormatBool(common.SMTPSSLEnabled)
	common.OptionMap["SMTPStartTLSEnabled"] = strconv.FormatBool(common.SMTPStartTLSEnabled)
	common.OptionMap["SMTPInsecureSkipVerify"] = strconv.FormatBool(common.SMTPInsecureSkipVerify)
	common.OptionMap["SMTPForceAuthLogin"] = strconv.FormatBool(common.SMTPForceAuthLogin)
	common.OptionMap["Notice"] = ""
	common.OptionMap["About"] = ""
	common.OptionMap["HomePageContent"] = ""
	common.OptionMap["Footer"] = common.Footer
	common.OptionMap["SystemName"] = common.SystemName
	common.OptionMap["Logo"] = common.Logo
	common.OptionMap["ServerAddress"] = ""
	common.OptionMap["WorkerUrl"] = system_setting.WorkerUrl
	common.OptionMap["WorkerValidKey"] = system_setting.WorkerValidKey
	common.OptionMap["WorkerAllowHttpImageRequestEnabled"] = strconv.FormatBool(system_setting.WorkerAllowHttpImageRequestEnabled)
	common.OptionMap["PayAddress"] = ""
	common.OptionMap["CustomCallbackAddress"] = ""
	common.OptionMap["EpayId"] = ""
	common.OptionMap["EpayKey"] = ""
	common.OptionMap["Price"] = strconv.FormatFloat(operation_setting.Price, 'f', -1, 64)
	common.OptionMap["USDExchangeRate"] = strconv.FormatFloat(operation_setting.USDExchangeRate, 'f', -1, 64)
	common.OptionMap["MinTopUp"] = strconv.Itoa(operation_setting.MinTopUp)
	common.OptionMap["StripeMinTopUp"] = strconv.Itoa(setting.StripeMinTopUp)
	common.OptionMap["StripeApiSecret"] = setting.StripeApiSecret
	common.OptionMap["StripeWebhookSecret"] = setting.StripeWebhookSecret
	common.OptionMap["StripePriceId"] = setting.StripePriceId
	common.OptionMap["StripeCurrencies"] = setting.StripeCurrencies
	common.OptionMap["StripeEstimateMargin"] = strconv.FormatFloat(setting.StripeEstimateMargin, 'f', -1, 64)
	common.OptionMap["StripeUnitPrice"] = strconv.FormatFloat(setting.StripeUnitPrice, 'f', -1, 64)
	common.OptionMap["StripePromotionCodesEnabled"] = strconv.FormatBool(setting.StripePromotionCodesEnabled)
	common.OptionMap["CreemApiKey"] = setting.CreemApiKey
	common.OptionMap["CreemProducts"] = setting.CreemProducts
	common.OptionMap["CreemTestMode"] = strconv.FormatBool(setting.CreemTestMode)
	common.OptionMap["CreemWebhookSecret"] = setting.CreemWebhookSecret
	common.OptionMap["WaffoEnabled"] = strconv.FormatBool(setting.WaffoEnabled)
	common.OptionMap["WaffoApiKey"] = setting.WaffoApiKey
	common.OptionMap["WaffoPrivateKey"] = setting.WaffoPrivateKey
	common.OptionMap["WaffoPublicCert"] = setting.WaffoPublicCert
	common.OptionMap["WaffoSandboxPublicCert"] = setting.WaffoSandboxPublicCert
	common.OptionMap["WaffoSandboxApiKey"] = setting.WaffoSandboxApiKey
	common.OptionMap["WaffoSandboxPrivateKey"] = setting.WaffoSandboxPrivateKey
	common.OptionMap["WaffoSandbox"] = strconv.FormatBool(setting.WaffoSandbox)
	common.OptionMap["WaffoMerchantId"] = setting.WaffoMerchantId
	common.OptionMap["WaffoNotifyUrl"] = setting.WaffoNotifyUrl
	common.OptionMap["WaffoReturnUrl"] = setting.WaffoReturnUrl
	common.OptionMap["WaffoSubscriptionReturnUrl"] = setting.WaffoSubscriptionReturnUrl
	common.OptionMap["WaffoCurrency"] = setting.WaffoCurrency
	common.OptionMap["WaffoUnitPrice"] = strconv.FormatFloat(setting.WaffoUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoMinTopUp"] = strconv.Itoa(setting.WaffoMinTopUp)
	common.OptionMap["WaffoPayMethods"] = setting.WaffoPayMethods2JsonString()
	common.OptionMap["WaffoPancakeMerchantID"] = setting.WaffoPancakeMerchantID
	common.OptionMap["WaffoPancakePrivateKey"] = setting.WaffoPancakePrivateKey
	common.OptionMap["WaffoPancakeReturnURL"] = setting.WaffoPancakeReturnURL
	common.OptionMap["WaffoPancakeUnitPrice"] = strconv.FormatFloat(setting.WaffoPancakeUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoPancakeMinTopUp"] = strconv.Itoa(setting.WaffoPancakeMinTopUp)
	common.OptionMap["WaffoPancakeStoreID"] = setting.WaffoPancakeStoreID
	common.OptionMap["WaffoPancakeProductID"] = setting.WaffoPancakeProductID
	// UNIFYAPI-FORK: Binance Pay (personal account) gateway.
	common.OptionMap["BinancePayEnabled"] = strconv.FormatBool(setting.BinancePayEnabled)
	common.OptionMap["BinancePayApiKey"] = setting.BinancePayApiKey
	common.OptionMap["BinancePaySecretKey"] = setting.BinancePaySecretKey
	common.OptionMap["BinancePayReceiverId"] = setting.BinancePayReceiverId
	common.OptionMap["BinancePayReceiverNickname"] = setting.BinancePayReceiverNickname
	common.OptionMap["BinancePayCurrency"] = setting.BinancePayCurrency
	common.OptionMap["BinancePayUnitPrice"] = strconv.FormatFloat(setting.BinancePayUnitPrice, 'f', -1, 64)
	common.OptionMap["BinancePayMinTopUp"] = strconv.Itoa(setting.BinancePayMinTopUp)
	common.OptionMap["BinancePayOrderTTLMinutes"] = strconv.Itoa(setting.BinancePayOrderTTLMinutes)
	common.OptionMap["BinancePayDepositAddresses"] = setting.BinancePayDepositAddresses
	common.OptionMap["BinancePayRecommendForPartners"] = strconv.FormatBool(setting.BinancePayRecommendForPartners)
	common.OptionMap["BinancePayOverpayTolerancePercent"] = strconv.FormatFloat(setting.BinancePayOverpayTolerancePercent, 'f', -1, 64)
	common.OptionMap["BinancePayUSEnabled"] = strconv.FormatBool(setting.BinancePayUSEnabled)
	common.OptionMap["BinancePayUSApiKey"] = setting.BinancePayUSApiKey
	common.OptionMap["BinancePayUSSecretKey"] = setting.BinancePayUSSecretKey
	common.OptionMap["BinancePayUSReceiverNickname"] = setting.BinancePayUSReceiverNickname
	common.OptionMap["BinancePayUSDepositAddresses"] = setting.BinancePayUSDepositAddresses
	common.OptionMap["BinancePayDepositNetworks"] = setting.BinancePayDepositNetworks
	common.OptionMap["BinancePayUSDepositNetworks"] = setting.BinancePayUSDepositNetworks
	common.OptionMap["TopupGroupRatio"] = common.TopupGroupRatio2JSONString()
	common.OptionMap["Chats"] = setting.Chats2JsonString()
	common.OptionMap["AutoGroups"] = setting.AutoGroups2JsonString()
	common.OptionMap["DefaultUseAutoGroup"] = strconv.FormatBool(setting.DefaultUseAutoGroup)
	common.OptionMap["MaxTokenAutoGroups"] = strconv.Itoa(setting.GetMaxTokenAutoGroups())
	common.OptionMap["PayMethods"] = operation_setting.PayMethods2JsonString()
	common.OptionMap["GitHubClientId"] = ""
	common.OptionMap["GitHubClientSecret"] = ""
	common.OptionMap["TelegramBotToken"] = ""
	common.OptionMap["TelegramBotName"] = ""
	common.OptionMap["WeChatServerAddress"] = ""
	common.OptionMap["WeChatServerToken"] = ""
	common.OptionMap["WeChatAccountQRCodeImageURL"] = ""
	common.OptionMap["TurnstileSiteKey"] = ""
	common.OptionMap["TurnstileSecretKey"] = ""
	common.OptionMap["QuotaForNewUser"] = strconv.Itoa(common.QuotaForNewUser)
	common.OptionMap["QuotaForInviter"] = strconv.Itoa(common.QuotaForInviter)
	common.OptionMap["QuotaForInvitee"] = strconv.Itoa(common.QuotaForInvitee)
	common.OptionMap["QuotaRemindThreshold"] = strconv.Itoa(common.QuotaRemindThreshold)
	common.OptionMap["PreConsumedQuota"] = strconv.Itoa(common.PreConsumedQuota)
	common.OptionMap["ModelRequestRateLimitCount"] = strconv.Itoa(setting.ModelRequestRateLimitCount)
	common.OptionMap["ModelRequestRateLimitDurationMinutes"] = strconv.Itoa(setting.ModelRequestRateLimitDurationMinutes)
	common.OptionMap["ModelRequestRateLimitSuccessCount"] = strconv.Itoa(setting.ModelRequestRateLimitSuccessCount)
	common.OptionMap["ModelRequestRateLimitGroup"] = setting.ModelRequestRateLimitGroup2JSONString()
	// UNIFYAPI-FORK: per-customer TOKEN allowance. The request-count limiter
	// above cannot distinguish a 200k-token context from "hello"; this can.
	common.OptionMap["ModelRequestTokenLimitCount"] = strconv.Itoa(setting.ModelRequestTokenLimitCount)
	common.OptionMap["ModelRequestTokenLimitGroup"] = setting.ModelRequestTokenLimitGroup2JSONString()
	// UNIFYAPI-FORK: per-model customer discount. Kept separate from ModelRatio
	// so the baseline can stay at the vendors' official prices -- see
	// setting/ratio_setting/unifyapi_discount.go.
	common.OptionMap["ModelDiscount"] = ratio_setting.ModelDiscount2JSONString()
	// UNIFYAPI-FORK: negotiated final price multiplier per customer group and
	// model. Unlike GroupGroupRatio this keys directly by model and never needs
	// a fake pricing group for every model.
	common.OptionMap["GroupModelDiscount"] = ratio_setting.GroupModelDiscount2JSONString()
	// UNIFYAPI-FORK: what our upstream charges us, per channel. Reconciliation
	// only -- never customer billing.
	common.OptionMap["ChannelCostRatio"] = ratio_setting.ChannelCostRatio2JSONString()
	// UNIFYAPI-FORK: our own accounts, whose usage is cost and never revenue.
	// Reporting only. See setting/operation_setting/unifyapi_internal_users.go.
	common.OptionMap[operation_setting.InternalUserIdsOptionKey] = ""
	// UNIFYAPI-FORK: posted terms on which we buy vendor credits from suppliers.
	common.OptionMap["CreditSupplyTerms"] = CreditSupplyTerms2JSONString()
	common.OptionMap["ModelRatio"] = ratio_setting.ModelRatio2JSONString()
	common.OptionMap["ModelPrice"] = ratio_setting.ModelPrice2JSONString()
	common.OptionMap["CacheRatio"] = ratio_setting.CacheRatio2JSONString()
	common.OptionMap["CreateCacheRatio"] = ratio_setting.CreateCacheRatio2JSONString()
	common.OptionMap["GroupRatio"] = ratio_setting.GroupRatio2JSONString()
	common.OptionMap["GroupGroupRatio"] = ratio_setting.GroupGroupRatio2JSONString()
	common.OptionMap["UserUsableGroups"] = setting.UserUsableGroups2JSONString()
	common.OptionMap["CompletionRatio"] = ratio_setting.CompletionRatio2JSONString()
	common.OptionMap["ImageRatio"] = ratio_setting.ImageRatio2JSONString()
	common.OptionMap["AudioRatio"] = ratio_setting.AudioRatio2JSONString()
	common.OptionMap["AudioCompletionRatio"] = ratio_setting.AudioCompletionRatio2JSONString()
	common.OptionMap["TopUpLink"] = common.TopUpLink
	//common.OptionMap["ChatLink"] = common.ChatLink
	//common.OptionMap["ChatLink2"] = common.ChatLink2
	common.OptionMap["QuotaPerUnit"] = strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64)
	common.OptionMap["RetryTimes"] = strconv.Itoa(common.RetryTimes)
	// UNIFYAPI-FORK: see controller/unifyapi_log_retention_task.go
	common.OptionMap[common.LogRetentionDaysOptionKey] = strconv.Itoa(common.LogRetentionDays)
	// UNIFYAPI-FORK: shadow balance ledger, off by default; see unifyapi_balance_ledger.go
	common.OptionMap[BalanceLedgerOptionKey] = "false"
	common.OptionMap["DataExportInterval"] = strconv.Itoa(common.DataExportInterval)
	common.OptionMap["DataExportDefaultTime"] = common.DataExportDefaultTime
	common.OptionMap["DefaultCollapseSidebar"] = strconv.FormatBool(common.DefaultCollapseSidebar)
	common.OptionMap["MjNotifyEnabled"] = strconv.FormatBool(setting.MjNotifyEnabled)
	common.OptionMap["MjAccountFilterEnabled"] = strconv.FormatBool(setting.MjAccountFilterEnabled)
	common.OptionMap["MjModeClearEnabled"] = strconv.FormatBool(setting.MjModeClearEnabled)
	common.OptionMap["MjForwardUrlEnabled"] = strconv.FormatBool(setting.MjForwardUrlEnabled)
	common.OptionMap["MjActionCheckSuccessEnabled"] = strconv.FormatBool(setting.MjActionCheckSuccessEnabled)
	common.OptionMap["CheckSensitiveEnabled"] = strconv.FormatBool(setting.CheckSensitiveEnabled)
	common.OptionMap["DemoSiteEnabled"] = strconv.FormatBool(operation_setting.DemoSiteEnabled)
	common.OptionMap["SelfUseModeEnabled"] = strconv.FormatBool(operation_setting.SelfUseModeEnabled)
	common.OptionMap["ModelRequestRateLimitEnabled"] = strconv.FormatBool(setting.ModelRequestRateLimitEnabled)
	common.OptionMap["CheckSensitiveOnPromptEnabled"] = strconv.FormatBool(setting.CheckSensitiveOnPromptEnabled)
	common.OptionMap["StopOnSensitiveEnabled"] = strconv.FormatBool(setting.StopOnSensitiveEnabled)
	common.OptionMap["SensitiveWords"] = setting.SensitiveWordsToString()
	common.OptionMap["StreamCacheQueueLength"] = strconv.Itoa(setting.StreamCacheQueueLength)
	common.OptionMap["AutomaticDisableKeywords"] = operation_setting.AutomaticDisableKeywordsToString()
	common.OptionMap["AutomaticDisableStatusCodes"] = operation_setting.AutomaticDisableStatusCodesToString()
	common.OptionMap["AutomaticRetryStatusCodes"] = operation_setting.AutomaticRetryStatusCodesToString()
	common.OptionMap["ExposeRatioEnabled"] = strconv.FormatBool(ratio_setting.IsExposeRatioEnabled())

	// UNIFYAPI-FORK: retry backoff, circuit breaker and surge protection.
	// See setting/operation_setting/unifyapi_resilience.go.
	for k, v := range operation_setting.ResilienceOptionDefaults() {
		common.OptionMap[k] = v
	}

	// 自动添加所有注册的模型配置
	modelConfigs := config.GlobalConfig.ExportAllConfigs()
	for k, v := range modelConfigs {
		common.OptionMap[k] = v
	}

	common.OptionMapRWMutex.Unlock()
	loadOptionsFromDatabase()
}

func loadOptionsFromDatabase() {
	options, _ := AllOption()
	// UNIFYAPI-FORK: customer prices are checked against the catalogue as they
	// load, and the catalogue includes ExtraModelPricing. Rows come back in
	// whatever order the database likes, so when GroupModelDiscount came
	// first every customer price for an admin-added model was dropped on boot
	// and only reappeared at the next sync. Applying it last makes the order
	// irrelevant.
	sort.SliceStable(options, func(i, j int) bool {
		return options[i].Key != "GroupModelDiscount" && options[j].Key == "GroupModelDiscount"
	})
	for _, option := range options {
		value := option.Value
		// UNIFYAPI-FORK: a customer price naming a model that has since been
		// delisted is a stale reference, and validation is all-or-nothing --
		// so one such row rejected the ENTIRE customer price table, here, on
		// every sync and every boot. Measured on staging while delisting one
		// model: default_group_model_ratio went from 52 of 52 models to 0 and
		// stayed there, and because the relay reads the same map, every
		// customer with a negotiated price would have fallen back to their
		// group ratio.
		//
		// Saving such a row is still refused (UpdateGroupModelDiscountByJSONString
		// validates); what changes is that READING the table no longer throws
		// the good rows away with the stale one.
		value, ok := storedOptionValueForMemory(option.Key, value)
		if !ok {
			continue
		}
		err := updateOptionMap(option.Key, value)
		if err != nil {
			common.SysLog("failed to update option map: " + err.Error())
		}
	}
}

// UNIFYAPI-FORK: storedOptionValueForMemory is the form of a stored option
// that may be published into memory, and false when it must be left out.
// Shared by the reload above and by a pricing group rename, which publishes
// the values it has just written without waiting for the next sync.
func storedOptionValueForMemory(key, value string) (string, bool) {
	if key != "GroupModelDiscount" {
		return value, true
	}
	cleaned, dropped, err := ratio_setting.SanitizeGroupModelDiscountJSON(value)
	if err != nil {
		common.SysLog("customer model prices: unreadable, leaving the loaded table alone: " + err.Error())
		return "", false
	}
	if len(dropped) > 0 {
		common.SysLog(fmt.Sprintf(
			"customer model prices: ignoring %d entr(ies) naming delisted models: %s",
			len(dropped), strings.Join(dropped, ", ")))
	}
	return cleaned, true
}

func SyncOptions(frequency int) {
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		common.SysLog("syncing options from database")
		loadOptionsFromDatabase()
	}
}

func validateOptionValue(key string, value string) error {
	return validateOptionValueWithDB(DB, key, value)
}

func validateOptionValueWithDB(db *gorm.DB, key string, value string) error {
	if key == operation_setting.ToolPriceOptionKey {
		return operation_setting.ValidateToolPricesJSON(value)
	}
	if key == "MaxTokenAutoGroups" {
		return setting.ValidateMaxTokenAutoGroups(value)
	}
	// UNIFYAPI-FORK: the Upstream health alert rules; a bad value would
	// otherwise fall back to the defaults silently.
	if key == UpstreamHealthAlertRulesOptionKey {
		_, err := ParseUpstreamHealthAlertRules(value)
		return err
	}
	// UNIFYAPI-FORK: the contract SLA's operator-kept exclusions and
	// calendar. See unifyapi_sla_contract_exclusions.go.
	if handled, err := ValidateSLAContractOption(key, value); handled {
		return err
	}
	// UNIFYAPI-FORK: 0 or at least 30 days.
	if key == common.LogRetentionDaysOptionKey {
		_, err := common.ParseLogRetentionDays(value)
		return err
	}
	// UNIFYAPI-FORK: a mistyped id would count our own usage as profit.
	if key == operation_setting.InternalUserIdsOptionKey {
		_, err := operation_setting.ParseInternalUserIds(value)
		return err
	}
	if key == "RegisterIPDailyLimit" {
		if limit, err := strconv.Atoi(strings.TrimSpace(value)); err != nil || limit < 0 {
			return fmt.Errorf("RegisterIPDailyLimit must be a non-negative integer, got %q", value)
		}
	}
	// UNIFYAPI-FORK: the access tier list is changed one group at a time, by
	// the operation that checks what the change would do to wallets. A plain
	// option save would skip that. See unifyapi_access_tier_group.go.
	if key == AccessTierGroupsOptionKey {
		return fmt.Errorf("%s is not saved as an option: mark or un-mark a group as an access tier in Group Pricing", key)
	}
	if key == "GroupRatio" {
		var values map[string]float64
		if err := common.Unmarshal([]byte(value), &values); err != nil {
			return err
		}
		groups := make(map[string]struct{}, len(values))
		for group := range values {
			groups[group] = struct{}{}
		}
		if db == nil {
			return nil
		}
		if db.Migrator().HasTable(&PartnershipProgram{}) {
			if err := validateActivePartnershipGroups(db, groups); err != nil {
				return err
			}
		}
		// UNIFYAPI-FORK: a group that logins, keys, a balance or a channel
		// exclusion still depend on cannot be dropped from Group Pricing.
		return protectPricingGroupsInUse(db, groups)
	}
	return nil
}

func UpdateOption(key string, value string) error {
	return updateOptionAs(key, value, "")
}

func updateOptionAs(key string, value string, actor string) error {
	if err := validateOptionValue(key, value); err != nil {
		return err
	}
	// UNIFYAPI-FORK: snapshot a billing key before it is overwritten. Every
	// pricing map here is replace-not-merge, so a save does not edit the old
	// value -- it destroys it. See model/pricing_config_history.go.
	snapshotBillingKeyBeforeWrite(key, value, actor, "update-option")
	if key == "GroupRatio" {
		if err := DB.Transaction(func(tx *gorm.DB) error {
			return withPartnershipGroupIntegrityLock(tx, func(tx *gorm.DB) error {
				if err := validateOptionValueWithDB(tx, key, value); err != nil {
					return err
				}
				return saveOptionValue(tx, key, value)
			})
		}); err != nil {
			return err
		}
	} else if err := saveOptionValue(DB, key, value); err != nil {
		return err
	}
	// Update OptionMap
	return updateOptionMap(key, value)
}

func saveOptionValue(db *gorm.DB, key string, value string) error {
	option := Option{Key: key}
	// https://gorm.io/docs/update.html#Save-All-Fields
	if err := db.FirstOrCreate(&option, Option{Key: key}).Error; err != nil {
		return err
	}
	option.Value = value
	// Save is a combination function.
	// If save value does not contain primary key, it will execute Create,
	// otherwise it will execute Update (with all fields).
	return db.Save(&option).Error
}

// UpdateOptionsBulk persists multiple key/value pairs in a single database
// transaction, then dispatches them through updateOptionMap in one pass. If
// any DB write fails the whole transaction rolls back and no in-memory state
// is touched — safe for callers that must commit a set of related options
// atomically (e.g. payment gateway binding).
func UpdateOptionsBulk(values map[string]string) error {
	return UpdateOptionsBulkAs(values, "")
}

// UpdateOptionsBulkAs is the attributed bulk equivalent of UpdateOptionAs.
// Actor is a plain argument so concurrent admin requests can never overwrite
// request-scoped attribution through package-global state.
func UpdateOptionsBulkAs(values map[string]string, actor string) error {
	if len(values) == 0 {
		return nil
	}
	for key, value := range values {
		if err := validateOptionValue(key, value); err != nil {
			return err
		}
	}
	// UNIFYAPI-FORK: same guard as UpdateOption. Taken before the transaction
	// rather than inside it, so a snapshot is never rolled back with the write
	// it was protecting -- an extra history row costs nothing, a missing one
	// costs the operator their configuration.
	for key, value := range values {
		snapshotBillingKeyBeforeWrite(key, value, actor, "update-options-bulk")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if groupRatio, ok := values["GroupRatio"]; ok {
			if err := withPartnershipGroupIntegrityLock(tx, func(tx *gorm.DB) error {
				return validateOptionValueWithDB(tx, "GroupRatio", groupRatio)
			}); err != nil {
				return err
			}
		}
		for k, v := range values {
			if err := saveOptionValue(tx, k, v); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for k, v := range values {
		if err := updateOptionMap(k, v); err != nil {
			return err
		}
	}
	return nil
}

// snapshotBillingKeyBeforeWrite records the value a billing key is about to
// lose. Reads the in-memory OptionMap rather than the database because that is
// what the running process is actually billing from; if the two ever disagree,
// the one customers were charged against is the one worth keeping.
func snapshotBillingKeyBeforeWrite(key, newValue, actor, reason string) {
	if !IsBillingConfigKey(key) {
		return
	}
	common.OptionMapRWMutex.RLock()
	previous := common.OptionMap[key]
	common.OptionMapRWMutex.RUnlock()
	RecordPricingConfigChange(key, previous, newValue, actor, reason)
}

// UpdateOptionAs is UpdateOption with an attributed actor, for callers that
// have a request context. The model layer cannot see who is asking, and
// guessing would be worse than admitting it: a history row blaming the wrong
// person is harder to unpick than one that says "unknown".
func UpdateOptionAs(key, value, actor string) error {
	return updateOptionAs(key, value, actor)
}

// updateOptionMap publishes a saved option into memory. Group Pricing is the
// one key with a side effect outside the option maps: a new pricing group must
// be able to route through every channel, so its ability rows are added once
// the map is published. That runs after the option lock is released, because
// it writes to the database and rebuilds the channel cache.
func updateOptionMap(key string, value string) error {
	if err := updateOptionMapLocked(key, value); err != nil {
		return err
	}
	if key == "GroupRatio" {
		if _, err := GrantAllChannelsToPricingGroups(); err != nil {
			common.SysError("grant pricing groups on channels after Group Pricing save: " + err.Error())
		}
	}
	return nil
}

func updateOptionMapLocked(key string, value string) (err error) {
	if key == retiredThemeOptionKey {
		common.OptionMapRWMutex.Lock()
		delete(common.OptionMap, key)
		common.OptionMapRWMutex.Unlock()
		return nil
	}
	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()
	common.OptionMap[key] = value

	// 检查是否是模型配置 - 使用更规范的方式处理
	if handleConfigUpdate(key, value) {
		return nil // 已由配置系统处理
	}

	// UNIFYAPI-FORK: ahead of the suffix rules below, which would take
	// ChannelBreakerEnabled for one of theirs.
	if handled, resilienceErr := operation_setting.UpdateResilienceOption(key, value); handled {
		return resilienceErr
	}

	// 处理传统配置项...
	if strings.HasSuffix(key, "Permission") {
		intValue, _ := strconv.Atoi(value)
		switch key {
		case "FileUploadPermission":
			common.FileUploadPermission = intValue
		case "FileDownloadPermission":
			common.FileDownloadPermission = intValue
		case "ImageUploadPermission":
			common.ImageUploadPermission = intValue
		case "ImageDownloadPermission":
			common.ImageDownloadPermission = intValue
		}
	}
	if strings.HasSuffix(key, "Enabled") || key == "DefaultCollapseSidebar" || key == "DefaultUseAutoGroup" || key == "SMTPForceAuthLogin" || key == "SMTPInsecureSkipVerify" {
		boolValue := value == "true"
		switch key {
		case "PasswordRegisterEnabled":
			common.PasswordRegisterEnabled = boolValue
		case "PasswordLoginEnabled":
			common.PasswordLoginEnabled = boolValue
		case "EmailVerificationEnabled":
			common.EmailVerificationEnabled = boolValue
		case "GitHubOAuthEnabled":
			common.GitHubOAuthEnabled = boolValue
		case "LinuxDOOAuthEnabled":
			common.LinuxDOOAuthEnabled = boolValue
		case "WeChatAuthEnabled":
			common.WeChatAuthEnabled = boolValue
		case "TelegramOAuthEnabled":
			common.TelegramOAuthEnabled = boolValue
		case "TurnstileCheckEnabled":
			common.TurnstileCheckEnabled = boolValue
		case "RegisterEnabled":
			common.RegisterEnabled = boolValue
		case "EmailDomainRestrictionEnabled":
			common.EmailDomainRestrictionEnabled = boolValue
		case "EmailAliasRestrictionEnabled":
			common.EmailAliasRestrictionEnabled = boolValue
		case "EmailDomainBlocklistEnabled":
			common.EmailDomainBlocklistEnabled = boolValue
		case "AutomaticDisableChannelEnabled":
			common.AutomaticDisableChannelEnabled = boolValue
		case "AutomaticEnableChannelEnabled":
			common.AutomaticEnableChannelEnabled = boolValue
		case "LogConsumeEnabled":
			common.LogConsumeEnabled = boolValue
		case "DisplayInCurrencyEnabled":
			// 兼容旧字段：同步到新配置 general_setting.quota_display_type（运行时生效）
			// true -> USD, false -> TOKENS
			newVal := "USD"
			if !boolValue {
				newVal = "TOKENS"
			}
			if cfg := config.GlobalConfig.Get("general_setting"); cfg != nil {
				_ = config.UpdateConfigFromMap(cfg, map[string]string{"quota_display_type": newVal})
			}
		case "DisplayTokenStatEnabled":
			common.DisplayTokenStatEnabled = boolValue
		case "DrawingEnabled":
			common.DrawingEnabled = boolValue
		case "TaskEnabled":
			common.TaskEnabled = boolValue
		case "DataExportEnabled":
			common.DataExportEnabled = boolValue
		case "DefaultCollapseSidebar":
			common.DefaultCollapseSidebar = boolValue
		case "MjNotifyEnabled":
			setting.MjNotifyEnabled = boolValue
		case "MjAccountFilterEnabled":
			setting.MjAccountFilterEnabled = boolValue
		case "MjModeClearEnabled":
			setting.MjModeClearEnabled = boolValue
		case "MjForwardUrlEnabled":
			setting.MjForwardUrlEnabled = boolValue
		case "MjActionCheckSuccessEnabled":
			setting.MjActionCheckSuccessEnabled = boolValue
		case "CheckSensitiveEnabled":
			setting.CheckSensitiveEnabled = boolValue
		case "DemoSiteEnabled":
			operation_setting.DemoSiteEnabled = boolValue
		case "SelfUseModeEnabled":
			operation_setting.SelfUseModeEnabled = boolValue
		case "CheckSensitiveOnPromptEnabled":
			setting.CheckSensitiveOnPromptEnabled = boolValue
		case "ModelRequestRateLimitEnabled":
			setting.ModelRequestRateLimitEnabled = boolValue
		case "StopOnSensitiveEnabled":
			setting.StopOnSensitiveEnabled = boolValue
		case "SMTPSSLEnabled":
			common.SMTPSSLEnabled = boolValue
		case "SMTPStartTLSEnabled":
			common.SMTPStartTLSEnabled = boolValue
		case "SMTPInsecureSkipVerify":
			common.SMTPInsecureSkipVerify = boolValue
		case "SMTPForceAuthLogin":
			common.SMTPForceAuthLogin = boolValue
		case "WorkerAllowHttpImageRequestEnabled":
			system_setting.WorkerAllowHttpImageRequestEnabled = boolValue
		case "DefaultUseAutoGroup":
			setting.DefaultUseAutoGroup = boolValue
		case "ExposeRatioEnabled":
			ratio_setting.SetExposeRatioEnabled(boolValue)
		}
	}
	switch key {
	case "EmailDomainWhitelist":
		common.EmailDomainWhitelist = strings.Split(value, ",")
	case "EmailDomainBlocklist":
		common.EmailDomainBlocklist = common.ParseEmailDomainList(value)
	case "RegisterIPDailyLimit":
		// validateOptionValue rejects bad input on save; a bad value already in
		// the database keeps the previous limit rather than switching it off.
		if limit, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && limit >= 0 {
			common.RegisterIPDailyLimit = limit
		}
	case "SMTPServer":
		common.SMTPServer = value
	case "SMTPPort":
		intValue, _ := strconv.Atoi(value)
		common.SMTPPort = intValue
	case "SMTPAccount":
		common.SMTPAccount = value
	case "SMTPFrom":
		common.SMTPFrom = value
	case "SMTPToken":
		common.SMTPToken = value
	case "ServerAddress":
		system_setting.ServerAddress = value
	case "WorkerUrl":
		system_setting.WorkerUrl = value
	case "WorkerValidKey":
		system_setting.WorkerValidKey = value
	case "PayAddress":
		operation_setting.PayAddress = value
	case "Chats":
		err = setting.UpdateChatsByJsonString(value)
	case "AutoGroups":
		err = setting.UpdateAutoGroupsByJsonString(value)
	case "MaxTokenAutoGroups":
		err = setting.UpdateMaxTokenAutoGroups(value)
	case "CustomCallbackAddress":
		operation_setting.CustomCallbackAddress = value
	case "EpayId":
		operation_setting.EpayId = value
	case "EpayKey":
		operation_setting.EpayKey = value
	case "Price":
		operation_setting.Price, _ = strconv.ParseFloat(value, 64)
	case "USDExchangeRate":
		operation_setting.USDExchangeRate, _ = strconv.ParseFloat(value, 64)
	case "MinTopUp":
		operation_setting.MinTopUp, _ = strconv.Atoi(value)
	case "StripeApiSecret":
		setting.StripeApiSecret = value
	case "StripeWebhookSecret":
		setting.StripeWebhookSecret = value
	case "StripePriceId":
		setting.StripePriceId = value
	case "StripeCurrencies":
		setting.StripeCurrencies = value
	case "StripeEstimateMargin":
		setting.StripeEstimateMargin, _ = strconv.ParseFloat(value, 64)
	case "StripeUnitPrice":
		setting.StripeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "StripeMinTopUp":
		setting.StripeMinTopUp, _ = strconv.Atoi(value)
	case "StripePromotionCodesEnabled":
		setting.StripePromotionCodesEnabled = value == "true"
	case "CreemApiKey":
		setting.CreemApiKey = value
	case "CreemProducts":
		setting.CreemProducts = value
	case "CreemTestMode":
		setting.CreemTestMode = value == "true"
	case "CreemWebhookSecret":
		setting.CreemWebhookSecret = value
	case "WaffoEnabled":
		setting.WaffoEnabled = value == "true"
	case "WaffoApiKey":
		setting.WaffoApiKey = value
	case "WaffoPrivateKey":
		setting.WaffoPrivateKey = value
	case "WaffoPublicCert":
		setting.WaffoPublicCert = value
	case "WaffoSandboxPublicCert":
		setting.WaffoSandboxPublicCert = value
	case "WaffoSandboxApiKey":
		setting.WaffoSandboxApiKey = value
	case "WaffoSandboxPrivateKey":
		setting.WaffoSandboxPrivateKey = value
	case "WaffoSandbox":
		setting.WaffoSandbox = value == "true"
	case "WaffoMerchantId":
		setting.WaffoMerchantId = value
	case "WaffoNotifyUrl":
		setting.WaffoNotifyUrl = value
	case "WaffoReturnUrl":
		setting.WaffoReturnUrl = value
	case "WaffoSubscriptionReturnUrl":
		setting.WaffoSubscriptionReturnUrl = value
	case "WaffoCurrency":
		setting.WaffoCurrency = value
	case "WaffoUnitPrice":
		setting.WaffoUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoMinTopUp":
		setting.WaffoMinTopUp, _ = strconv.Atoi(value)
	case "WaffoPancakeMerchantID":
		setting.WaffoPancakeMerchantID = value
	case "WaffoPancakePrivateKey":
		setting.WaffoPancakePrivateKey = value
	case "WaffoPancakeReturnURL":
		setting.WaffoPancakeReturnURL = value
	case "WaffoPancakeStoreID":
		setting.WaffoPancakeStoreID = value
	case "WaffoPancakeProductID":
		setting.WaffoPancakeProductID = value
	case "WaffoPancakeUnitPrice":
		setting.WaffoPancakeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoPancakeMinTopUp":
		setting.WaffoPancakeMinTopUp, _ = strconv.Atoi(value)
	// UNIFYAPI-FORK: Binance Pay (personal account) gateway.
	case "BinancePayEnabled":
		setting.BinancePayEnabled = value == "true"
	case "BinancePayApiKey":
		setting.BinancePayApiKey = value
	case "BinancePaySecretKey":
		setting.BinancePaySecretKey = value
	case "BinancePayReceiverId":
		setting.BinancePayReceiverId = value
	case "BinancePayReceiverNickname":
		setting.BinancePayReceiverNickname = value
	case "BinancePayCurrency":
		setting.BinancePayCurrency = value
	case "BinancePayUnitPrice":
		setting.BinancePayUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "BinancePayMinTopUp":
		setting.BinancePayMinTopUp, _ = strconv.Atoi(value)
	case "BinancePayOrderTTLMinutes":
		setting.BinancePayOrderTTLMinutes, _ = strconv.Atoi(value)
	case "BinancePayDepositAddresses":
		setting.BinancePayDepositAddresses = value
	case "BinancePayRecommendForPartners":
		setting.BinancePayRecommendForPartners = value == "true"
	case "BinancePayOverpayTolerancePercent":
		setting.BinancePayOverpayTolerancePercent, _ = strconv.ParseFloat(value, 64)
	case "BinancePayUSEnabled":
		setting.BinancePayUSEnabled = value == "true"
	case "BinancePayUSApiKey":
		setting.BinancePayUSApiKey = value
	case "BinancePayUSSecretKey":
		setting.BinancePayUSSecretKey = value
	case "BinancePayUSReceiverNickname":
		setting.BinancePayUSReceiverNickname = value
	case "BinancePayUSDepositAddresses":
		setting.BinancePayUSDepositAddresses = value
	case "BinancePayDepositNetworks":
		setting.BinancePayDepositNetworks = value
	case "BinancePayUSDepositNetworks":
		setting.BinancePayUSDepositNetworks = value
	case "TopupGroupRatio":
		err = common.UpdateTopupGroupRatioByJSONString(value)
	case "GitHubClientId":
		common.GitHubClientId = value
	case "GitHubClientSecret":
		common.GitHubClientSecret = value
	case "LinuxDOClientId":
		common.LinuxDOClientId = value
	case "LinuxDOClientSecret":
		common.LinuxDOClientSecret = value
	case "LinuxDOMinimumTrustLevel":
		common.LinuxDOMinimumTrustLevel, _ = strconv.Atoi(value)
	case "Footer":
		common.Footer = value
	case "SystemName":
		common.SystemName = value
	case "Logo":
		common.Logo = value
	case "WeChatServerAddress":
		common.WeChatServerAddress = value
	case "WeChatServerToken":
		common.WeChatServerToken = value
	case "WeChatAccountQRCodeImageURL":
		common.WeChatAccountQRCodeImageURL = value
	case "TelegramBotToken":
		common.TelegramBotToken = value
	case "TelegramBotName":
		common.TelegramBotName = value
	case "TurnstileSiteKey":
		common.TurnstileSiteKey = value
	case "TurnstileSecretKey":
		common.TurnstileSecretKey = value
	case "QuotaForNewUser":
		common.QuotaForNewUser, _ = strconv.Atoi(value)
	case "QuotaForInviter":
		common.QuotaForInviter, _ = strconv.Atoi(value)
	case "QuotaForInvitee":
		common.QuotaForInvitee, _ = strconv.Atoi(value)
	case "QuotaRemindThreshold":
		common.QuotaRemindThreshold, _ = strconv.Atoi(value)
	case "PreConsumedQuota":
		common.PreConsumedQuota, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitCount":
		setting.ModelRequestRateLimitCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitDurationMinutes":
		setting.ModelRequestRateLimitDurationMinutes, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitSuccessCount":
		setting.ModelRequestRateLimitSuccessCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitGroup":
		err = setting.UpdateModelRequestRateLimitGroupByJSONString(value)
	// UNIFYAPI-FORK: per-customer token allowance.
	case "ModelRequestTokenLimitCount":
		setting.ModelRequestTokenLimitCount, _ = strconv.Atoi(value)
	case "ModelRequestTokenLimitGroup":
		err = setting.UpdateModelRequestTokenLimitGroupByJSONString(value)
	case "RetryTimes":
		common.RetryTimes, _ = strconv.Atoi(value)
	// UNIFYAPI-FORK: shadow balance ledger switch.
	case BalanceLedgerOptionKey:
		SetBalanceLedgerSwitch(value)
	// UNIFYAPI-FORK: a row written straight into the database skips the
	// save-time check, so a value that would not have been accepted there
	// leaves retention off, never on with a short window.
	case common.LogRetentionDaysOptionKey:
		days, parseErr := common.ParseLogRetentionDays(value)
		if parseErr != nil {
			common.SysError(parseErr.Error() + "; log retention stays off")
			days = 0
		}
		common.LogRetentionDays = days
	case "DataExportInterval":
		common.DataExportInterval, _ = strconv.Atoi(value)
	case "DataExportDefaultTime":
		common.DataExportDefaultTime = value
	case "ModelDiscount":
		err = ratio_setting.UpdateModelDiscountByJSONString(value)
	case "GroupModelDiscount":
		err = ratio_setting.UpdateGroupModelDiscountByJSONString(value)
	case "ChannelCostRatio":
		err = ratio_setting.UpdateChannelCostRatioByJSONString(value)
	// UNIFYAPI-FORK: our own accounts.
	case operation_setting.InternalUserIdsOptionKey:
		err = operation_setting.UpdateInternalUserIds(value)
	case "CreditSupplyTerms":
		err = UpdateCreditSupplyTermsByJSONString(value)
	// UNIFYAPI-FORK: admin-added prices, merged on top of the code catalog.
	case "ExtraModelPricing":
		err = ratio_setting.UpdateExtraModelsByJSONString(value)
	case "ModelRatio":
		err = ratio_setting.UpdateModelRatioByJSONString(value)
	case "GroupRatio":
		err = ratio_setting.UpdateGroupRatioByJSONString(value)
	case "GroupGroupRatio":
		err = ratio_setting.UpdateGroupGroupRatioByJSONString(value)
	case "UserUsableGroups":
		err = setting.UpdateUserUsableGroupsByJSONString(value)
	case "CompletionRatio":
		err = ratio_setting.UpdateCompletionRatioByJSONString(value)
	case "ModelPrice":
		err = ratio_setting.UpdateModelPriceByJSONString(value)
	case "CacheRatio":
		err = ratio_setting.UpdateCacheRatioByJSONString(value)
	case "CreateCacheRatio":
		err = ratio_setting.UpdateCreateCacheRatioByJSONString(value)
	case "ImageRatio":
		err = ratio_setting.UpdateImageRatioByJSONString(value)
	case "AudioRatio":
		err = ratio_setting.UpdateAudioRatioByJSONString(value)
	case "AudioCompletionRatio":
		err = ratio_setting.UpdateAudioCompletionRatioByJSONString(value)
	case "TopUpLink":
		common.TopUpLink = value
	//case "ChatLink":
	//	common.ChatLink = value
	//case "ChatLink2":
	//	common.ChatLink2 = value
	case "ChannelDisableThreshold":
		common.ChannelDisableThreshold, _ = strconv.ParseFloat(value, 64)
	// UNIFYAPI-FORK: as above; an unparsable or non-positive value falls back
	// to the default where it is read.
	case "ChannelModelDisableMinutes":
		operation_setting.ChannelModelDisableMinutes, _ = strconv.Atoi(strings.TrimSpace(value))
	case "ChannelModelDisableEscalateMinutes":
		operation_setting.ChannelModelDisableEscalateMinutes, _ = strconv.Atoi(strings.TrimSpace(value))
	case "QuotaPerUnit":
		common.QuotaPerUnit, _ = strconv.ParseFloat(value, 64)
	case "SensitiveWords":
		setting.SensitiveWordsFromString(value)
	case "AutomaticDisableKeywords":
		operation_setting.AutomaticDisableKeywordsFromString(value)
	case "AutomaticDisableStatusCodes":
		err = operation_setting.AutomaticDisableStatusCodesFromString(value)
	case "AutomaticRetryStatusCodes":
		err = operation_setting.AutomaticRetryStatusCodesFromString(value)
	case "StreamCacheQueueLength":
		setting.StreamCacheQueueLength, _ = strconv.Atoi(value)
	case "PayMethods":
		err = operation_setting.UpdatePayMethodsByJsonString(value)
	case "WaffoPayMethods":
		// WaffoPayMethods is read directly from OptionMap via setting.GetWaffoPayMethods().
		// The value is already stored in OptionMap at the top of this function (line: common.OptionMap[key] = value).
		// No additional in-memory variable to update.
	}

	// UNIFYAPI-FORK: drop the cached pricing table whenever a price changed.
	//
	// GetPricing memoises the whole /api/pricing payload for a minute, and
	// nothing invalidated it on a ratio change -- InvalidatePricingCache was
	// only wired to billing_setting.* and to channel edits. So saving a price
	// left the model square quoting the OLD number while the relay already
	// billed the NEW one: charged correctly, displayed wrongly, for up to a
	// minute (and up to five more from the SPA's staleTime). A customer seeing
	// one price and being charged another is a trust problem even when the
	// charge is right.
	if err == nil && pricingDisplayOptions[key] {
		InvalidatePricingCache()
		ratio_setting.InvalidateExposedDataCache()
	}
	return err
}

// pricingDisplayOptions are the options whose value changes what /api/pricing
// reports. Kept as a set next to the dispatch above so adding a pricing option
// without invalidating its cache is a visible omission rather than a silent one.
var pricingDisplayOptions = map[string]bool{
	"ModelDiscount":        true,
	"GroupModelDiscount":   true,
	"ModelRatio":           true,
	"CompletionRatio":      true,
	"CacheRatio":           true,
	"CreateCacheRatio":     true,
	"ModelPrice":           true,
	"ImageRatio":           true,
	"AudioRatio":           true,
	"AudioCompletionRatio": true,
	"GroupRatio":           true,
	"GroupGroupRatio":      true,
	"UserUsableGroups":     true,
	"AutoGroups":           true,
	// Not a displayed price, but the reconciliation cost basis is served
	// alongside it and readers compare the two.
	"ChannelCostRatio": true,
}

// handleConfigUpdate 处理分层配置更新，返回是否已处理
func handleConfigUpdate(key, value string) bool {
	if key == operation_setting.ToolPriceOptionKey {
		operation_setting.LoadToolPricesFromJSONString(value)
		return true
	}

	parts := strings.SplitN(key, ".", 2)
	if len(parts) != 2 {
		return false // 不是分层配置
	}

	configName := parts[0]
	configKey := parts[1]

	// 获取配置对象
	cfg := config.GlobalConfig.Get(configName)
	if cfg == nil {
		return false // 未注册的配置
	}

	// 更新配置
	configMap := map[string]string{
		configKey: value,
	}
	config.UpdateConfigFromMap(cfg, configMap)

	// 特定配置的后处理
	if configName == "performance_setting" {
		performance_setting.UpdateAndSync()
	} else if configName == "billing_setting" {
		// UNIFYAPI-FORK: a stored expression for a catalogued model, including
		// one loaded from the database at startup, never outranks the catalog.
		ratio_setting.EnforceCatalogBillingExprs()
		InvalidatePricingCache()
		ratio_setting.InvalidateExposedDataCache()
	}

	return true // 已处理
}
