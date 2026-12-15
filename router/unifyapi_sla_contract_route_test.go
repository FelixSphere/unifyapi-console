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

// The contract SLA reads every customer's traffic. Staff who are not root,
// and customers, must be refused; root is served.
func TestOnlyRootCanReachTheContractSLARoutes(t *testing.T) {
	engine := setupAccessTierRouteTest(t)
	require.NoError(t, model.MigrateSLAContract())

	root := createChannelKeyRouteUser(t, "sla-root", common.RoleRootUser, "")
	admin := createChannelKeyRouteUser(t, "sla-admin", common.RoleAdminUser, "")
	customer := createChannelKeyRouteUser(t, "sla-customer", common.RoleCommonUser, "")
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
	for path, want := range map[string]string{
		"/api/sla/contract?group=Kingdee&month=2026-11":                   `"success":true`,
		"/api/sla/contract/report?group=Kingdee&month=2026-11":            `"success":true`,
		"/api/sla/contract/report?group=Kingdee&month=2026-11&format=csv": "record,month",
		"/api/sla/contract/overview?month=2026-11":                        `"success":true`,
	} {
		t.Run(path, func(t *testing.T) {
			assert.Equal(t, http.StatusUnauthorized, call(path, "").Code, "nobody signed in")
			assert.Equal(t, http.StatusForbidden, call(path, customerSession).Code, "a customer")
			assert.Equal(t, http.StatusForbidden, call(path, adminSession).Code, "an admin who is not root")
			served := call(path, rootSession)
			assert.Equal(t, http.StatusOK, served.Code)
			assert.Contains(t, served.Body.String(), want)
		})
	}
}
