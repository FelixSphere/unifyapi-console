/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package helper

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/tidwall/gjson"
)

// UNIFYAPI-FORK: whether a piece of an answer, in the format the client reads,
// has anything in it.
//
// Every function here answers "is this known to be empty", never "is this
// content": a frame, field or finish reason nobody listed is not known to be
// empty, so the answer is delivered. The cost of being wrong that way is
// today's behaviour; the cost of the other way is a real answer thrown away.

// emptyFrame reads one SSE data payload or one whole JSON body. empty is true
// only when it is known to carry nothing; finish is the finish reason it
// names, if any.
func emptyFrame(format types.RelayFormat, payload string) (finish []string, empty bool) {
	payload = strings.TrimSpace(payload)
	if payload == "" || payload == "[DONE]" {
		return nil, true
	}
	if !gjson.Valid(payload) {
		return nil, false
	}
	root := gjson.Parse(payload)
	if !root.IsObject() || !blank(root.Get("error")) {
		return nil, false
	}
	switch format {
	case types.RelayFormatOpenAI:
		return emptyOpenAIFrame(root)
	case types.RelayFormatClaude:
		return emptyClaudeFrame(root)
	case types.RelayFormatGemini:
		return emptyGeminiFrame(root)
	case types.RelayFormatOpenAIResponses:
		return emptyResponsesFrame(root)
	}
	return nil, false
}

// blank reports whether a value holds nothing: null, "", 0, false, or a list
// or object of only such values.
func blank(value gjson.Result) bool {
	switch value.Type {
	case gjson.Null, gjson.False:
		return true
	case gjson.String:
		return value.Str == ""
	case gjson.Number:
		return value.Num == 0
	case gjson.JSON:
		allBlank := true
		value.ForEach(func(_, child gjson.Result) bool {
			allBlank = blank(child)
			return allBlank
		})
		return allBlank
	}
	return false
}

// blankExcept reports whether every field of object is blank, the named ones
// aside. Those are what a supplier says about an answer, not the answer.
func blankExcept(object gjson.Result, metadata ...string) bool {
	if object.Type == gjson.Null {
		return true
	}
	if !object.IsObject() {
		return false
	}
	allBlank := true
	object.ForEach(func(key, value gjson.Result) bool {
		for _, name := range metadata {
			if key.Str == name {
				return true
			}
		}
		allBlank = blank(value)
		return allBlank
	})
	return allBlank
}

func anyPositive(object gjson.Result, paths ...string) bool {
	for _, path := range paths {
		if object.Get(path).Num > 0 {
			return true
		}
	}
	return false
}

func emptyOpenAIFrame(root gjson.Result) (finish []string, empty bool) {
	choices := root.Get("choices")
	if !choices.Exists() || (choices.Type != gjson.Null && !choices.IsArray()) {
		return nil, false
	}
	if anyPositive(root.Get("usage"), "completion_tokens", "output_tokens", "completion_tokens_details.reasoning_tokens") {
		return nil, false
	}
	empty = true
	// Suppliers add fields of their own at the top level. A plain value there
	// is a label; an unknown list or object could be output.
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "choices", "usage", "prompt_filter_results", "prompt_annotations", "metadata", "x_groq", "nvext", "timings":
			return true
		}
		empty = value.Type != gjson.JSON || blank(value)
		return empty
	})
	if !empty {
		return nil, false
	}
	choices.ForEach(func(_, choice gjson.Result) bool {
		if reason := choice.Get("finish_reason").Str; reason != "" {
			finish = append(finish, reason)
		}
		empty = blankExcept(choice, "index", "finish_reason", "native_finish_reason", "stop_reason", "matched_stop",
			"content_filter_results", "content_filter_result", "content_filter_offsets", "delta", "message") &&
			blankExcept(choice.Get("delta"), "role") && blankExcept(choice.Get("message"), "role")
		return empty
	})
	return finish, empty
}

func emptyClaudeFrame(root gjson.Result) (finish []string, empty bool) {
	stopReason := func(holder gjson.Result) []string {
		if reason := holder.Get("stop_reason").Str; reason != "" {
			return []string{reason}
		}
		return nil
	}
	switch root.Get("type").Str {
	case "ping", "content_block_stop", "message_stop":
		return nil, true
	case "message_start":
		message := root.Get("message")
		return stopReason(message), emptyClaudeBlocks(message.Get("content"))
	case "content_block_start":
		return nil, emptyClaudeBlock(root.Get("content_block"))
	case "content_block_delta":
		return nil, blankExcept(root.Get("delta"), "type")
	case "message_delta":
		return stopReason(root.Get("delta")), blankExcept(root.Get("delta"), "stop_reason", "stop_details") &&
			!anyPositive(root.Get("usage"), "output_tokens")
	case "message":
		return stopReason(root), emptyClaudeBlocks(root.Get("content")) && !anyPositive(root.Get("usage"), "output_tokens")
	}
	return nil, false
}

func emptyClaudeBlocks(blocks gjson.Result) bool {
	if blocks.Type == gjson.Null {
		return true
	}
	if !blocks.IsArray() {
		return false
	}
	empty := true
	blocks.ForEach(func(_, block gjson.Result) bool {
		empty = emptyClaudeBlock(block)
		return empty
	})
	return empty
}

func emptyClaudeBlock(block gjson.Result) bool {
	kind := block.Get("type").Str
	return (kind == "text" || kind == "thinking") && blankExcept(block, "type")
}

func emptyGeminiFrame(root gjson.Result) (finish []string, empty bool) {
	candidates := root.Get("candidates")
	if !candidates.Exists() && !root.Get("promptFeedback").Exists() && !root.Get("usageMetadata").Exists() {
		return nil, false
	}
	if anyPositive(root.Get("usageMetadata"), "candidatesTokenCount", "thoughtsTokenCount") {
		return nil, false
	}
	if candidates.Type != gjson.Null && !candidates.IsArray() {
		return nil, false
	}
	if reason := root.Get("promptFeedback.blockReason").Str; reason != "" {
		finish = append(finish, reason)
	}
	empty = blankExcept(root, "candidates", "promptFeedback", "usageMetadata", "modelVersion", "responseId", "createTime", "modelStatus")
	candidates.ForEach(func(_, candidate gjson.Result) bool {
		if reason := candidate.Get("finishReason").Str; reason != "" {
			finish = append(finish, reason)
		}
		empty = empty && blankExcept(candidate, "index", "finishReason", "finishMessage", "safetyRatings", "avgLogprobs", "content") &&
			blankExcept(candidate.Get("content"), "role", "parts")
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			empty = empty && blankExcept(part, "thought")
			return empty
		})
		return empty
	})
	return finish, empty
}

func emptyResponsesFrame(root gjson.Result) (finish []string, empty bool) {
	if root.Get("object").Str == "response" {
		return emptyResponsesObject(root)
	}
	switch root.Get("type").Str {
	case "response.created", "response.in_progress":
		// The status is still in_progress here, which is not an outcome.
		return nil, emptyResponsesItems(root.Get("response.output"))
	case "response.completed", "response.incomplete":
		return emptyResponsesObject(root.Get("response"))
	case "response.output_item.added", "response.output_item.done":
		return nil, emptyResponsesItem(root.Get("item"))
	case "response.content_part.added", "response.content_part.done":
		return nil, blankExcept(root.Get("part"), "type")
	case "response.output_text.delta":
		return nil, blank(root.Get("delta")) && blank(root.Get("logprobs"))
	case "response.output_text.done":
		return nil, blank(root.Get("text")) && blank(root.Get("logprobs"))
	}
	return nil, false
}

// emptyResponsesObject reads a finished response. It repeats the request's
// own instructions and tools, so only the fields that are the answer count.
func emptyResponsesObject(response gjson.Result) (finish []string, empty bool) {
	switch response.Get("status").Str {
	case "completed":
		finish = []string{"stop"}
	case "incomplete":
		finish = []string{response.Get("incomplete_details.reason").Str}
		if finish[0] == "" {
			return nil, false
		}
	default:
		// queued and in_progress are a background response the caller
		// fetches later; failed and cancelled are reported as such.
		return nil, false
	}
	return finish, blank(response.Get("error")) && blank(response.Get("output_text")) &&
		emptyResponsesItems(response.Get("output")) &&
		!anyPositive(response.Get("usage"), "output_tokens", "output_tokens_details.reasoning_tokens")
}

func emptyResponsesItems(items gjson.Result) bool {
	if items.Type == gjson.Null {
		return true
	}
	if !items.IsArray() {
		return false
	}
	empty := true
	items.ForEach(func(_, item gjson.Result) bool {
		empty = emptyResponsesItem(item)
		return empty
	})
	return empty
}

func emptyResponsesItem(item gjson.Result) bool {
	switch item.Get("type").Str {
	case "message":
		if !blankExcept(item, "type", "id", "status", "role", "phase", "content") {
			return false
		}
		empty := true
		item.Get("content").ForEach(func(_, part gjson.Result) bool {
			empty = part.Get("type").Str == "output_text" && blankExcept(part, "type")
			return empty
		})
		return empty
	case "reasoning":
		return blankExcept(item, "type", "id", "status")
	}
	return false
}

// plainStops are the finish reasons that say the model simply ended.
var plainStops = map[string]struct{}{
	"stop":     {},
	"end_turn": {},
}

// blockedStops are the finish reasons that can stand on an answer with
// nothing in it because something was withheld or went wrong. What is not in
// either list (length, max_tokens, tool_calls, stop_sequence, pause_turn, a
// reason nobody has met) explains the emptiness, and the answer is delivered.
var blockedStops = map[string]struct{}{
	"content_filter":          {},
	"error":                   {},
	"refusal":                 {},
	"safety":                  {},
	"recitation":              {},
	"language":                {},
	"other":                   {},
	"blocklist":               {},
	"prohibited_content":      {},
	"spii":                    {},
	"image_safety":            {},
	"malformed_function_call": {},
	"unexpected_tool_call":    {},
}

// emptyFinish reports whether an answer with no content that ended for these
// reasons is a failed one, and the reason to put on the log row.
//
// callerSetStops: the caller asked for stop sequences, and one that matches
// at once gives a legitimate empty answer that OpenAI and Gemini report as a
// plain stop. modelRefused: the upstream speaks Claude's format, where a
// refusal is the model's own answer and not a filter's.
func emptyFinish(reasons []string, callerSetStops bool, modelRefused bool) (reason string, empty bool) {
	for _, raw := range reasons {
		name := strings.ToLower(raw)
		if _, ok := plainStops[name]; ok {
			if reason == "" {
				reason = name
			}
			continue
		}
		if _, ok := blockedStops[name]; !ok {
			return "", false
		}
		if modelRefused && (name == "refusal" || name == "content_filter") {
			return "", false
		}
		reason = name
	}
	if _, plain := plainStops[reason]; plain && callerSetStops {
		return "", false
	}
	return reason, true
}
