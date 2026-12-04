/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"fmt"
	"os"
	"strings"
	"unicode"
)

// UNIFYAPI-FORK: no request or response content in what we keep.
//
// Two leaks existed. An upstream's error text is stored on error rows, and a
// validation or content-filter error can quote a piece of the request back.
// And DEBUG=true, a switch people reach for to see why a channel misbehaves,
// also printed whole request and response bodies to the log file, which is
// shipped off the host. Neither was a decision anyone made about customer
// content.

// UnsafeBodyLoggingEnv is deliberately long and alarming. It is the only way
// to get request or response bodies into the log, and only together with
// DEBUG=true.
const UnsafeBodyLoggingEnv = "UNSAFE_LOG_REQUEST_AND_RESPONSE_BODIES"

// UnsafeBodyLoggingEnabled is set once at startup by InitEnv.
var UnsafeBodyLoggingEnabled bool

// BodyLoggingAllowed reports whether a request or response body may be
// written to the log. DEBUG=true alone is not enough.
func BodyLoggingAllowed() bool {
	return DebugEnabled && UnsafeBodyLoggingEnabled
}

func initUnsafeBodyLogging() {
	UnsafeBodyLoggingEnabled = os.Getenv(UnsafeBodyLoggingEnv) == "true"
}

// WarnIfBodyLoggingEnabled is called once at startup.
func WarnIfBodyLoggingEnabled() {
	switch {
	case BodyLoggingAllowed():
		SysError(fmt.Sprintf("WARNING WARNING WARNING: %s=true with DEBUG=true. Full request and response bodies, "+
			"customer prompts and model output included, are being written to this log. "+
			"This must never be set on a host that serves customers. Unset it and restart.", UnsafeBodyLoggingEnv))
	case UnsafeBodyLoggingEnabled:
		SysLog(fmt.Sprintf("%s=true has no effect without DEBUG=true; request and response bodies are not logged", UnsafeBodyLoggingEnv))
	case DebugEnabled:
		SysLog(fmt.Sprintf("DEBUG=true: debug lines are on, request and response bodies are withheld from them (%s is not set)", UnsafeBodyLoggingEnv))
	}
}

// StoredErrorTextLimit bounds an error message kept on a log row, in runes.
const StoredErrorTextLimit = 400

const (
	// A quoted span longer than this, or containing anything but identifier
	// characters, is treated as quoted content.
	storedErrorQuotedTokenLimit = 64
	// An unbroken run this long is encoded data (base64, a data URL), not a word.
	storedErrorOpaqueRunLimit = 80
)

var storedErrorQuotePairs = map[rune]rune{
	'"': '"', '\'': '\'', '`': '`',
	'“': '”', '‘': '’', '「': '」', '『': '』', '«': '»',
}

// ScrubErrorTextForStorage makes an error message safe to keep on a log row.
//
// The rule is conservative and mechanical, because guessing which words are
// the customer's is not something to get subtly wrong:
//
//  1. Anything inside quotes is removed unless it is a single identifier-like
//     token of at most 64 characters (a parameter name, a model id, an enum
//     value). `Invalid value: 'tell me about X'` keeps nothing of the value;
//     `Unknown parameter: 'max_tokenz'` keeps the name. An opening quote with
//     no closing one removes everything after it, and a quoted document
//     nested in another (escaped quotes) is removed as one span.
//  2. Any unbroken run of 80 or more characters that are all ASCII letters,
//     digits or base64/URL punctuation is removed (encoded data).
//  3. The result is cut to StoredErrorTextLimit runes.
//
// What it cannot do: an upstream that echoes request text without quoting it
// is bounded by rule 3 and nothing else, and one identifier-like word in
// quotes survives even if the customer wrote it. The status, error type and
// error code are stored in their own fields and are not touched.
func ScrubErrorTextForStorage(text string) string {
	if text == "" {
		return text
	}
	runes := []rune(text)
	var out strings.Builder
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		closer, opens := storedErrorQuotePairs[r]
		if opens && r == '\'' && i > 0 && isWordRune(runes[i-1]) {
			// An apostrophe inside a word (doesn't, user's), not a quote.
			opens = false
		}
		if !opens {
			out.WriteRune(r)
			continue
		}
		// JSON inside a JSON string arrives with its quotes escaped. A quote
		// closes only at its own escape depth or a shallower one, so a
		// nested document is one span and goes as a whole.
		depth := backslashesBefore(runes, i)
		end := -1
		for j := i + 1; j < len(runes); j++ {
			if runes[j] != closer || backslashesBefore(runes, j) > depth {
				continue
			}
			if closer == '\'' && j+1 < len(runes) && isWordRune(runes[j+1]) {
				continue
			}
			end = j
			break
		}
		if end < 0 {
			out.WriteRune(r)
			out.WriteString(redactedMarker(len(runes) - i - 1))
			break
		}
		inner := runes[i+1 : end]
		out.WriteRune(r)
		if isIdentifierLikeToken(inner) {
			out.WriteString(string(inner))
		} else {
			out.WriteString(redactedMarker(len(inner)))
		}
		out.WriteRune(closer)
		i = end
	}

	fields := strings.Split(out.String(), " ")
	for i, field := range fields {
		if n := len([]rune(field)); n >= storedErrorOpaqueRunLimit && isEncodedRun(field) {
			fields[i] = redactedMarker(n)
		}
	}
	scrubbed := []rune(strings.Join(fields, " "))
	if len(scrubbed) <= StoredErrorTextLimit {
		return string(scrubbed)
	}
	return fmt.Sprintf("%s...[truncated %d chars]", string(scrubbed[:StoredErrorTextLimit]), len(scrubbed)-StoredErrorTextLimit)
}

// isEncodedRun reports whether a space-free run looks like encoded data:
// ASCII letters and digits with the punctuation of base64, hex and URLs. A
// sentence in a script written without spaces (Chinese, Japanese) is long and
// unbroken too, and is not data; it is left to the quote rule and the cut.
func isEncodedRun(run string) bool {
	for _, r := range run {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("+/=_-.:;,%&?#~@", r):
		default:
			return false
		}
	}
	return true
}

func redactedMarker(n int) string {
	return fmt.Sprintf("[redacted %d chars]", n)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func backslashesBefore(runes []rune, at int) int {
	count := 0
	for at-count-1 >= 0 && runes[at-count-1] == '\\' {
		count++
	}
	return count
}

func isIdentifierLikeToken(token []rune) bool {
	// The closing quote of an escaped string leaves its backslashes behind.
	for len(token) > 0 && token[len(token)-1] == '\\' {
		token = token[:len(token)-1]
	}
	if len(token) > storedErrorQuotedTokenLimit {
		return false
	}
	for _, r := range token {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("_-.:/[]*", r):
		default:
			return false
		}
	}
	return true
}

// WithheldFromDebugLog is what a debug line shows in place of a body.
func WithheldFromDebugLog(size int) string {
	return fmt.Sprintf("[%d bytes withheld; bodies are logged only with %s=true]", size, UnsafeBodyLoggingEnv)
}
