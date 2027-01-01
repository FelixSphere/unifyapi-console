package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	Id     int `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId int `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	// TenantId is the wallet this consumption was drawn from, stamped at write
	// time. top_ups has carried one since the tenant model landed; consume logs
	// did not, so attributing spend to a wallet meant joining through the
	// login's CURRENT tenant_id -- which loses every row of a login deleted or
	// moved since. 22.8M quota of one deleted login was unattributable in
	// production for exactly that reason. 0 on rows written before this column.
	TenantId         int    `json:"tenant_id" gorm:"index;default:0;column:tenant_id"`
	CreatedAt        int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type             int    `json:"type" gorm:"index:idx_created_at_type"`
	Content          string `json:"content"`
	Username         string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName        string `json:"token_name" gorm:"index;default:''"`
	ModelName        string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota            int    `json:"quota" gorm:"default:0"`
	PromptTokens     int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens int    `json:"completion_tokens" gorm:"default:0"`
	// CachedTokens is the subset of PromptTokens that was served from a prompt
	// cache.
	//
	// UNIFYAPI-FORK: promoted to a column. It was only ever inside the `other`
	// JSON blob, which meant reconciliation could not see it without parsing
	// every row -- and cached reads cost a tenth of fresh input at Anthropic, so
	// ignoring them overstates modelled upstream cost by up to 10x on
	// cache-heavy traffic and makes every margin look negative. Rows written
	// before this column exists read 0, which is the conservative direction:
	// cost is overstated, never understated.
	CachedTokens int `json:"cached_tokens" gorm:"default:0"`
	// CacheWriteTokens is the prompt-cache creation count. Vendors charge a
	// PREMIUM for these (Anthropic 1.25x input), and the customer is billed
	// that premium too, so leaving them out of modelled cost overstates margin
	// on exactly the traffic that writes cache.
	//
	// UNIFYAPI-FORK: promoted to a column for the same reason CachedTokens was
	// -- reconciliation cannot see inside the `other` blob.
	CacheWriteTokens int `json:"cache_write_tokens" gorm:"default:0"`
	// UsageSemantic says what PromptTokens means on this row, and it genuinely
	// differs by upstream: Anthropic reports fresh input only, while OpenAI
	// reports a total that already contains the cached reads. The billing
	// engine has always branched on this (service/text_quota.go); the cost
	// model did not, and subtracted cached tokens from a number that never
	// contained them.
	//
	// Empty on rows written before this column existed; treat as unknown
	// rather than assuming either vendor's convention.
	UsageSemantic string `json:"usage_semantic" gorm:"type:varchar(16);default:''"`
	UseTime       int    `json:"use_time" gorm:"default:0"`
	IsStream      bool   `json:"is_stream"`
	ChannelId     int    `json:"channel" gorm:"index"`
	// ChannelBaseURL snapshots the upstream endpoint that this request actually
	// hit. A channel can proxy models from several model authors (OpenRouter is
	// the common case), so the model catalog cannot identify who we owe. Keeping
	// the URL on the immutable consume log also prevents a later channel edit
	// from moving historical cost between suppliers.
	ChannelBaseURL    string `json:"channel_base_url" gorm:"type:varchar(512);default:''"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	return LOG_DB.Create(log).Error
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

// clientIPForLog is c.ClientIP() with the one nil dereference that matters
// made survivable. gin's ClientIP reads c.Request.RemoteAddr without checking
// it, and until this file recorded the address unconditionally that branch was
// reachable only for a login that had opted in -- which no login ever had, so
// it had never run in production at all. It now runs on every billed request,
// inside the writer that turns a deducted quota into a billable row. A panic
// there loses the row and the money with it; an empty address loses neither.
func clientIPForLog(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	return c.ClientIP()
}

// userWantsIpInLogs reports whether this login asked to see the client IP on
// its own log rows. It governs DISPLAY only: the platform records the IP on
// every relay log either way, because resolving an address to an account is
// how a support report or an abuse report gets answered at all, and that
// question is asked after the fact, when an unrecorded address is gone for
// good.
func userWantsIpInLogs(userId int) bool {
	setting, err := GetUserSetting(userId, false)
	if err != nil {
		return false
	}
	return setting.RecordIpLog
}

func formatUserLogs(logs []*Log, startIdx int, showIp bool) {
	for i := range logs {
		logs[i].ChannelName = ""
		// UNIFYAPI-FORK: the channel id and the snapshotted upstream origin
		// say who the upstream is. Measured on production 2026-12-05: a
		// customer's own /api/log/self returned channel 383 and
		// "channel_base_url":"https://openrouter.ai/api", and a customer has
		// already presented that page as proof of our supplier chain.
		logs[i].ChannelId = 0
		logs[i].ChannelBaseURL = ""
		// Only the relay rows. A login or audit row has carried its address
		// since long before this switch meant anything, and the user can see
		// it today; hiding it now would take away something that works.
		if !showIp && (logs[i].Type == LogTypeConsume || logs[i].Type == LogTypeError) {
			logs[i].Ip = ""
		}
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// Remove operation-audit details (operator/route info), admin-only.
			delete(otherMap, "audit_info")
			// UNIFYAPI-FORK: which upstream model a channel maps a request to
			// says who the upstream is. The log's own model_name is the one
			// the user asked for.
			delete(otherMap, "is_model_mapped")
			delete(otherMap, "upstream_model_name")
			// UNIFYAPI-FORK: the same for other.sla. Which channels were
			// tried and the model id sent upstream say who the upstream is;
			// the outcome itself (status, attempts, switched, timings,
			// upstream_status, upstream_kind, refused_by) is the customer's
			// own request and stays.
			if sla, ok := otherMap["sla"].(map[string]interface{}); ok {
				delete(sla, "channels")
				delete(sla, "upstream_model")
				delete(sla, "breaker_skipped")
			}
			// delete(otherMap, "reject_reason")
			// delete(otherMap, "stream_status")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
	}
	assignDisplayLogIds(logs, startIdx)
}

func GetLogByTokenId(tokenId int, viewerUserId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = withoutRetriedAttempts(LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId)).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0, userWantsIpInLogs(viewerUserId))
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo 记录操作日志，并将管理员相关信息存入 Other.admin_info，
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if len(adminInfo) > 0 {
		other := map[string]interface{}{
			"admin_info": adminInfo,
		}
		log.Other = common.MapToJsonStr(other)
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// buildOpField 构建语言无关的操作描述（写入 Other.op）。
// 前端依据 action(稳定操作标识) + params(结构化参数) 在渲染期用 i18n 本地化展示，
// 因此不在数据库中存储自然语言句子。
func buildOpField(action string, params map[string]interface{}) map[string]interface{} {
	op := map[string]interface{}{
		"action": action,
	}
	if len(params) > 0 {
		op["params"] = params
	}
	return op
}

// RecordLoginLog 记录用户登录成功的审计日志（type=LogTypeLogin）。
// username 由调用方传入（登录流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// extra 可携带 login_method、user_agent 等附加信息（普通用户可见）。
func RecordLoginLog(userId int, username string, content string, ip string, action string, params map[string]interface{}, extra map[string]interface{}) {
	other := map[string]interface{}{}
	for k, v := range extra {
		other[k] = v
	}
	other["op"] = buildOpField(action, params)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeLogin,
		Content:   content,
		Ip:        ip,
		Other:     common.MapToJsonStr(other),
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record login log: " + err.Error())
	}
}

// RecordOperationAuditLog 记录管理/高危操作审计日志（type=LogTypeManage）。
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId int, content string, ip string, action string, params map[string]interface{}, adminInfo map[string]interface{}, auditInfo map[string]interface{}) {
	username, _ := GetUsernameById(logUserId, false)
	other := map[string]interface{}{
		"op": buildOpField(action, params),
	}
	if len(adminInfo) > 0 {
		other["admin_info"] = adminInfo
	}
	if len(auditInfo) > 0 {
		other["audit_info"] = auditInfo
	}
	log := &Log{
		UserId:    logUserId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeManage,
		Content:   content,
		Ip:        ip,
		Other:     common.MapToJsonStr(other),
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record operation audit log: " + err.Error())
	}
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	adminInfo := map[string]interface{}{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	}
	other := map[string]interface{}{
		"admin_info": adminInfo,
	}
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     common.MapToJsonStr(other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other map[string]interface{}) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.MapToJsonStr(other)
	log := &Log{
		UserId:            userId,
		Username:          username,
		CreatedAt:         common.GetTimestamp(),
		Type:              LogTypeError,
		Content:           content,
		PromptTokens:      0,
		CompletionTokens:  0,
		TokenName:         tokenName,
		ModelName:         modelName,
		Quota:             0,
		ChannelId:         channelId,
		TokenId:           tokenId,
		UseTime:           useTimeSeconds,
		IsStream:          isStream,
		Group:             group,
		Ip:                clientIPForLog(c),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int                    `json:"channel_id"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	ModelName        string                 `json:"model_name"`
	TokenName        string                 `json:"token_name"`
	Quota            int                    `json:"quota"`
	Content          string                 `json:"content"`
	TokenId          int                    `json:"token_id"`
	UseTimeSeconds   int                    `json:"use_time_seconds"`
	IsStream         bool                   `json:"is_stream"`
	Group            string                 `json:"group"`
	Other            map[string]interface{} `json:"other"`
}

// cachedTokensFromOther pulls the cached-prompt-token count out of the log's
// `other` map so it can be stored as a column.
//
// The value arrives as whatever the JSON round-trip produced, so int and
// float64 both have to be handled -- GenerateTextOtherInfo writes an int, but
// the same map is rebuilt from JSON on some paths.
func cachedTokensFromOther(other map[string]interface{}) int {
	raw, ok := other["cache_tokens"]
	if !ok {
		return 0
	}
	switch typed := raw.(type) {
	case int:
		return maxInt(typed, 0)
	case int64:
		return maxInt(int(typed), 0)
	case float64:
		return maxInt(int(typed), 0)
	default:
		return 0
	}
}

// cacheWriteTokensFromOther pulls the prompt-cache creation count out of the
// log's `other` map so it can be stored as a column.
func cacheWriteTokensFromOther(other map[string]interface{}) int {
	raw, ok := other["cache_creation_tokens"]
	if !ok {
		return 0
	}
	switch typed := raw.(type) {
	case int:
		return maxInt(typed, 0)
	case int64:
		return maxInt(int(typed), 0)
	case float64:
		return maxInt(int(typed), 0)
	default:
		return 0
	}
}

// usageSemanticFromOther reports which vendor convention PromptTokens follows.
//
// Two markers exist because they were added at different times: the explicit
// `usage_semantic` string, and the older `claude` bool that the Claude log
// builder still sets. Both are read so a row is classified whichever one it
// carries; an unmarked row stays empty and is priced as unknown.
func usageSemanticFromOther(other map[string]interface{}) string {
	if raw, ok := other["usage_semantic"]; ok {
		if semantic, ok := raw.(string); ok && semantic != "" {
			return semantic
		}
	}
	if raw, ok := other["claude"]; ok {
		if isClaude, ok := raw.(bool); ok && isClaude {
			return ratio_setting.UsageSemanticAnthropic
		}
	}
	return ""
}

func maxInt(value, floor int) int {
	if value < floor {
		return floor
	}
	return value
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	// UNIFYAPI-BRAND: count this request's tokens against the channel's TPM
	// window. Here rather than earlier because completion length is only known
	// once the upstream has answered -- so a channel can overshoot by at most
	// one request, which is inherent to token limiting, not a gap.
	// UNIFYAPI-FORK: in the model's own window when the channel limits it
	// per model (unifyapi_channel_model_rate_limit.go), keyed by the name the
	// client asked for, which is the name selection routed by.
	RecordChannelModelTokens(c, params.ChannelId, channelLimitModelName(c, params.ModelName), params.PromptTokens+params.CompletionTokens)
	// UNIFYAPI-FORK: and against the surge window of a group that is watched
	// by tokens. A no-op for every other request.
	common.RecordSurgeTokens(c, params.PromptTokens+params.CompletionTokens)
	// UNIFYAPI-FORK: and against this user's own allowance on that channel.
	RecordChannelUserTokens(c, userId, params.ChannelId, params.PromptTokens+params.CompletionTokens)

	// UNIFYAPI-BRAND: and against the caller's own token window, for the TPM
	// limiter in middleware/model_token_rate_limit.go.
	RecordUserTokens(c, userId, params.PromptTokens+params.CompletionTokens)

	// UNIFYAPI-FORK: draw the supplier credit lot down before anything can
	// return early. Pool accounting protects the supplier's balance and must
	// run even when consume logging itself is switched off.
	RecordCreditSupplyConsumption(CreditSupplyUsage{
		ChannelId: params.ChannelId,
		ModelName: params.ModelName,
		TokenUsage: ratio_setting.TokenUsage{
			PromptTokens:     int64(params.PromptTokens),
			CachedTokens:     int64(cachedTokensFromOther(params.Other)),
			CacheWriteTokens: int64(cacheWriteTokensFromOther(params.Other)),
			CompletionTokens: int64(params.CompletionTokens),
			Semantic:         usageSemanticFromOther(params.Other),
		},
		QuotaCharged: params.Quota,
	})
	if !common.LogConsumeEnabled {
		return
	}
	// UNIFYAPI-FORK: logs.group is the customer/company dimension used by
	// statements and profit reports. Never let a token routing group replace it.
	// Callers normally attribute this explicitly; the context check is a final
	// safety net for every legacy and future consume-log path.
	if customerGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup); customerGroup != "" {
		if params.Group != "" && params.Group != customerGroup {
			if params.Other == nil {
				params.Other = map[string]interface{}{}
			}
			if _, exists := params.Other["routing_group"]; !exists {
				params.Other["routing_group"] = params.Group
			}
		}
		params.Group = customerGroup
	}
	// UNIFYAPI-FORK: which vendors the key was for ("google,zai"), shown to
	// the customer next to the key name in their usage log.
	if tokenVendor := common.GetContextKeyString(c, constant.ContextKeyTokenVendor); tokenVendor != "" {
		if params.Other == nil {
			params.Other = map[string]interface{}{}
		}
		params.Other["token_vendor"] = tokenVendor
	}
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	otherStr := common.MapToJsonStr(params.Other)
	// Resolved once here so the row records the wallet it was actually drawn
	// from; the resolver is cached, and an unresolvable login stamps 0.
	wallet, walletErr := ResolveBillingEntity(userId)
	log := &Log{
		UserId:            userId,
		TenantId:          wallet.TenantId,
		Username:          username,
		CreatedAt:         createdAt,
		Type:              LogTypeConsume,
		Content:           params.Content,
		PromptTokens:      params.PromptTokens,
		CompletionTokens:  params.CompletionTokens,
		CachedTokens:      cachedTokensFromOther(params.Other),
		CacheWriteTokens:  cacheWriteTokensFromOther(params.Other),
		UsageSemantic:     usageSemanticFromOther(params.Other),
		TokenName:         params.TokenName,
		ModelName:         params.ModelName,
		Quota:             params.Quota,
		ChannelId:         params.ChannelId,
		ChannelBaseURL:    NormalizeChannelBaseURL(common.GetContextKeyString(c, constant.ContextKeyChannelBaseUrl)),
		TokenId:           params.TokenId,
		UseTime:           params.UseTimeSeconds,
		IsStream:          params.IsStream,
		Group:             params.Group,
		Ip:                clientIPForLog(c),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	// UNIFYAPI-FORK: this row is what invoices and reconciliation read; a
	// refused connection retries and then parks it rather than dropping it.
	// See settlement_outbox.go.
	err := createConsumeLogDurably(log, walletErr)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	if common.DataExportEnabled {
		LogQuotaData(QuotaDataLogParams{
			UserID:    userId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			TokenUsed: params.PromptTokens + params.CompletionTokens,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  common.NodeName,
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     map[string]interface{}
	NodeName  string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   params.Content,
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     common.MapToJsonStr(params.Other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:    params.UserId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			UseGroup:  params.Group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  nodeName,
		})
	}
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.user_id = ?", userId)
	} else {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, logType)
	}
	tx = withoutRetriedAttempts(tx)

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("failed to query logs")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("failed to query logs")
	}

	formatUserLogs(logs, startIdx, userWantsIpInLogs(userId))
	return logs, total, err
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string) (stat Stat, err error) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(quota), 0) quota")

	// 为rpm和tpm创建单独的查询
	rpmTpmQuery := LOG_DB.Table("logs").Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm")

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)

	// 只统计最近60秒的rpm和tpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	// 执行查询
	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError("failed to query log stat: " + err.Error())
		return stat, errors.New("failed to query statistics")
	}
	if err := rpmTpmQuery.Scan(&stat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("failed to query statistics")
	}

	return stat, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}
