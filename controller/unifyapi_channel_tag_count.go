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
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: how many channels a tag-wide edit will overwrite. A tag
// holds all of one customer's suppliers, so the confirmation before a
// tag-wide models or groups edit states the real number, which the list
// page cannot know: its tag rows hold only the channels the current
// filters show, and the edit applies to every channel with the tag.
func GetTagChannelCount(c *gin.Context) {
	tag := strings.TrimSpace(c.Query("tag"))
	if tag == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "tag is required"})
		return
	}
	var count int64
	if err := model.DB.Model(&model.Channel{}).Where("tag = ?", tag).Count(&count).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"tag": tag, "count": count})
}
