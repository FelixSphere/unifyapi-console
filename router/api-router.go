package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	// Import oauth package to register providers via init()
	_ "github.com/QuantumNous/new-api/oauth"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

func SetApiRouter(router *gin.Engine) {
	apiRouter := router.Group("/api")
	apiRouter.Use(middleware.RouteTag("api"))
	apiRouter.Use(gzip.Gzip(gzip.DefaultCompression))
	apiRouter.Use(middleware.BodyStorageCleanup()) // 清理请求体存储
	apiRouter.Use(middleware.GlobalAPIRateLimit())
	anonymousRequestBodyLimit := middleware.AnonymousRequestBodyLimit()
	{
		apiRouter.GET("/setup", controller.GetSetup)
		apiRouter.POST("/setup", anonymousRequestBodyLimit, controller.PostSetup)
		apiRouter.GET("/status", controller.GetStatus)
		apiRouter.GET("/uptime/status", controller.GetUptimeKumaStatus)
		apiRouter.GET("/models", middleware.UserAuth(), controller.DashboardListModels)
		apiRouter.GET("/status/test", middleware.AdminAuth(), controller.TestStatus)
		apiRouter.GET("/notice", controller.GetNotice)
		apiRouter.GET("/user-agreement", controller.GetUserAgreement)
		apiRouter.GET("/privacy-policy", controller.GetPrivacyPolicy)
		apiRouter.GET("/about", controller.GetAbout)
		//apiRouter.GET("/midjourney", controller.GetMidjourney)
		apiRouter.GET("/home_page_content", controller.GetHomePageContent)
		// UNIFYAPI-FORK: the marketing site (www.unifyapi.ai) reads the public
		// catalogue cross-origin to advertise the new-user price. Same rows an
		// anonymous visitor gets; CORS only lets a browser on another origin
		// read a response it could already fetch with curl.
		apiRouter.GET("/pricing", middleware.CORS(), middleware.HeaderNavModuleAuth("pricing"), controller.GetPricing)
		apiRouter.POST("/builder/v1/:action", controller.BuilderIntegration)
		// UNIFYAPI-FORK: weekly-update unsubscribe, signed link, no sign-in.
		apiRouter.GET("/email/unsubscribe", controller.RetentionUnsubscribePage)
		apiRouter.POST("/email/unsubscribe", controller.RetentionUnsubscribe)
		// UNIFYAPI-BRAND: compute billing bridge. Server-signed only, no session
		// auth; 404 until COMPUTE_BRIDGE_SECRET is set. Registered on the engine,
		// not apiRouter, so the per-IP global API limiter does not apply -- every
		// call comes from compute-api's one address -- and the bridge's own
		// limiter does instead. See controller/compute_bridge.go.
		computeRoute := router.Group("/api/compute/v1", middleware.RouteTag("api"), controller.ComputeBridgeAuth())
		computeRoute.POST("/verify", controller.ComputeVerify)
		computeRoute.POST("/holds", controller.ComputeCreateHold)
		computeRoute.POST("/holds/:hold_id/settle", controller.ComputeSettleHold)
		computeRoute.POST("/holds/:hold_id/extend", controller.ComputeExtendHold)
		computeRoute.POST("/holds/:hold_id/release", controller.ComputeReleaseHold)
		controller.StartComputeHoldSweeper()
		apiRouter.GET("/partnership/:code", middleware.DisableCache(), controller.GetPublicPartnershipProgram)
		apiRouter.POST("/partnership/:code/connect", middleware.UserAuth(), middleware.DisableCache(), controller.ConnectExistingUserToPartnership)
		perfMetricsRoute := apiRouter.Group("/perf-metrics")
		perfMetricsRoute.Use(middleware.HeaderNavModulePublicOrUserAuth("pricing"))
		{
			perfMetricsRoute.GET("/summary", controller.GetPerfMetricsSummary)
			perfMetricsRoute.GET("", controller.GetPerfMetrics)
		}
		apiRouter.GET("/rankings", middleware.HeaderNavModuleAuth("rankings"), controller.GetRankings)
		apiRouter.GET("/verification", middleware.EmailVerificationRateLimit(), middleware.TurnstileCheck(), controller.SendEmailVerification)
		apiRouter.GET("/reset_password", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), controller.SendPasswordResetEmail)
		apiRouter.POST("/user/reset", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.ResetPassword)
		// OAuth routes - specific routes must come before :provider wildcard
		apiRouter.POST("/oauth/state", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.TryUserAuth(), anonymousRequestBodyLimit, controller.GenerateOAuthCode)
		apiRouter.POST("/oauth/email/bind", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.EmailBind)
		// Non-standard OAuth (WeChat, Telegram) - keep original routes
		apiRouter.GET("/oauth/wechat", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.WeChatAuth)
		apiRouter.POST("/oauth/wechat/bind", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.WeChatBind)
		apiRouter.GET("/oauth/telegram/login", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramLogin)
		apiRouter.POST("/oauth/telegram/bind/start", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramBindStart)
		apiRouter.GET("/oauth/telegram/bind/:flow_token", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramBind)
		// Standard OAuth providers (GitHub, Discord, OIDC, LinuxDO) - unified route
		apiRouter.GET("/oauth/:provider", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.TryUserAuth(), controller.HandleOAuth)
		// UNIFYAPI-FORK: a read-only pricing config fetch is not a credential
		// brute-force target; it does not belong in the critical bucket. The
		// router-level GlobalAPIRateLimit still bounds it.
		apiRouter.GET("/ratio_config", controller.GetRatioConfig)

		apiRouter.POST("/stripe/webhook", anonymousRequestBodyLimit, controller.StripeWebhook)
		apiRouter.POST("/creem/webhook", anonymousRequestBodyLimit, controller.CreemWebhook)
		apiRouter.POST("/waffo/webhook", anonymousRequestBodyLimit, controller.WaffoWebhook)
		// :env separates test vs prod URLs so the operator can register each
		// in Pancake's matching webhook slot; handler enforces env match.
		apiRouter.POST("/waffo-pancake/webhook/:env", anonymousRequestBodyLimit, controller.WaffoPancakeWebhook)

		// Universal secure verification routes
		apiRouter.POST("/verify", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.UniversalVerify)

		userRoute := apiRouter.Group("/user")
		{
			// UNIFYAPI-FORK: session lifecycle, not credential entry -- the SPA
			// calls refresh on its own schedule. On the critical limiter these
			// spent the login budget and locked users out for 20 minutes.
			userRoute.POST("/auth/refresh", middleware.SessionCookieOriginGuard(), middleware.SessionRateLimit(), middleware.DisableCache(), controller.RefreshAuth)
			userRoute.POST("/auth/logout", middleware.SessionCookieOriginGuard(), middleware.SessionRateLimit(), middleware.DisableCache(), controller.AuthLogout)
			userRoute.POST("/register", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, middleware.TurnstileCheck(), controller.Register)
			userRoute.POST("/login", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, middleware.TurnstileCheck(), controller.Login)
			userRoute.POST("/login/2fa", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.Verify2FALogin)
			userRoute.POST("/passkey/login/begin", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.PasskeyLoginBegin)
			userRoute.POST("/passkey/login/finish", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.PasskeyLoginFinish)
			//userRoute.POST("/tokenlog", middleware.CriticalRateLimit(), controller.TokenLog)
			userRoute.POST("/epay/notify", anonymousRequestBodyLimit, controller.EpayNotify)
			userRoute.GET("/epay/notify", controller.EpayNotify)
			// UNIFYAPI-BRAND: was registered before selfRoute's UserAuth, so it
			// answered anonymously -- GetUserGroups reads c.GetInt("id"), which
			// is 0 without a session, and it then returned the full group map
			// with pricing ratios to any caller. The frontend only ever calls
			// the authenticated /self/groups below.
			userRoute.GET("/groups", middleware.UserAuth(), controller.GetUserGroups)

			selfRoute := userRoute.Group("/")
			selfRoute.Use(middleware.UserAuth())
			{
				selfRoute.GET("/sessions", middleware.DisableCache(), controller.GetLoginSessions)
				selfRoute.DELETE("/sessions/:sid", middleware.DisableCache(), controller.DeleteLoginSession)
				selfRoute.POST("/sessions/revoke-others", middleware.DisableCache(), controller.RevokeOtherLoginSessions)
				selfRoute.GET("/self/groups", controller.GetUserGroups)
				// UNIFYAPI-FORK: the vendor picker for vendor-scoped API keys.
				selfRoute.GET("/self/vendors", controller.GetSelfTokenVendors)
				selfRoute.GET("/self", controller.GetSelf)
				selfRoute.GET("/models", controller.GetUserModels)
				selfRoute.PUT("/self", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.UpdateSelf)
				selfRoute.DELETE("/self", controller.DeleteSelf)
				selfRoute.GET("/token", middleware.DisableCache(), controller.GenerateAccessToken)
				selfRoute.GET("/passkey", controller.PasskeyStatus)
				selfRoute.POST("/passkey/register/begin", middleware.DisableCache(), controller.PasskeyRegisterBegin)
				selfRoute.POST("/passkey/register/finish", middleware.DisableCache(), controller.PasskeyRegisterFinish)
				selfRoute.POST("/passkey/verify/begin", middleware.DisableCache(), controller.PasskeyVerifyBegin)
				selfRoute.POST("/passkey/verify/finish", middleware.DisableCache(), controller.PasskeyVerifyFinish)
				selfRoute.DELETE("/passkey", middleware.DisableCache(), controller.PasskeyDelete)
				selfRoute.GET("/aff", controller.GetAffCode)
				selfRoute.GET("/topup/info", controller.GetTopUpInfo)
				selfRoute.GET("/topup/self", controller.GetUserTopUps)
				selfRoute.POST("/topup", middleware.CriticalRateLimit(), controller.TopUp)
				selfRoute.POST("/pay", middleware.CriticalRateLimit(), controller.RequestEpay)
				selfRoute.POST("/amount", controller.RequestAmount)
				selfRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.RequestStripePay)
				selfRoute.POST("/stripe/amount", controller.RequestStripeAmount)
				selfRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.RequestCreemPay)
				selfRoute.POST("/waffo/amount", controller.RequestWaffoAmount)
				selfRoute.POST("/waffo/pay", middleware.CriticalRateLimit(), controller.RequestWaffoPay)
				selfRoute.POST("/waffo-pancake/amount", controller.RequestWaffoPancakeAmount)
				selfRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), controller.RequestWaffoPancakePay)
				// UNIFYAPI-FORK: Binance Pay (personal account) -- no webhook, the wallet polls the order.
				selfRoute.POST("/binance-pay/amount", controller.RequestBinancePayAmount)
				selfRoute.POST("/binance-pay/pay", middleware.CriticalRateLimit(), controller.RequestBinancePay)
				selfRoute.GET("/binance-pay/order/:trade_no", controller.GetBinancePayOrderStatus)
				selfRoute.POST("/aff_transfer", controller.TransferAffQuota)
				selfRoute.PUT("/setting", controller.UpdateUserSetting)

				// 2FA routes
				selfRoute.GET("/2fa/status", controller.Get2FAStatus)
				selfRoute.POST("/2fa/setup", middleware.DisableCache(), controller.Setup2FA)
				selfRoute.POST("/2fa/enable", middleware.DisableCache(), controller.Enable2FA)
				selfRoute.POST("/2fa/disable", middleware.DisableCache(), controller.Disable2FA)
				selfRoute.POST("/2fa/backup_codes", middleware.DisableCache(), controller.RegenerateBackupCodes)

				// Check-in routes
				selfRoute.GET("/checkin", controller.GetCheckinStatus)
				selfRoute.POST("/checkin", middleware.TurnstileCheck(), controller.DoCheckin)

				// Custom OAuth bindings
				selfRoute.GET("/oauth/bindings", controller.GetUserOAuthBindings)
				selfRoute.DELETE("/oauth/bindings/:provider_id", controller.UnbindCustomOAuth)
			}

			adminRoute := userRoute.Group("/")
			adminRoute.Use(middleware.AdminAuth())
			{
				adminRoute.GET("/", controller.GetAllUsers)
				adminRoute.GET("/topup", controller.GetAllTopUps)
				adminRoute.POST("/topup/complete", controller.AdminCompleteTopUp)
				// UNIFYAPI-FORK: Binance Pay evidence and operator matching.
				adminRoute.GET("/topup/binance-pay/evidence", controller.AdminBinancePayEvidence)
				adminRoute.GET("/topup/binance-pay/candidates", controller.AdminListBinancePayCandidates)
				adminRoute.POST("/topup/binance-pay/match", controller.AdminMatchBinancePay)
				adminRoute.GET("/search", controller.SearchUsers)
				adminRoute.GET("/unreachable-emails", controller.GetUnreachableEmails)
				adminRoute.GET("/:id/oauth/bindings", controller.GetUserOAuthBindingsByAdmin)
				adminRoute.DELETE("/:id/oauth/bindings/:provider_id", controller.UnbindCustomOAuthByAdmin)
				adminRoute.DELETE("/:id/bindings/:binding_type", controller.AdminClearUserBinding)
				adminRoute.GET("/:id", controller.GetUser)
				adminRoute.POST("/", controller.CreateUser)
				adminRoute.POST("/manage", controller.ManageUser)
				adminRoute.PUT("/", controller.UpdateUser)
				adminRoute.DELETE("/:id", controller.DeleteUser)
				adminRoute.DELETE("/:id/reset_passkey", controller.AdminResetPasskey)

				// Admin 2FA routes
				adminRoute.GET("/2fa/stats", controller.Admin2FAStats)
				adminRoute.DELETE("/:id/2fa", controller.AdminDisable2FA)
			}
		}

		// Subscription billing (plans, purchase, admin management)
		subscriptionRoute := apiRouter.Group("/subscription")
		subscriptionRoute.Use(middleware.UserAuth())
		{
			subscriptionRoute.GET("/plans", controller.GetSubscriptionPlans)
			subscriptionRoute.GET("/self", controller.GetSubscriptionSelf)
			subscriptionRoute.PUT("/self/preference", controller.UpdateSubscriptionPreference)
			subscriptionRoute.POST("/balance/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestBalancePay)
			subscriptionRoute.POST("/epay/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestEpay)
			subscriptionRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestStripePay)
			subscriptionRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestCreemPay)
			subscriptionRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestWaffoPancakePay)
		}
		subscriptionAdminRoute := apiRouter.Group("/subscription/admin")
		subscriptionAdminRoute.Use(middleware.AdminAuth())
		{
			subscriptionAdminRoute.GET("/plans", controller.AdminListSubscriptionPlans)
			subscriptionAdminRoute.POST("/plans", controller.AdminCreateSubscriptionPlan)
			subscriptionAdminRoute.PUT("/plans/:id", controller.AdminUpdateSubscriptionPlan)
			subscriptionAdminRoute.PATCH("/plans/:id", controller.AdminUpdateSubscriptionPlanStatus)
			subscriptionAdminRoute.POST("/bind", controller.AdminBindSubscription)
			subscriptionAdminRoute.POST("/plans/:id/subscriptions/reset", controller.AdminResetPlanSubscriptions)

			// User subscription management (admin)
			subscriptionAdminRoute.GET("/users/:id/subscriptions", controller.AdminListUserSubscriptions)
			subscriptionAdminRoute.POST("/users/:id/subscriptions", controller.AdminCreateUserSubscription)
			subscriptionAdminRoute.POST("/users/:id/subscriptions/reset", controller.AdminResetUserSubscriptionsByPlan)
			subscriptionAdminRoute.POST("/user_subscriptions/:id/invalidate", controller.AdminInvalidateUserSubscription)
			subscriptionAdminRoute.DELETE("/user_subscriptions/:id", controller.AdminDeleteUserSubscription)
		}

		// Subscription payment callbacks (no auth)
		apiRouter.POST("/subscription/epay/notify", anonymousRequestBodyLimit, controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/notify", controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/return", controller.SubscriptionEpayReturn)
		apiRouter.POST("/subscription/epay/return", anonymousRequestBodyLimit, controller.SubscriptionEpayReturn)
		// UNIFYAPI-FORK: the platform log. RootAuth, not AdminAuth -- these rows
		// carry other customers' source addresses. See controller/platform_event.go.
		platformLogRoute := apiRouter.Group("/platform-log")
		platformLogRoute.Use(middleware.RootAuth())
		{
			platformLogRoute.GET("/", controller.GetPlatformEvents)
		}
		// UNIFYAPI-FORK: per-channel traffic, reliability and latency, and the
		// alerts an external alerter polls. RootAuth: it lists every supplier
		// and its host. See controller/unifyapi_upstream_health.go.
		upstreamHealthRoute := apiRouter.Group("/upstream-health")
		upstreamHealthRoute.Use(middleware.RootAuth())
		{
			upstreamHealthRoute.GET("/summary", controller.GetUpstreamHealthSummary)
			upstreamHealthRoute.GET("/series", controller.GetUpstreamHealthSeries)
			upstreamHealthRoute.GET("/alerts", controller.GetUpstreamHealthAlerts)
		}
		// UNIFYAPI-FORK: the contract SLA. See router/unifyapi_sla_contract.go.
		registerSLAContractRoutes(apiRouter)
		// UNIFYAPI-FORK: purchase price, selling price and margin per
		// channel. RootAuth: upstream cost is internal. See
		// controller/unifyapi_channel_margin.go.
		apiRouter.GET("/channel/margins", middleware.RootAuth(), controller.GetChannelMargins)
		// UNIFYAPI-FORK: the shadow balance ledger's status, mismatches and
		// rows. RootAuth: every customer's balance. See
		// controller/unifyapi_balance_ledger.go.
		balanceLedgerRoute := apiRouter.Group("/balance-ledger")
		balanceLedgerRoute.Use(middleware.RootAuth())
		{
			balanceLedgerRoute.GET("/status", controller.GetBalanceLedgerStatus)
			balanceLedgerRoute.GET("/mismatches", controller.GetBalanceLedgerMismatches)
			balanceLedgerRoute.GET("/entries", controller.GetBalanceLedgerEntries)
			balanceLedgerRoute.POST("/check", controller.RunBalanceLedgerCheck)
		}
		optionRoute := apiRouter.Group("/option")
		optionRoute.Use(middleware.RootAuth())
		{
			optionRoute.GET("/", controller.GetOptions)
			optionRoute.PUT("/", controller.UpdateOption)
			optionRoute.POST("/payment_compliance", controller.ConfirmPaymentCompliance)
			optionRoute.GET("/channel_affinity_cache", controller.GetChannelAffinityCacheStats)
			optionRoute.DELETE("/channel_affinity_cache", controller.ClearChannelAffinityCache)
			optionRoute.POST("/rest_model_ratio", controller.ResetModelRatio)
			// UNIFYAPI-FORK: Binance Pay account health for the settings page.
			optionRoute.GET("/binance-pay/status", controller.AdminBinancePayStatus)
			optionRoute.POST("/binance-pay/test", controller.AdminBinancePayTest)
			optionRoute.POST("/binance-pay/refresh-addresses", controller.AdminBinancePayRefreshAddresses)
			optionRoute.GET("/waffo-pancake/catalog", controller.ListWaffoPancakeCatalog)
			optionRoute.POST("/waffo-pancake/pair", controller.CreateWaffoPancakePair)
			optionRoute.POST("/waffo-pancake/save", controller.SaveWaffoPancake)
			optionRoute.POST("/waffo-pancake/subscription-product", controller.CreateWaffoPancakeSubscriptionProduct)
			optionRoute.GET("/waffo-pancake/subscription-product-options", controller.ListWaffoPancakeSubscriptionProductOptions)
		}
		partnershipRoute := apiRouter.Group("/partnership")
		partnershipRoute.Use(middleware.RootAuth())
		{
			partnershipRoute.GET("/", controller.GetPartnershipPrograms)
			partnershipRoute.POST("/", controller.CreatePartnershipProgram)
			partnershipRoute.PUT("/:id", controller.UpdatePartnershipProgram)
			partnershipRoute.DELETE("/:id", controller.DeletePartnershipProgram)
			partnershipRoute.POST("/customer-pools/backfill", controller.BackfillCustomerPools)
			partnershipRoute.POST("/builder-links/:subject/archive", controller.ArchiveOrphanedBuilderIdentity)
		}
		partnershipProgramRoute := apiRouter.Group("/partnership-programs")
		partnershipProgramRoute.Use(middleware.RootAuth())
		{
			partnershipProgramRoute.POST("/:id/customers", controller.CreatePartnershipCustomer)
			partnershipProgramRoute.PUT("/:id/customers/:customerId", controller.UpdatePartnershipCustomer)
			partnershipProgramRoute.DELETE("/:id/customers/:customerId", controller.RemovePartnershipCustomer)
		}
		// UNIFYAPI-FORK: supplier credit supply. See docs/credit-supply.md.
		creditSupplyRoute := apiRouter.Group("/credit-supply")
		creditSupplyRoute.Use(middleware.RootAuth())
		{
			creditSupplyRoute.GET("/overview", controller.GetCreditSupplyOverview)
			creditSupplyRoute.GET("/terms", controller.GetCreditSupplyTermsAdmin)
			creditSupplyRoute.GET("/suppliers", controller.GetCreditSuppliers)
			creditSupplyRoute.POST("/suppliers", controller.CreateCreditSupplier)
			creditSupplyRoute.PUT("/suppliers/:id", controller.UpdateCreditSupplier)
			creditSupplyRoute.GET("/lots", controller.GetCreditLots)
			creditSupplyRoute.POST("/lots", controller.CreateCreditLot)
			creditSupplyRoute.PUT("/lots/:id", controller.UpdateCreditLot)
			creditSupplyRoute.POST("/lots/:id/transition", controller.TransitionCreditLot)
			creditSupplyRoute.GET("/lots/:id/usage", controller.GetCreditLotUsage)
			creditSupplyRoute.GET("/lots/:id/events", controller.GetCreditLotEvents)
			creditSupplyRoute.POST("/suppliers/:id/share-payout", controller.PaySupplierShare)
			creditSupplyRoute.GET("/share-payouts", controller.GetCreditSharePayouts)
		}
		// UNIFYAPI-FORK: supplier portal -- an ordinary login mapped to a
		// supplier by CreditSupplier.UserId. See controller/credit_supplier_portal.go.
		supplierRoute := apiRouter.Group("/supplier")
		supplierRoute.Use(middleware.UserAuth(), middleware.DisableCache())
		{
			supplierRoute.GET("/me", controller.GetSupplierPortal)
			supplierRoute.GET("/terms", controller.GetSupplierTerms)
			supplierRoute.PUT("/payout-account", middleware.CriticalRateLimit(), controller.UpdateSupplierPayoutAccount)
			supplierRoute.POST("/lots", middleware.CriticalRateLimit(), controller.SubmitSupplierLot)
			supplierRoute.GET("/usage", controller.GetSupplierUsage)
			supplierRoute.GET("/usage/detail", controller.GetSupplierUsageDetail)
			supplierRoute.GET("/usage/export", controller.ExportSupplierUsageCSV)
			supplierRoute.GET("/statements", controller.GetSupplierStatements)
		}

		// Custom OAuth provider management (root only)
		customOAuthRoute := apiRouter.Group("/custom-oauth-provider")
		customOAuthRoute.Use(middleware.RootAuth())
		{
			customOAuthRoute.POST("/discovery", controller.FetchCustomOAuthDiscovery)
			customOAuthRoute.GET("/", controller.GetCustomOAuthProviders)
			customOAuthRoute.GET("/:id", controller.GetCustomOAuthProvider)
			customOAuthRoute.POST("/", controller.CreateCustomOAuthProvider)
			customOAuthRoute.PUT("/:id", controller.UpdateCustomOAuthProvider)
			customOAuthRoute.DELETE("/:id", controller.DeleteCustomOAuthProvider)
		}
		performanceRoute := apiRouter.Group("/performance")
		performanceRoute.Use(middleware.RootAuth())
		{
			performanceRoute.GET("/stats", controller.GetPerformanceStats)
			performanceRoute.DELETE("/disk_cache", controller.ClearDiskCache)
			performanceRoute.POST("/reset_stats", controller.ResetPerformanceStats)
			performanceRoute.POST("/gc", controller.ForceGC)
			performanceRoute.GET("/logs", controller.GetLogFiles)
			performanceRoute.DELETE("/logs", controller.CleanupLogFiles)
		}
		ratioSyncRoute := apiRouter.Group("/ratio_sync")
		ratioSyncRoute.Use(middleware.RootAuth())
		{
			ratioSyncRoute.GET("/channels", controller.GetSyncableChannels)
			ratioSyncRoute.POST("/fetch", controller.FetchUpstreamRatios)
		}
		// UNIFYAPI-FORK: the three-price admin surface -- official list price
		// (read-only, from the code catalog), our per-model customer discount,
		// and per-channel upstream cost for reconciliation. Root only: these
		// decide what customers are billed.
		pricingAdminRoute := apiRouter.Group("/pricing")
		pricingAdminRoute.Use(middleware.RootAuth())
		{
			pricingAdminRoute.GET("/baseline", controller.GetPricingBaseline)
			pricingAdminRoute.PUT("/discount", controller.UpdatePricingDiscount)
			pricingAdminRoute.GET("/group_model", controller.GetGroupModelPricing)
			pricingAdminRoute.PUT("/group_model", controller.UpdateGroupModelPricing)
			// UNIFYAPI-FORK: a rename moves every reference to the group.
			pricingAdminRoute.POST("/group/rename", controller.RenamePricingGroup)
			// UNIFYAPI-FORK: a group whose logins keep their own wallets.
			pricingAdminRoute.GET("/group/access-tier", controller.GetAccessTierGroups)
			pricingAdminRoute.POST("/group/access-tier", controller.SetAccessTierGroup)
			// UNIFYAPI-FORK: admin-added prices for models the catalog does not carry.
			pricingAdminRoute.GET("/extra_models", controller.GetExtraModels)
			pricingAdminRoute.PUT("/extra_models", controller.UpdateExtraModels)
			pricingAdminRoute.GET("/extra_models/lookup", controller.LookupModelPrice)
			pricingAdminRoute.GET("/reconcile", controller.GetReconciliation)
			pricingAdminRoute.GET("/reconcile/snapshots", controller.GetReconcileSnapshots)
			pricingAdminRoute.POST("/reconcile/run", controller.RunReconcileNow)
			pricingAdminRoute.GET("/reconcile.csv", controller.ExportReconciliationCSV)
			// UNIFYAPI-FORK: settlement -- issuing a customer bill and paying an
			// upstream. See controller/settlement.go.
			pricingAdminRoute.GET("/settlement", controller.GetSettlements)
			pricingAdminRoute.POST("/settlement", controller.IssueSettlement)
			pricingAdminRoute.PUT("/settlement/:id", controller.UpdateSettlement)
			pricingAdminRoute.DELETE("/settlement/:id", controller.DeleteSettlementRecord)
			pricingAdminRoute.GET("/settlement/:id/invoice", controller.GetCustomerInvoice)
			pricingAdminRoute.GET("/settlement/:id/statement.csv", controller.ExportFrozenSettlementCSV)
			pricingAdminRoute.GET("/settlement.csv", controller.ExportSettlementCSV)
			pricingAdminRoute.GET("/channel_cost", controller.GetChannelCost)
			pricingAdminRoute.PUT("/channel_cost", controller.UpdateChannelCost)
		}
		registerChannelRoutes(apiRouter)
		registerAuthzRoutes(apiRouter)
		registerCreditPoolRoutes(apiRouter)
		tokenRoute := apiRouter.Group("/token")
		tokenRoute.Use(middleware.UserAuth())
		{
			tokenRoute.GET("/", controller.GetAllTokens)
			tokenRoute.GET("/search", middleware.SearchRateLimit(), controller.SearchTokens)
			tokenRoute.GET("/auto-groups", controller.GetTokenAutoGroups)
			tokenRoute.GET("/:id", controller.GetToken)
			tokenRoute.POST("/:id/key", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKey)
			tokenRoute.POST("/", controller.AddToken)
			tokenRoute.PUT("/", controller.UpdateToken)
			tokenRoute.DELETE("/:id", controller.DeleteToken)
			tokenRoute.POST("/batch", controller.DeleteTokenBatch)
			tokenRoute.POST("/batch/keys", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKeysBatch)
		}

		usageRoute := apiRouter.Group("/usage")
		usageRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			tokenUsageRoute := usageRoute.Group("/token")
			tokenUsageRoute.Use(middleware.TokenAuthReadOnly())
			{
				tokenUsageRoute.GET("/", controller.GetTokenUsage)
			}
		}

		// UNIFYAPI-FORK: new-model announcement email. RootAuth -- Send mails
		// every customer. See controller/unifyapi_model_launch_email.go.
		modelLaunchRoute := apiRouter.Group("/model-launch")
		modelLaunchRoute.Use(middleware.RootAuth())
		{
			modelLaunchRoute.GET("/", controller.GetModelLaunchState)
			modelLaunchRoute.POST("/preview", controller.PreviewModelLaunch)
			modelLaunchRoute.POST("/send", controller.SendModelLaunch)
		}

		// UNIFYAPI-FORK: email to customers from the Users page; AdminAuth.
		registerAdminEmailRoutes(apiRouter)

		// UNIFYAPI-BRAND: operator-facing tenant reporting. AdminAuth is applied
		// on the group, before any handler, because these responses expose every
		// customer's balance and spend. See controller/tenant.go.
		tenantRoute := apiRouter.Group("/tenant")
		tenantRoute.Use(middleware.AdminAuth())
		{
			tenantRoute.GET("/", controller.GetTenantOverviews)
			tenantRoute.GET("/:id/usage", controller.GetTenantUsage)
			tenantRoute.GET("/:id/payments", controller.GetTenantPayments)
			tenantRoute.GET("/:id/audits", controller.GetTenantAudits)

			// Write actions cut off a paying customer or change their paid term,
			// so they need root rather than admin. AdminAuth on the group already
			// records them in the audit log (middleware/audit.go wraps write
			// methods behind Admin/RootAuth), so these show up in the very trail
			// GET /:id/audits reports.
			tenantRoute.POST("/:id/suspend", middleware.RootAuth(), controller.SuspendTenant)
			tenantRoute.POST("/:id/resume", middleware.RootAuth(), controller.ResumeTenant)
			tenantRoute.POST("/:id/extend", middleware.RootAuth(), controller.ExtendTenantTerm)
		}

		// UNIFYAPI-FORK: customer questions and messages. Customers see only
		// their own conversations; the inbox is AdminAuth. See
		// controller/unifyapi_support.go.
		supportRoute := apiRouter.Group("/support")
		{
			supportRoute.GET("/unread", middleware.UserAuth(), controller.SupportUnread)
			// The AI first responder: whether it is on, and the agent's
			// read-only callbacks (authenticated by its own signed token).
			supportRoute.GET("/ai", middleware.UserAuth(), controller.SupportAIStatus)
			agent := supportRoute.Group("/agent", middleware.CriticalRateLimit())
			agent.GET("/account", controller.SupportAgentAccount)
			agent.GET("/request/:rid", controller.SupportAgentRequest)
			mine := supportRoute.Group("/tickets", middleware.UserAuth())
			mine.GET("", controller.ListMySupportTickets)
			mine.POST("", controller.CreateSupportTicket)
			mine.GET("/:id", controller.GetMySupportTicket)
			mine.POST("/:id/messages", controller.AddMySupportMessage)
			mine.POST("/:id/close", controller.CloseMySupportTicket)
			mine.POST("/:id/ai", controller.AskSupportAI)
			mine.POST("/:id/handoff", controller.HandOffMySupportTicket)

			inbox := supportRoute.Group("/admin/tickets", middleware.AdminAuth())
			inbox.GET("", controller.ListSupportTickets)
			inbox.GET("/:id", controller.GetSupportTicket)
			inbox.POST("/:id/messages", controller.ReplySupportTicket)
			inbox.POST("/:id/status", controller.SetSupportTicketStatus)
		}

		redemptionRoute := apiRouter.Group("/redemption")
		redemptionRoute.Use(middleware.AdminAuth())
		{
			redemptionRoute.GET("/", controller.GetAllRedemptions)
			redemptionRoute.GET("/search", controller.SearchRedemptions)
			redemptionRoute.GET("/:id", controller.GetRedemption)
			redemptionRoute.POST("/", controller.AddRedemption)
			redemptionRoute.PUT("/", controller.UpdateRedemption)
			redemptionRoute.DELETE("/invalid", controller.DeleteInvalidRedemption)
			redemptionRoute.DELETE("/:id", controller.DeleteRedemption)
		}
		logRoute := apiRouter.Group("/log")
		logRoute.GET("/", middleware.AdminAuth(), controller.GetAllLogs)
		logRoute.GET("/stat", middleware.AdminAuth(), controller.GetLogsStat)
		logRoute.GET("/self/stat", middleware.UserAuth(), controller.GetLogsSelfStat)
		logRoute.GET("/channel_affinity_usage_cache", middleware.AdminAuth(), controller.GetChannelAffinityUsageCacheStats)
		logRoute.GET("/search", middleware.AdminAuth(), controller.SearchAllLogs)
		logRoute.GET("/self", middleware.UserAuth(), controller.GetUserLogs)
		logRoute.GET("/self/search", middleware.UserAuth(), middleware.SearchRateLimit(), controller.SearchUserLogs)

		systemTaskRoute := apiRouter.Group("/system-task")
		systemTaskRoute.Use(middleware.RootAuth())
		{
			systemTaskRoute.POST("/log-cleanup", controller.CreateLogCleanupSystemTask)
			systemTaskRoute.GET("/list", controller.ListSystemTasks)
			systemTaskRoute.GET("/current", controller.GetCurrentSystemTask)
			systemTaskRoute.GET("/:task_id", controller.GetSystemTask)
		}
		systemInfoRoute := apiRouter.Group("/system-info")
		systemInfoRoute.Use(middleware.RootAuth())
		{
			systemInfoRoute.GET("/instances", controller.ListSystemInstances)
			systemInfoRoute.DELETE("/stale-instances", controller.DeleteStaleSystemInstances)
			systemInfoRoute.DELETE("/instances/:node_name", controller.DeleteStaleSystemInstance)
		}

		dataRoute := apiRouter.Group("/data")
		dataRoute.GET("/", middleware.AdminAuth(), controller.GetAllQuotaDates)
		dataRoute.GET("/users", middleware.AdminAuth(), controller.GetQuotaDatesByUser)
		dataRoute.GET("/self", middleware.UserAuth(), controller.GetUserQuotaDates)
		dataRoute.GET("/flow", middleware.AdminAuth(), controller.GetAllFlowQuotaDates)
		dataRoute.GET("/flow/self", middleware.UserAuth(), controller.GetUserFlowQuotaDates)

		logRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			logRoute.GET("/token", middleware.TokenAuthReadOnly(), controller.GetLogByKey)
		}
		groupRoute := apiRouter.Group("/group")
		groupRoute.Use(middleware.AdminAuth())
		{
			groupRoute.GET("/", controller.GetGroups)
		}

		prefillGroupRoute := apiRouter.Group("/prefill_group")
		prefillGroupRoute.Use(middleware.AdminAuth())
		{
			prefillGroupRoute.GET("/", controller.GetPrefillGroups)
			prefillGroupRoute.POST("/", controller.CreatePrefillGroup)
			prefillGroupRoute.PUT("/", controller.UpdatePrefillGroup)
			prefillGroupRoute.DELETE("/:id", controller.DeletePrefillGroup)
		}

		mjRoute := apiRouter.Group("/mj")
		mjRoute.GET("/self", middleware.UserAuth(), controller.GetUserMidjourney)
		mjRoute.GET("/", middleware.AdminAuth(), controller.GetAllMidjourney)

		taskRoute := apiRouter.Group("/task")
		{
			taskRoute.GET("/self", middleware.UserAuth(), controller.GetUserTask)
			taskRoute.GET("/", middleware.AdminAuth(), controller.GetAllTask)
		}

		vendorRoute := apiRouter.Group("/vendors")
		vendorRoute.Use(middleware.AdminAuth())
		{
			vendorRoute.GET("/", controller.GetAllVendors)
			vendorRoute.GET("/search", controller.SearchVendors)
			vendorRoute.GET("/:id", controller.GetVendorMeta)
			vendorRoute.POST("/", controller.CreateVendorMeta)
			vendorRoute.PUT("/", controller.UpdateVendorMeta)
			vendorRoute.DELETE("/:id", controller.DeleteVendorMeta)
		}

		modelsRoute := apiRouter.Group("/models")
		modelsRoute.Use(middleware.AdminAuth())
		{
			modelsRoute.GET("/sync_upstream/preview", controller.SyncUpstreamPreview)
			modelsRoute.POST("/sync_upstream", controller.SyncUpstreamModels)
			modelsRoute.GET("/missing", controller.GetMissingModels)
			modelsRoute.GET("/", controller.GetAllModelsMeta)
			modelsRoute.GET("/search", controller.SearchModelsMeta)
			modelsRoute.GET("/:id", controller.GetModelMeta)
			modelsRoute.POST("/", controller.CreateModelMeta)
			modelsRoute.PUT("/", controller.UpdateModelMeta)
			modelsRoute.DELETE("/:id", controller.DeleteModelMeta)
		}

		// Deployments (model deployment management)
		deploymentsRoute := apiRouter.Group("/deployments")
		deploymentsRoute.Use(middleware.AdminAuth())
		{
			deploymentsRoute.GET("/settings", controller.GetModelDeploymentSettings)
			deploymentsRoute.POST("/settings/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/", controller.GetAllDeployments)
			deploymentsRoute.GET("/search", controller.SearchDeployments)
			deploymentsRoute.POST("/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/hardware-types", controller.GetHardwareTypes)
			deploymentsRoute.GET("/locations", controller.GetLocations)
			deploymentsRoute.GET("/available-replicas", controller.GetAvailableReplicas)
			deploymentsRoute.POST("/price-estimation", controller.GetPriceEstimation)
			deploymentsRoute.GET("/check-name", controller.CheckClusterNameAvailability)
			deploymentsRoute.POST("/", controller.CreateDeployment)

			deploymentsRoute.GET("/:id", controller.GetDeployment)
			deploymentsRoute.GET("/:id/logs", controller.GetDeploymentLogs)
			deploymentsRoute.GET("/:id/containers", controller.ListDeploymentContainers)
			deploymentsRoute.GET("/:id/containers/:container_id", controller.GetContainerDetails)
			deploymentsRoute.PUT("/:id", controller.UpdateDeployment)
			deploymentsRoute.PUT("/:id/name", controller.UpdateDeploymentName)
			deploymentsRoute.POST("/:id/extend", controller.ExtendDeployment)
			deploymentsRoute.DELETE("/:id", controller.DeleteDeployment)
		}
	}
}
