/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"sort"
	"strings"
	"unicode"
)

// UNIFYAPI-FORK: newest-first model order for the vendor picker (operator
// request 2026-12-12: "if GPT-6.4 comes out it should be first under
// OpenAI").
//
// The order comes from the model NAME, not a release date. models.dev
// publishes release dates, but the catalogue does not carry them, and the
// models customers most want to see first are exactly the ones models.dev
// does not list yet (gpt-6-luna, claude-opus-5-5, every grok): the catalogue
// marks them Unverified. A date would be missing for the newest models.
//
// Within one vendor the name's version decides (gpt-6.1 > gpt-6 > gpt-5.5;
// claude-opus-5-5 > claude-opus-4-8, Anthropic writes the dot as a dash).
// Same version: the flagship tier before the smaller ones (opus/pro/max,
// then the plain name, then flash, then mini/lite/nano/haiku). Then the name,
// so the order is total and stable.

// modelVersion reads the version from a model name: the first run of digits,
// continued by "." or "-" and one- or two-digit groups. A longer group is a
// date (claude-haiku-4-5-20251001) or a snapshot id, and a group followed by a
// letter is a parameter count (qwen3.5-27b), so both end the version.
func modelVersion(model string) []int {
	name := strings.ToLower(model)
	if slash := strings.LastIndex(name, "/"); slash >= 0 {
		name = name[slash+1:]
	}
	start := strings.IndexFunc(name, unicode.IsDigit)
	if start < 0 {
		return nil
	}
	var version []int
	i := start
	for {
		j := i
		for j < len(name) && unicode.IsDigit(rune(name[j])) {
			j++
		}
		group := name[i:j]
		if len(version) > 0 && (len(group) > 2 || (j < len(name) && unicode.IsLetter(rune(name[j])))) {
			break
		}
		value := 0
		for _, digit := range group {
			value = value*10 + int(digit-'0')
		}
		version = append(version, value)
		if j+1 >= len(name) || (name[j] != '.' && name[j] != '-') || !unicode.IsDigit(rune(name[j+1])) {
			break
		}
		i = j + 1
	}
	return version
}

var modelTierWords = []struct {
	word string
	rank int
}{
	{"opus", 0}, {"ultra", 0}, {"max", 0}, {"pro", 0},
	{"flash", 2}, {"fast", 2}, {"air", 2},
	{"mini", 3}, {"lite", 3}, {"nano", 3}, {"haiku", 3}, {"small", 3},
}

// modelTier ranks the size tier a name declares: 0 flagship, 1 plain, 2 fast,
// 3 small. "flash-lite" is small: the smallest word wins.
func modelTier(model string) int {
	tier := -1
	for _, part := range strings.FieldsFunc(strings.ToLower(model), func(r rune) bool {
		return r == '-' || r == '.' || r == '_' || r == '/'
	}) {
		for _, w := range modelTierWords {
			if part == w.word && w.rank > tier {
				tier = w.rank
			}
		}
	}
	if tier < 0 {
		return 1
	}
	return tier
}

func compareVersions(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

// SortModelsNewestFirst orders one vendor's models newest first. A name with
// no version (gemini-flash-latest) goes last.
func SortModelsNewestFirst(models []string) {
	sort.SliceStable(models, func(i, j int) bool {
		vi, vj := modelVersion(models[i]), modelVersion(models[j])
		if (vi == nil) != (vj == nil) {
			return vj == nil
		}
		if c := compareVersions(vi, vj); c != 0 {
			return c > 0
		}
		if ti, tj := modelTier(models[i]), modelTier(models[j]); ti != tj {
			return ti < tj
		}
		return models[i] < models[j]
	})
}
