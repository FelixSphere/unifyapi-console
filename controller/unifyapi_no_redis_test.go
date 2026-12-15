/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import "github.com/QuantumNous/new-api/common"

// common.RedisEnabled starts true and only InitRedisClient, which no test in
// this binary calls, turns it off; until some test happened to set it false,
// a model path that touches Redis dereferenced a nil client. No test here has
// a Redis, so say so before any of them runs.
func init() {
	common.RedisEnabled = false
}
