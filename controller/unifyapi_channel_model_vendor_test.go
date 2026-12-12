/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Both the flat and the tag-grouped channel lists carry model_vendor.
func TestChannelListsCarryTheModelVendor(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	previousDB, previousType := model.DB, common.MainDatabaseType()
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
	})
	gin.SetMode(gin.TestMode)
	tag := "kingdee-flatkey"
	require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "glm", Key: "k", Status: 1, Models: "glm-4.6,glm-5", Group: "default", Tag: &tag}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 2, Name: "mix", Key: "k", Status: 1, Models: "gpt-4o,claude-sonnet-4-5", Group: "default", Tag: &tag}).Error)

	for _, query := range []string{"", "tag_mode=true"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/?"+query, nil)
		GetAllChannels(c)
		require.Equal(t, http.StatusOK, w.Code)
		var body struct {
			Data struct {
				Items []struct {
					Id          int    `json:"id"`
					ModelVendor string `json:"model_vendor"`
				} `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
		vendors := map[int]string{}
		for _, item := range body.Data.Items {
			vendors[item.Id] = item.ModelVendor
		}
		assert.Equal(t, map[int]string{1: "zai", 2: "mixed"}, vendors, query)
	}
}
