/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Upstream cost is internal. An admin who is not root manages channels on
// the same page and must still be refused the margins.
func TestOnlyRootCanReachChannelMargins(t *testing.T) {
	engine := setupAccessTierRouteTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Ability{}))
	require.NoError(t, model.MigrateChannelModelDisables())

	root := createChannelKeyRouteUser(t, "margin-root", common.RoleRootUser, "")
	admin := createChannelKeyRouteUser(t, "margin-admin", common.RoleAdminUser, "")
	customer := createChannelKeyRouteUser(t, "margin-customer", common.RoleCommonUser, "")

	call := func(credential string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, "/api/channel/margins?ids=1", nil)
		if credential != "" {
			request.Header.Set("Authorization", "Bearer "+credential)
		}
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		return recorder
	}
	assert.Equal(t, http.StatusUnauthorized, call("").Code, "nobody signed in")
	assert.Equal(t, http.StatusForbidden, call(signInForChannelKeyRoute(t, customer)).Code, "a customer")
	assert.Equal(t, http.StatusForbidden, call(signInForChannelKeyRoute(t, admin)).Code, "an admin who is not root")
	served := call(signInForChannelKeyRoute(t, root))
	assert.Equal(t, http.StatusOK, served.Code)
	assert.Contains(t, served.Body.String(), `"success":true`)
}
