/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// GetChannelBreakerStates lists the circuit breaker of every channel this
// instance has counted an attempt on. UNIFYAPI-FORK: read-only; the state is
// this process's memory, so another instance answers with its own.
func GetChannelBreakerStates(c *gin.Context) {
	cfg := operation_setting.GetChannelBreakerConfig()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"enabled": cfg.Enabled,
			"config": gin.H{
				"consecutive_failures": cfg.ConsecutiveFailures,
				"failure_rate_percent": cfg.FailureRatePercent,
				"min_requests":         cfg.MinRequests,
				"window_seconds":       cfg.WindowSeconds,
				"cooldown_seconds":     cfg.CooldownSeconds,
				"max_cooldown_seconds": cfg.MaxCooldownSeconds,
				"half_open_probes":     cfg.HalfOpenProbes,
			},
			"states": model.ChannelBreakerStates(),
		},
	})
}
