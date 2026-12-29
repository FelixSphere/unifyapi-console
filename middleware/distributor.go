package middleware

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type ModelRequest struct {
	Model string `json:"model"`
	Group string `json:"group,omitempty"`
}

func Distribute() func(c *gin.Context) {
	return func(c *gin.Context) {
		// UNIFYAPI-FORK: a half-open channel's probe slot taken for a request
		// that never attempted the channel goes back when the request ends.
		defer service.ReleaseUnusedBreakerProbes(c)
		var channel *model.Channel
		// UNIFYAPI-FORK: the group the channel was selected from, kept for
		// service.SettleChannelAffinity after the request.
		var affinityGroup string
		channelId, ok := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId)
		modelRequest, shouldSelectChannel, err := getModelRequest(c)
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
			return
		}
		// UNIFYAPI-FORK: named on the usage-log row if this request is refused.
		if modelRequest != nil {
			noteRequestedModel(c, modelRequest.Model)
		}
		// UNIFYAPI-FORK: a vendor key calls only its vendor's models, decided
		// per request so a model added to the vendor later is callable. A key
		// with no vendor is unchanged. See service/unifyapi_token_vendor.go.
		// A remix names no model; relay.ResolveOriginTask checks the stored
		// task's model instead.
		if modelRequest != nil && modelRequest.Model != "" {
			if refusal := service.TokenVendorRefusal(c, modelRequest.Model); refusal != "" {
				abortWithOpenAiMessage(c, http.StatusForbidden, refusal)
				return
			}
		}
		if ok {
			id, err := strconv.Atoi(channelId.(string))
			if err != nil {
				abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidChannelId))
				return
			}
			channel, err = model.GetChannelById(id, true)
			if err != nil {
				abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidChannelId))
				return
			}
			if channel.Status != common.ChannelStatusEnabled {
				abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorChannelDisabled))
				return
			}
			// UNIFYAPI-FORK: a key pinned to a channel has nowhere else to go,
			// so a channel that is full, or that this user has used up their
			// allowance on, refuses it here.
			if shouldSelectChannel {
				pinnedModel := ""
				if modelRequest != nil {
					pinnedModel = modelRequest.Model
				}
				switch service.AdmitSelectedChannelForModel(c, channel, pinnedModel) {
				case service.ChannelHardLimited:
					abortChannelHardRateLimited(c, pinnedModel)
					return
				case service.ChannelUserLimited:
					abortChannelUserRateLimited(c, pinnedModel)
					return
				}
			}
		} else {
			// Select a channel for the user
			// check token model mapping
			modelLimitEnable := common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled)
			if modelLimitEnable {
				s, ok := common.GetContextKey(c, constant.ContextKeyTokenModelLimit)
				if !ok {
					// token model limit is empty, all models are not allowed
					abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorTokenNoModelAccess))
					return
				}
				var tokenModelLimit map[string]bool
				tokenModelLimit, ok = s.(map[string]bool)
				if !ok {
					tokenModelLimit = map[string]bool{}
				}
				matchName := ratio_setting.FormatMatchingModelName(modelRequest.Model) // match gpts & thinking-*
				if _, ok := tokenModelLimit[matchName]; !ok {
					abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorTokenModelForbidden, map[string]any{"Model": modelRequest.Model}))
					return
				}
			}

			if shouldSelectChannel {
				if modelRequest.Model == "" {
					abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorModelNameRequired))
					return
				}
				var selectGroup string
				usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
				// check path is /pg/chat/completions
				if strings.HasPrefix(c.Request.URL.Path, "/pg/chat/completions") {
					playgroundRequest := &dto.PlayGroundRequest{}
					err = common.UnmarshalBodyReusable(c, playgroundRequest)
					if err != nil {
						abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidPlayground, map[string]any{"Error": err.Error()}))
						return
					}
					if playgroundRequest.Group != "" {
						// What may be BILLED UNDER, not what the catalogue may
						// show: `default` stays visible so the public pricing
						// page renders, but it carries the new-customer
						// discount and must not be a group a customer can
						// switch a request to.
						if !service.IsUserBillableGroup(usingGroup, playgroundRequest.Group) && playgroundRequest.Group != usingGroup {
							abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorGroupAccessDenied))
							return
						}
						usingGroup = playgroundRequest.Group
						common.SetContextKey(c, constant.ContextKeyUsingGroup, usingGroup)
					}
				}
				// UNIFYAPI-FORK: promotional grants choose an existing dedicated
				// routing group. If the pool has no usable channel/inventory we clear
				// the grant context and fall back to the caller's normal paid group.
				normalUsingGroup := usingGroup
				var creditRoute *model.CreditPoolRoute
				userId := common.GetContextKeyInt(c, constant.ContextKeyUserId)
				if route, routeErr := model.ResolveCreditPoolRoute(userId, modelRequest.Model); routeErr != nil {
					logger.LogWarn(c, "credit pool route lookup failed: "+routeErr.Error())
				} else if route != nil {
					creditRoute = route
					usingGroup = route.RoutingGroup
					pricingGroup := normalUsingGroup
					if pricingGroup == "auto" {
						pricingGroup = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
					}
					common.SetContextKey(c, constant.ContextKeyUsingGroup, usingGroup)
					common.SetContextKey(c, constant.ContextKeyCreditPoolId, route.PoolId)
					common.SetContextKey(c, constant.ContextKeyCreditGrantId, route.GrantId)
					common.SetContextKey(c, constant.ContextKeyCreditPricingGroup, pricingGroup)
				}

				routing := routingGroup(c, usingGroup)
				if preferredChannelID, found := service.GetPreferredChannelByAffinity(c, modelRequest.Model, routing); found {
					affinityUsable := false
					preferred, err := model.CacheGetChannel(preferredChannelID)
					// UNIFYAPI-FORK: affinity does not outrank a hard limit or
					// the user's own allowance. The channel is passed over for
					// this request only; the affinity entry is not cleared.
					preferredUsable := err == nil && preferred != nil && preferred.Status == common.ChannelStatusEnabled &&
						channelSupportsRequestPath(preferred, c.Request.URL.Path, modelRequest.Model)
					// UNIFYAPI-FORK: nor an open circuit breaker. Selection
					// below still falls back to this channel when it is the
					// only one that can serve.
					affinityBreakerOpen := preferredUsable && !service.AdmitPreferredChannelBreaker(c, preferred.Id)
					affinityHardLimited := preferredUsable && !affinityBreakerOpen &&
						affinityServesRequest(c, routing, usingGroup, modelRequest.Model, preferred.Id) &&
						service.AdmitSelectedChannelForModel(c, preferred, modelRequest.Model) != service.ChannelAdmitted
					if preferredUsable && !affinityHardLimited && !affinityBreakerOpen {
						if routing == "auto" {
							userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
							autoGroups := service.GetRequestAutoGroups(c, userGroup)
							for _, g := range autoGroups {
								if model.IsChannelEnabledForGroupModel(g, modelRequest.Model, preferred.Id) {
									selectGroup = g
									common.SetContextKey(c, constant.ContextKeyAutoGroup, g)
									channel = preferred
									affinityUsable = true
									service.MarkChannelAffinityUsed(c, g, preferred.Id)
									break
								}
							}
						} else if model.IsChannelEnabledForGroupModel(usingGroup, modelRequest.Model, preferred.Id) {
							channel = preferred
							selectGroup = usingGroup
							affinityUsable = true
							service.MarkChannelAffinityUsed(c, usingGroup, preferred.Id)
						}
					}
					if !affinityUsable && !affinityHardLimited && !affinityBreakerOpen && !service.ShouldKeepChannelAffinityOnChannelDisabled() {
						service.ClearCurrentChannelAffinityCache(c)
					}
				}

				if channel == nil {
					channel, selectGroup, err = service.CacheGetRandomSatisfiedChannel(&service.RetryParam{
						Ctx:         c,
						ModelName:   modelRequest.Model,
						TokenGroup:  routingGroup(c, usingGroup),
						RequestPath: c.Request.URL.Path,
						Retry:       common.GetPointer(0),
					})
				}

				poolChannelUsable := false
				if creditRoute != nil && channel != nil && err == nil {
					poolChannelUsable, err = model.CreditPoolChannelHasInventory(creditRoute.PoolId, channel.Id)
				}
				if creditRoute != nil && (!poolChannelUsable || err != nil || channel == nil) {
					// A missing/depleted promotional route must never silently consume a
					// grant on an unrelated channel. Continue through the normal paid path.
					creditRoute = nil
					channel = nil
					err = nil
					usingGroup = normalUsingGroup
					selectGroup = ""
					common.SetContextKey(c, constant.ContextKeyUsingGroup, usingGroup)
					common.SetContextKey(c, constant.ContextKeyCreditPoolId, 0)
					common.SetContextKey(c, constant.ContextKeyCreditGrantId, 0)
					common.SetContextKey(c, constant.ContextKeyCreditPricingGroup, "")
					channel, selectGroup, err = service.CacheGetRandomSatisfiedChannel(&service.RetryParam{
						Ctx:         c,
						ModelName:   modelRequest.Model,
						TokenGroup:  routingGroup(c, usingGroup),
						RequestPath: c.Request.URL.Path,
						Retry:       common.GetPointer(0),
					})
				}

				if errors.Is(err, model.ErrChannelHardRateLimited) {
					abortChannelHardRateLimited(c, modelRequest.Model)
					return
				}
				if errors.Is(err, model.ErrChannelUserRateLimited) {
					abortChannelUserRateLimited(c, modelRequest.Model)
					return
				}
				if err != nil {
					// UNIFYAPI-FORK: a name we do not serve is the caller's
					// mistake, not our outage. Answering 503 made SDKs retry a
					// typo with backoff -- it reads to the customer as an
					// outage -- and counted it against our own 5xx alarm, so a
					// broken integration paged our on-call. OpenRouter answers
					// 400 "is not a valid model ID" for the same request.
					if !model.ModelIsServed(modelRequest.Model) {
						abortWithOpenAiMessage(c, http.StatusBadRequest,
							i18n.T(c, i18n.MsgDistributorUnknownModel, map[string]any{"Model": modelRequest.Model}),
							types.ErrorCodeModelNotFound)
						return
					}
					// UNIFYAPI-FORK: the routing group stays server-side. It was
					// in the customer-facing body as "under group auto
					// (distributor)", which names an internal routing concept
					// the caller cannot act on. It is still worth having when
					// someone asks why a model would not route, so it moves to
					// the log rather than being dropped.
					showGroup := routingGroup(c, usingGroup)
					if showGroup == "auto" {
						showGroup = fmt.Sprintf("auto(%s)", selectGroup)
					}
					logger.LogWarn(c, fmt.Sprintf("no channel for model %q in group %q: %v",
						modelRequest.Model, showGroup, err))
					message := i18n.T(c, i18n.MsgDistributorGetChannelFailed, map[string]any{"Model": modelRequest.Model, "Error": err.Error()})
					// 如果错误，但是渠道不为空，说明是数据库一致性问题
					//if channel != nil {
					//	common.SysError(fmt.Sprintf("渠道不存在：%d", channel.Id))
					//	message = "数据库一致性已被破坏，请联系管理员"
					//}
					abortWithOpenAiMessage(c, http.StatusServiceUnavailable, message, types.ErrorCodeModelNotFound)
					return
				}
				if channel == nil {
					if !model.ModelIsServed(modelRequest.Model) {
						abortWithOpenAiMessage(c, http.StatusBadRequest,
							i18n.T(c, i18n.MsgDistributorUnknownModel, map[string]any{"Model": modelRequest.Model}),
							types.ErrorCodeModelNotFound)
						return
					}
					abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgDistributorNoAvailableChannel, map[string]any{"Model": modelRequest.Model}), types.ErrorCodeModelNotFound)
					return
				}
				affinityGroup = selectGroup
			}
		}
		common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
		SetupContextForSelectedChannel(c, channel, modelRequest.Model)
		// UNIFYAPI-FORK: past this point controller/relay.go logs its own errors.
		markReachedRelay(c)
		c.Next()
		// UNIFYAPI-FORK: upstream refreshed the affinity entry here after any
		// response below 400. A stream that failed after its 200 refreshed it
		// too, so a key never left a channel that kept failing it.
		if channel != nil {
			service.SettleChannelAffinity(c, channel.Id, affinityGroup)
		}
	}
}

// affinityServesRequest reports whether the affinity channel would actually
// be used for this request, so that only a request it would serve is counted
// against its hard limit. UNIFYAPI-FORK.
func affinityServesRequest(c *gin.Context, routing string, usingGroup string, modelName string, channelId int) bool {
	if routing != "auto" {
		return model.IsChannelEnabledForGroupModel(usingGroup, modelName, channelId)
	}
	for _, g := range service.GetRequestAutoGroups(c, common.GetContextKeyString(c, constant.ContextKeyUserGroup)) {
		if model.IsChannelEnabledForGroupModel(g, modelName, channelId) {
			return true
		}
	}
	return false
}

// channelSupportsRequestPath reports whether a channel can serve the request path.
// Only Advanced Custom (type 58) channels are path-checked; all other channel types
// always pass. A type-58 channel is usable only when one of its routes matches.
// routingGroup is the group channel selection searches, as distinct from the
// group that prices the request.
//
// UNIFYAPI-FORK: auth keeps ContextKeyUsingGroup = the user's own group for an
// `auto` token, so customer pricing stays attached to the owning company. But
// channel selection walks the Auto list only when it is handed the literal
// "auto" -- and nothing was handing it that. Every API request from an `auto`
// token was searched in the user's own group alone; customers whose group
// carries channels never noticed, and a `default` user (1 model in their group)
// was refused for everything else. Restoring "auto" here, and only here, gives
// selection the routing instruction while pricing keeps the user's group; the
// selected Auto group still reaches pricing through ContextKeyAutoGroup.
//
// Playground and credit-pool routes set usingGroup to something other than the
// user's group on purpose; those are left exactly as they are.
func routingGroup(c *gin.Context, usingGroup string) string {
	if usingGroup == "auto" {
		return usingGroup
	}
	if common.GetContextKeyString(c, constant.ContextKeyTokenGroup) == "auto" &&
		usingGroup == common.GetContextKeyString(c, constant.ContextKeyUserGroup) {
		return "auto"
	}
	return usingGroup
}

func channelSupportsRequestPath(channel *model.Channel, requestPath string, requestModel string) bool {
	if channel == nil {
		return false
	}
	if channel.Type != constant.ChannelTypeAdvancedCustom {
		return true
	}
	config := channel.GetOtherSettings().AdvancedCustom
	return config != nil && config.SupportsPathForModel(requestPath, requestModel)
}

// getModelFromRequest 从请求中读取模型信息
// 根据 Content-Type 自动处理：
// - application/json
// - application/x-www-form-urlencoded
// - multipart/form-data
func getModelFromRequest(c *gin.Context) (*ModelRequest, error) {
	if strings.HasPrefix(c.Request.Header.Get("Content-Type"), "application/json") {
		modelRequest, err := getModelFromJSONBody(c)
		if err != nil {
			return nil, errors.New(i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
		}
		return modelRequest, nil
	}

	var modelRequest ModelRequest
	err := common.UnmarshalBodyReusable(c, &modelRequest)
	if err != nil {
		return nil, errors.New(i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
	}
	return &modelRequest, nil
}

func getModelFromJSONBody(c *gin.Context) (*ModelRequest, error) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, err
	}
	requestBody, err := storage.Bytes()
	if err != nil {
		return nil, err
	}
	if !gjson.ValidBytes(requestBody) {
		return nil, errors.New("invalid JSON request body")
	}

	values := gjson.GetManyBytes(requestBody, "model", "group")
	model, err := getJSONStringValue(values[0], "model")
	if err != nil {
		return nil, err
	}
	group, err := getJSONStringValue(values[1], "group")
	if err != nil {
		return nil, err
	}

	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		return nil, seekErr
	}
	c.Request.Body = io.NopCloser(storage)

	return &ModelRequest{
		Model: model,
		Group: group,
	}, nil
}

func getJSONStringValue(result gjson.Result, field string) (string, error) {
	if !result.Exists() || result.Type == gjson.Null {
		return "", nil
	}
	if result.Type != gjson.String {
		return "", fmt.Errorf("field %s must be a string", field)
	}
	return result.String(), nil
}

func getModelRequest(c *gin.Context) (*ModelRequest, bool, error) {
	var modelRequest ModelRequest
	shouldSelectChannel := true
	var err error
	if strings.Contains(c.Request.URL.Path, "/mj/") {
		relayMode := relayconstant.Path2RelayModeMidjourney(c.Request.URL.Path)
		if relayMode == relayconstant.RelayModeMidjourneyTaskFetch ||
			relayMode == relayconstant.RelayModeMidjourneyTaskFetchByCondition ||
			relayMode == relayconstant.RelayModeMidjourneyNotify ||
			relayMode == relayconstant.RelayModeMidjourneyTaskImageSeed {
			shouldSelectChannel = false
		} else {
			midjourneyRequest := taskdto.MidjourneyRequest{}
			err = common.UnmarshalBodyReusable(c, &midjourneyRequest)
			if err != nil {
				return nil, false, errors.New(i18n.T(c, i18n.MsgDistributorInvalidMidjourney, map[string]any{"Error": err.Error()}))
			}
			midjourneyModel, mjErr, success := service.GetMjRequestModel(relayMode, &midjourneyRequest)
			if mjErr != nil {
				return nil, false, fmt.Errorf("%s", mjErr.Description)
			}
			if midjourneyModel == "" {
				if !success {
					return nil, false, fmt.Errorf("%s", i18n.T(c, i18n.MsgDistributorInvalidParseModel))
				} else {
					// task fetch, task fetch by condition, notify
					shouldSelectChannel = false
				}
			}
			modelRequest.Model = midjourneyModel
		}
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/suno/") {
		relayMode := relayconstant.Path2RelaySuno(c.Request.Method, c.Request.URL.Path)
		if relayMode == relayconstant.RelayModeSunoFetch ||
			relayMode == relayconstant.RelayModeSunoFetchByID {
			shouldSelectChannel = false
		} else {
			modelName := service.CoverTaskActionToModelName(constant.TaskPlatformSuno, c.Param("action"))
			modelRequest.Model = modelName
		}
		c.Set("platform", string(constant.TaskPlatformSuno))
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/v1/videos/") && strings.HasSuffix(c.Request.URL.Path, "/remix") {
		relayMode := relayconstant.RelayModeVideoSubmit
		c.Set("relay_mode", relayMode)
		shouldSelectChannel = false
	} else if strings.Contains(c.Request.URL.Path, "/v1/videos") {
		//curl https://api.openai.com/v1/videos \
		//  -H "Authorization: Bearer $OPENAI_API_KEY" \
		//  -F "model=sora-2" \
		//  -F "prompt=A calico cat playing a piano on stage"
		//	-F input_reference="@image.jpg"
		relayMode := relayconstant.RelayModeUnknown
		if c.Request.Method == http.MethodPost {
			relayMode = relayconstant.RelayModeVideoSubmit
			req, err := getModelFromRequest(c)
			if err != nil {
				return nil, false, err
			}
			if req != nil {
				modelRequest.Model = req.Model
			}
		} else if c.Request.Method == http.MethodGet {
			relayMode = relayconstant.RelayModeVideoFetchByID
			shouldSelectChannel = false
			modelRequest.Model = getTaskOriginModelName(c)
		}
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/v1/video/generations") {
		relayMode := relayconstant.RelayModeUnknown
		if c.Request.Method == http.MethodPost {
			req, err := getModelFromRequest(c)
			if err != nil {
				return nil, false, err
			}
			modelRequest.Model = req.Model
			relayMode = relayconstant.RelayModeVideoSubmit
		} else if c.Request.Method == http.MethodGet {
			relayMode = relayconstant.RelayModeVideoFetchByID
			shouldSelectChannel = false
			modelRequest.Model = getTaskOriginModelName(c)
		}
		if _, ok := c.Get("relay_mode"); !ok {
			c.Set("relay_mode", relayMode)
		}
	} else if strings.HasPrefix(c.Request.URL.Path, "/v1beta/models/") || strings.HasPrefix(c.Request.URL.Path, "/v1/models/") {
		// Gemini API 路径处理: /v1beta/models/gemini-2.0-flash:generateContent
		relayMode := relayconstant.RelayModeGemini
		modelName := extractModelNameFromGeminiPath(c.Request.URL.Path)
		if modelName != "" {
			modelRequest.Model = modelName
		}
		c.Set("relay_mode", relayMode)
	} else if !strings.HasPrefix(c.Request.URL.Path, "/v1/audio/transcriptions") && !strings.Contains(c.Request.Header.Get("Content-Type"), "multipart/form-data") {
		req, err := getModelFromRequest(c)
		if err != nil {
			return nil, false, err
		}
		modelRequest.Model = req.Model
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/realtime") {
		//wss://api.openai.com/v1/realtime?model=gpt-4o-realtime-preview-2024-10-01
		modelRequest.Model = c.Query("model")
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/moderations") {
		if modelRequest.Model == "" {
			modelRequest.Model = "text-moderation-stable"
		}
	}
	if strings.HasSuffix(c.Request.URL.Path, "embeddings") {
		if modelRequest.Model == "" {
			modelRequest.Model = c.Param("model")
		}
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/images/generations") {
		// UNIFYAPI-FORK: a request that names no model is told so. Upstream
		// assumes "dall-e", which nothing here serves, so a vendor key was
		// refused for a model its owner never asked for.
		if modelRequest.Model == "" {
			return nil, false, errors.New(i18n.T(c, i18n.MsgDistributorModelNameRequired))
		}
	} else if strings.HasPrefix(c.Request.URL.Path, "/v1/images/edits") {
		//modelRequest.Model = common.GetStringIfEmpty(c.PostForm("model"), "gpt-image-1")
		contentType := c.ContentType()
		if slices.Contains([]string{gin.MIMEPOSTForm, gin.MIMEMultipartPOSTForm}, contentType) {
			req, err := getModelFromRequest(c)
			if err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
		}
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/audio") {
		relayMode := relayconstant.RelayModeAudioSpeech
		if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/speech") {

			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "tts-1")
		} else if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/translations") {
			// 先尝试从请求读取
			if req, err := getModelFromRequest(c); err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "whisper-1")
			relayMode = relayconstant.RelayModeAudioTranslation
		} else if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/transcriptions") {
			// 先尝试从请求读取
			if req, err := getModelFromRequest(c); err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "whisper-1")
			relayMode = relayconstant.RelayModeAudioTranscription
		}
		c.Set("relay_mode", relayMode)
	}
	if strings.HasPrefix(c.Request.URL.Path, "/pg/chat/completions") {
		// playground chat completions
		req, err := getModelFromRequest(c)
		if err != nil {
			return nil, false, err
		}
		modelRequest.Model = req.Model
		modelRequest.Group = req.Group
		common.SetContextKey(c, constant.ContextKeyTokenGroup, modelRequest.Group)
	}

	if strings.HasPrefix(c.Request.URL.Path, "/v1/responses/compact") && modelRequest.Model != "" {
		modelRequest.Model = ratio_setting.WithCompactModelSuffix(modelRequest.Model)
	}
	return &modelRequest, shouldSelectChannel, nil
}

// 修复 #4834: GET /v1/video/generations/:task_id && /v1/video/:task_id 此前不解析 model，
// 当 token 启用「可用模型限制」时，下游 modelLimitEnable 校验会因
// modelRequest.Model 为空而误报 "This token has no access to model"。
// 从已存储的任务记录中回填 OriginModelName 即可让校验走在正确的模型上。
func getTaskOriginModelName(c *gin.Context) string {
	if !common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) {
		return ""
	}

	taskId := c.Param("task_id")
	if taskId == "" {
		// jimeng adapter
		taskId = c.GetString("task_id")
	}
	if taskId == "" {
		return ""
	}

	userId := c.GetInt("id")
	if task, exist, err := model.GetByTaskId(userId, taskId); err == nil && exist && task != nil {
		return task.Properties.OriginModelName
	}
	return ""
}

func SetupContextForSelectedChannel(c *gin.Context, channel *model.Channel, modelName string) *types.NewAPIError {
	c.Set("original_model", modelName) // for retry
	// UNIFYAPI-FORK: the name the client sent, kept apart from the one above,
	// which a retry overwrites. See service/unifyapi_hide_upstream.go.
	service.RememberRequestedModel(c, modelName)
	if channel == nil {
		return types.NewError(errors.New("channel is nil"), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	common.SetContextKey(c, constant.ContextKeyChannelId, channel.Id)
	common.SetContextKey(c, constant.ContextKeyChannelName, channel.Name)
	common.SetContextKey(c, constant.ContextKeyChannelType, channel.Type)
	common.SetContextKey(c, constant.ContextKeyChannelCreateTime, channel.CreatedTime)
	common.SetContextKey(c, constant.ContextKeyChannelSetting, channel.GetSetting())
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, channel.GetOtherSettings())
	paramOverride := channel.GetParamOverride()
	headerOverride := channel.GetHeaderOverride()
	if mergedParam, applied := service.ApplyChannelAffinityOverrideTemplate(c, paramOverride); applied {
		paramOverride = mergedParam
	}
	common.SetContextKey(c, constant.ContextKeyChannelParamOverride, paramOverride)
	common.SetContextKey(c, constant.ContextKeyChannelHeaderOverride, headerOverride)
	if nil != channel.OpenAIOrganization && *channel.OpenAIOrganization != "" {
		common.SetContextKey(c, constant.ContextKeyChannelOrganization, *channel.OpenAIOrganization)
	}
	common.SetContextKey(c, constant.ContextKeyChannelAutoBan, channel.GetAutoBan())
	common.SetContextKey(c, constant.ContextKeyChannelModelMapping, channel.GetModelMapping())
	common.SetContextKey(c, constant.ContextKeyChannelStatusCodeMapping, channel.GetStatusCodeMapping())

	key, index, newAPIError := channel.GetNextEnabledKey()
	if newAPIError != nil {
		return newAPIError
	}
	if channel.ChannelInfo.IsMultiKey {
		common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, true)
		common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, index)
	} else {
		// 必须设置为 false，否则在重试到单个 key 的时候会导致日志显示错误
		common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, false)
	}
	// c.Request.Header.Set("Authorization", fmt.Sprintf("Bearer %s", key))
	common.SetContextKey(c, constant.ContextKeyChannelKey, key)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, channel.GetBaseURL())

	common.SetContextKey(c, constant.ContextKeySystemPromptOverride, false)

	// TODO: api_version统一
	switch channel.Type {
	case constant.ChannelTypeAzure:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeVertexAi:
		c.Set("region", channel.Other)
	case constant.ChannelTypeXunfei:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeGemini:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeAli:
		c.Set("plugin", channel.Other)
	case constant.ChannelCloudflare:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeMokaAI:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeCoze:
		c.Set("bot_id", channel.Other)
	}
	return nil
}

// extractModelNameFromGeminiPath 从 Gemini API URL 路径中提取模型名
// 输入格式: /v1beta/models/gemini-2.0-flash:generateContent
// 输出: gemini-2.0-flash
func extractModelNameFromGeminiPath(path string) string {
	// 查找 "/models/" 的位置
	modelsPrefix := "/models/"
	modelsIndex := strings.Index(path, modelsPrefix)
	if modelsIndex == -1 {
		return ""
	}

	// 从 "/models/" 之后开始提取
	startIndex := modelsIndex + len(modelsPrefix)
	if startIndex >= len(path) {
		return ""
	}

	// 查找 ":" 的位置，模型名在 ":" 之前
	colonIndex := strings.Index(path[startIndex:], ":")
	if colonIndex == -1 {
		// 如果没有找到 ":"，返回从 "/models/" 到路径结尾的部分
		return path[startIndex:]
	}

	// 返回模型名部分
	return path[startIndex : startIndex+colonIndex]
}
