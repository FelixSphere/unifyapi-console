package service

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/model"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// UNIFYAPI-FORK: fork-owned. hide_upstream for video tasks.
//
// A task's answer does not pass the writers that unifyapi_hide_upstream.go
// covers: the customer polls for it later, and it is built from the upstream's
// stored body. Measured on production 2027-01-01, a finished video came back
// with metadata.url on the reseller's own host and the reseller's task id, and
// the download carried that id in its file name.
//
// The stored row is left alone. The poller and the video proxy need the
// upstream's id and address, and the operator's task list should show them.

// taskTextFields hold sentences an upstream wrote. result_url is one of them
// because Task.GetResultURL falls back to the failure reason.
var taskTextFields = map[string]struct{}{
	"message": {}, "error": {}, "reason": {}, "fail_reason": {}, "result_url": {},
}

// videoHeadersKeptWhenHidden are kept on a video download in addition to
// upstreamHeadersKeptWhenHidden: a player needs them to show progress.
var videoHeadersKeptWhenHidden = map[string]struct{}{
	"Content-Length": {}, "Accept-Ranges": {}, "Etag": {}, "Last-Modified": {},
}

// taskUpstream returns the address of the channel that ran the task and
// whether that channel is to stay hidden. A deleted channel can no longer say,
// so it counts as hidden.
func taskUpstream(task *model.Task) (baseURL string, hidden bool) {
	channel, err := model.CacheGetChannel(task.ChannelId)
	if err != nil || channel == nil {
		return "", true
	}
	return channel.GetBaseURL(), channel.GetOtherSettings().HideUpstream
}

// HideUpstreamInTaskBody returns what the customer should receive in place of
// a JSON answer about one of their tasks. contentURL is our own download
// address for the task. A link to the upstream's host, or one that carries the
// upstream's task id, becomes contentURL; a link to any other host (a vendor's
// storage) stays, because it works without a key and names no reseller.
func HideUpstreamInTaskBody(task *model.Task, body []byte, contentURL string) []byte {
	if task == nil || len(body) == 0 || !gjson.ValidBytes(body) {
		return body
	}
	baseURL, hidden := taskUpstream(task)
	if !hidden {
		return body
	}
	upstreamID := task.GetUpstreamTaskID()
	upstreamHost := ""
	if parsed, err := url.Parse(baseURL); err == nil {
		upstreamHost = parsed.Hostname()
	}

	out := body
	walkJSONStrings(gjson.ParseBytes(body), "", "", func(path, key, value string) {
		replacement := value
		switch {
		case key == "model" || key == "upstream_model_name":
			if task.Properties.OriginModelName != "" {
				replacement = task.Properties.OriginModelName
			}
		case strings.HasPrefix(value, "data:"):
			// An inline video: nothing in it to read, and it can be megabytes.
		case strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://"):
			parsed, err := url.Parse(value)
			onUpstream := err == nil && upstreamHost != "" && strings.EqualFold(parsed.Hostname(), upstreamHost)
			if value != contentURL && (onUpstream || (upstreamID != task.TaskID && strings.Contains(value, upstreamID))) {
				replacement = contentURL
			}
		default:
			replacement = strings.ReplaceAll(value, upstreamID, task.TaskID)
			if _, isText := taskTextFields[key]; isText {
				replacement = upstreamRequestIDNote.ReplaceAllString(replacement, "")
				replacement = hideUpstreamHost(replacement, baseURL)
			}
		}
		if replacement == value {
			return
		}
		if rewritten, err := sjson.SetBytes(out, path, replacement); err == nil {
			out = rewritten
		}
	})
	// The upstream's body is the answer itself, or data in a task, or data.data
	// in a task inside our envelope.
	for _, prefix := range []string{"", "data.", "data.data."} {
		for _, field := range upstreamOnlyUsageFields {
			path := prefix + "usage." + field
			if !gjson.GetBytes(out, path).Exists() {
				continue
			}
			if rewritten, err := sjson.DeleteBytes(out, path); err == nil {
				out = rewritten
			}
		}
	}
	return out
}

// VideoHeadersForCustomer returns the upstream's download headers a customer
// may see.
func VideoHeadersForCustomer(task *model.Task, upstream http.Header) http.Header {
	if _, hidden := taskUpstream(task); !hidden {
		return upstream
	}
	kept := http.Header{}
	for name, values := range upstream {
		if _, ok := videoHeadersKeptWhenHidden[http.CanonicalHeaderKey(name)]; !ok && !keepsUpstreamHeaderWhenHidden(name) {
			continue
		}
		for _, value := range values {
			kept.Add(name, strings.ReplaceAll(value, task.GetUpstreamTaskID(), task.TaskID))
		}
	}
	return kept
}

func walkJSONStrings(node gjson.Result, path, key string, visit func(path, key, value string)) {
	if node.Type == gjson.String {
		if path != "" {
			visit(path, key, node.String())
		}
		return
	}
	if !node.IsObject() && !node.IsArray() {
		return
	}
	prefix := path
	if prefix != "" {
		prefix += "."
	}
	index := 0
	node.ForEach(func(name, child gjson.Result) bool {
		if node.IsArray() {
			walkJSONStrings(child, prefix+strconv.Itoa(index), key, visit)
			index++
		} else {
			walkJSONStrings(child, prefix+gjson.Escape(name.String()), name.String(), visit)
		}
		return true
	})
}
