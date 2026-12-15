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
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// partnershipConnectWorld: a login of group "partner" with its own balance, and
// a partnership customer "nusa" in that group, so connecting moves the login
// into the customer's wallet.
func partnershipConnectWorld(t *testing.T) *model.User {
	t.Helper()
	setupPartnershipControllerTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.User{}, &model.Tenant{}, &model.UserSession{}, &model.Token{}))
	previousSecret := common.SessionSecret
	common.SessionSecret = "wallet-move-session-test-secret"
	t.Cleanup(func() { common.SessionSecret = previousSecret })

	program := model.PartnershipProgram{Name: "Builder hub", Code: "builder-hub", Enabled: true}
	require.NoError(t, model.CreatePartnershipProgram(&program))
	require.NoError(t, model.CreatePartnershipCustomer(program.Id, &model.PartnershipCustomer{Name: "Nusa Labs", Code: "nusa", Group: "partner", Enabled: true}))
	user := &model.User{Username: "joiner", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "partner", Quota: 500, AffCode: "joiner", AuthVersion: 1}
	require.NoError(t, model.DB.Create(user).Error)
	return user
}

// The OAuth and WeChat logins connect an existing account to a partnership and
// then create the login session. The move advanced the account's AuthVersion;
// the session must be created at the new version and be valid.
func TestALoginThatConnectsToAPartnershipGetsAValidSession(t *testing.T) {
	user := partnershipConnectWorld(t)

	connection, err := model.ConnectExistingUserToPartnership(user.Id, "nusa")
	require.NoError(t, err)
	require.True(t, connection.WalletMoved)

	bundle, err := service.CreateLoginSession(user.Id, "oauth", "127.0.0.1", "agent")
	require.NoError(t, err)
	session, err := model.GetUserSessionBySID(bundle.Session.SID)
	require.NoError(t, err)
	_, cached, err := service.ValidateLoginSession(service.AuthIdentity{
		UserID: user.Id, SessionID: session.SID, UserAuthVersion: session.UserAuthVersion, SessionVersion: session.Version,
	})
	require.NoError(t, err)
	assert.NotZero(t, cached.TenantId)
}

// The self-service connect keeps the session that asked: the response carries
// its rotated token, and the session is valid at the new version.
func TestTheSelfServiceConnectKeepsTheCallingSession(t *testing.T) {
	user := partnershipConnectWorld(t)
	current, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent")
	require.NoError(t, err)
	stored, err := model.GetUserSessionBySID(current.Session.SID)
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/partnership/nusa/connect", nil)
	c.Params = gin.Params{{Key: "code", Value: "nusa"}}
	c.Set("id", user.Id)
	c.Set("session_id", stored.SID)
	c.Set("auth_version", stored.UserAuthVersion)
	c.Set("session_version", stored.Version)
	ConnectExistingUserToPartnership(c)

	var body struct {
		Success bool `json:"success"`
		Auth    struct {
			AccessToken string `json:"access_token"`
		} `json:"auth"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	require.True(t, body.Success, recorder.Body.String())
	assert.NotEmpty(t, body.Auth.AccessToken)

	after, err := model.GetUserSessionBySID(stored.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusActive, after.Status)
	_, _, err = service.ValidateLoginSession(service.AuthIdentity{
		UserID: user.Id, SessionID: after.SID, UserAuthVersion: after.UserAuthVersion, SessionVersion: after.Version,
	})
	require.NoError(t, err)
	assert.Greater(t, after.UserAuthVersion, stored.UserAuthVersion)
}
