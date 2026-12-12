/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Sub2API Accounts link is offered to root only while an enabled channel
// uses Sub2API: production has none since 2026-12, and the link stays set in
// its environment.
func TestSub2APIAccountsLinkOnlyWhileAChannelUsesIt(t *testing.T) {
	t.Setenv("UNIFYAPI_SUB2API_ADMIN_URL", "https://sub2api.example")
	baseURL := func(s string) *string { return &s }
	cases := []struct {
		name     string
		channels []model.Channel
		offered  bool
	}{
		{"no channels", nil, false},
		{"only a disabled Sub2API channel", []model.Channel{
			{Id: 1, Name: "old", Type: constant.ChannelTypeSub2API, Status: common.ChannelStatusManuallyDisabled},
			{Id: 2, Name: "flatkey", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, BaseURL: baseURL("https://api.flatkey.example")},
		}, false},
		{"an enabled Sub2API channel", []model.Channel{
			{Id: 1, Name: "mythos", Type: constant.ChannelTypeSub2API, Status: common.ChannelStatusEnabled},
		}, true},
		{"an Anthropic channel on the Sub2API host", []model.Channel{
			{Id: 1, Name: "mythos", Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, BaseURL: baseURL("https://sub2api.example")},
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupChannelMarginDB(t)
			for _, channel := range tc.channels {
				require.NoError(t, db.Create(&channel).Error)
			}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("role", common.RoleRootUser)
			GetChannelOps(c)
			assert.Equal(t, tc.offered, strings.Contains(w.Body.String(),
				`"sub2api_accounts_url":"https://sub2api.example/admin/accounts"`))
		})
	}
}
