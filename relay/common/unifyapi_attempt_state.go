/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"maps"
	"time"

	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"
)

// UNIFYAPI-FORK: what one attempt leaves on RelayInfo.
//
// A RelayInfo lives as long as the request, and the response handlers keep
// their stream position on it (SendResponseCount decides whether a chunk is
// the first one, for instance). An attempt whose answer was thrown away must
// not leave that behind for the next one, and an attempt the request ends on
// after all must be settled as the channel it was. Money already held
// (Billing, the subscription and credit fields) belongs to the request, not
// to an attempt, and is not here.

// ResponseState is what the response handlers wrote on RelayInfo.
type ResponseState struct {
	isStream                bool
	firstResponseTime       time.Time
	isFirstResponse         bool
	sendResponseCount       int
	receivedResponseCount   int
	streamStatus            *StreamStatus
	thinkingContent         ThinkingContentInfo
	claudeConvert           *ClaudeConvertInfo
	responsesUsage          *ResponsesUsageInfo
	requestConversionChain  []types.RelayFormat
	finalRequestRelayFormat types.RelayFormat
}

// ResponseState returns a copy that later attempts do not modify.
func (info *RelayInfo) ResponseState() ResponseState {
	return ResponseState{
		isStream:                info.IsStream,
		firstResponseTime:       info.FirstResponseTime,
		isFirstResponse:         info.isFirstResponse,
		sendResponseCount:       info.SendResponseCount,
		receivedResponseCount:   info.ReceivedResponseCount,
		streamStatus:            info.StreamStatus,
		thinkingContent:         info.ThinkingContentInfo,
		claudeConvert:           copyClaudeConvertInfo(info.ClaudeConvertInfo),
		responsesUsage:          copyResponsesUsageInfo(info.ResponsesUsageInfo),
		requestConversionChain:  append([]types.RelayFormat(nil), info.RequestConversionChain...),
		finalRequestRelayFormat: info.FinalRequestRelayFormat,
	}
}

// RestoreResponseState puts a copy of state back.
func (info *RelayInfo) RestoreResponseState(state ResponseState) {
	info.IsStream = state.isStream
	info.FirstResponseTime = state.firstResponseTime
	info.isFirstResponse = state.isFirstResponse
	info.SendResponseCount = state.sendResponseCount
	info.ReceivedResponseCount = state.receivedResponseCount
	info.StreamStatus = state.streamStatus
	info.ThinkingContentInfo = state.thinkingContent
	info.ClaudeConvertInfo = copyClaudeConvertInfo(state.claudeConvert)
	info.ResponsesUsageInfo = copyResponsesUsageInfo(state.responsesUsage)
	info.RequestConversionChain = append([]types.RelayFormat(nil), state.requestConversionChain...)
	info.FinalRequestRelayFormat = state.finalRequestRelayFormat
}

// AttemptState is a whole attempt: its response, and the channel, group and
// price it ran on.
type AttemptState struct {
	response           ResponseState
	channelMeta        *ChannelMeta
	usingGroup         string
	priceData          hosttypes.PriceData
	paramOverrideAudit []string
}

func (info *RelayInfo) AttemptState() AttemptState {
	return AttemptState{
		response:           info.ResponseState(),
		channelMeta:        info.ChannelMeta,
		usingGroup:         info.UsingGroup,
		priceData:          info.PriceData,
		paramOverrideAudit: info.ParamOverrideAudit,
	}
}

func (info *RelayInfo) RestoreAttemptState(state AttemptState) {
	info.RestoreResponseState(state.response)
	info.ChannelMeta = state.channelMeta
	info.convOptions = nil
	info.UsingGroup = state.usingGroup
	info.PriceData = state.priceData
	info.ParamOverrideAudit = state.paramOverrideAudit
}

func copyClaudeConvertInfo(source *ClaudeConvertInfo) *ClaudeConvertInfo {
	if source == nil {
		return nil
	}
	copied := *source
	return &copied
}

func copyResponsesUsageInfo(source *ResponsesUsageInfo) *ResponsesUsageInfo {
	if source == nil {
		return nil
	}
	copied := &ResponsesUsageInfo{BuiltInTools: maps.Clone(source.BuiltInTools)}
	for name, tool := range copied.BuiltInTools {
		if tool != nil {
			toolCopy := *tool
			copied.BuiltInTools[name] = &toolCopy
		}
	}
	return copied
}
