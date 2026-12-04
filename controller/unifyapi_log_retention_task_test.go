/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
)

func TestLogRetentionIsNotScheduledUntilTheOptionIsSet(t *testing.T) {
	previous := common.LogRetentionDays
	t.Cleanup(func() { common.LogRetentionDays = previous })
	var handler service.ScheduledSystemTaskHandler = logRetentionHandler{}

	common.LogRetentionDays = 0
	assert.False(t, handler.Enabled(), "0 is the default and means keep forever")
	common.LogRetentionDays = 29
	assert.False(t, handler.Enabled(), "a value the option would refuse never deletes, however it got there")
	common.LogRetentionDays = 180
	assert.True(t, handler.Enabled())
}
