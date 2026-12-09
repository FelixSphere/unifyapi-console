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

// The Upstream health page names every supplier we buy from and its host.
// Staff who are not root, and customers, must be refused; root is served.
func TestOnlyRootCanReachTheUpstreamHealthRoutes(t *testing.T) {
	engine := setupAccessTierRouteTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	require.NoError(t, model.MigrateChannelHealth())

	root := createChannelKeyRouteUser(t, "health-root", common.RoleRootUser, "")
	admin := createChannelKeyRouteUser(t, "health-admin", common.RoleAdminUser, "")
	customer := createChannelKeyRouteUser(t, "health-customer", common.RoleCommonUser, "")
	rootSession := signInForChannelKeyRoute(t, root)
	adminSession := signInForChannelKeyRoute(t, admin)
	customerSession := signInForChannelKeyRoute(t, customer)

	call := func(path, credential string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if credential != "" {
			request.Header.Set("Authorization", "Bearer "+credential)
		}
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		return recorder
	}
	for _, path := range []string{
		"/api/upstream-health/summary?hours=1",
		"/api/upstream-health/series?channel_id=1&hours=1",
		"/api/upstream-health/alerts",
	} {
		t.Run(path, func(t *testing.T) {
			assert.Equal(t, http.StatusUnauthorized, call(path, "").Code, "nobody signed in")
			assert.Equal(t, http.StatusForbidden, call(path, customerSession).Code, "a customer")
			assert.Equal(t, http.StatusForbidden, call(path, adminSession).Code, "an admin who is not root")
			served := call(path, rootSession)
			assert.Equal(t, http.StatusOK, served.Code)
			assert.Contains(t, served.Body.String(), `"success":true`)
		})
	}
}
