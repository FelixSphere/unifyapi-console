/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: a request whose caller had gone is recorded as 499, not as
// the 5xx the relay wrote to the closed connection. In production 24 rows in
// three days said sla.status=500 with last_upstream_kind=client_gone; the
// customer's SLA counts 5xx, and nobody had received one.

// sendAndHangUp sends body and cancels the request's context once the
// upstream has the request, as a caller closing its connection does.
func sendAndHangUp(t *testing.T, f *slaFixture, body string, reached <-chan struct{}) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	ctx, cancel := context.WithCancel(request.Context())
	t.Cleanup(cancel)
	request = request.WithContext(ctx)
	request.RemoteAddr = "10.0.0.1:40000"
	request.Header.Set("Authorization", "Bearer sk-"+slaTestKey)
	request.Header.Set("Content-Type", "application/json")
	go func() {
		<-reached
		cancel()
	}()
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

func TestACallerWhoHangsUpBeforeTheUpstreamAnswersIsRecordedAs499(t *testing.T) {
	reached, release := make(chan struct{}), make(chan struct{})
	upstream := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		close(reached)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	f := setupSLAFixture(t, upstream.server.URL)

	sendAndHangUp(t, f, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`, reached)

	final := finalRows(f.rows(t))
	require.Len(t, final, 1)
	assert.EqualValues(t, common.SLAStatusClientClosed, final[0].SLA["status"], "nobody received the error")
	assert.Equal(t, common.SLAUpstreamClientGone, final[0].SLA["upstream_kind"], "upstream_kind is unchanged")
	assert.Equal(t, common.SLAUpstreamClientGone, final[0].SLA["last_upstream_kind"])
	assert.EqualValues(t, http.StatusInternalServerError, final[0].Other["status_code"], "status_code keeps what the relay produced")
}

// Non-stream requests are not cancelled when the caller leaves, so the
// upstream's own answer arrives; it is kept, and the status says nobody got it.
func TestAnUpstreamErrorThatArrivesAfterTheCallerLeftKeepsTheUpstreamAnswer(t *testing.T) {
	reached, callerGone := make(chan struct{}), make(chan struct{})
	upstream := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		close(reached)
		<-callerGone
		slaAnswerError(http.StatusBadGateway, upstream5xxBody)(w, r)
	})
	f := setupSLAFixture(t, upstream.server.URL)

	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(slaChatBody))
	ctx, cancel := context.WithCancel(request.Context())
	t.Cleanup(cancel)
	request = request.WithContext(ctx)
	request.RemoteAddr = "10.0.0.1:40000"
	request.Header.Set("Authorization", "Bearer sk-"+slaTestKey)
	request.Header.Set("Content-Type", "application/json")
	go func() {
		<-reached
		cancel()
		close(callerGone)
	}()
	f.engine.ServeHTTP(httptest.NewRecorder(), request)

	final := finalRows(f.rows(t))
	require.Len(t, final, 1, "no retry for a caller who has gone")
	assert.EqualValues(t, common.SLAStatusClientClosed, final[0].SLA["status"])
	assert.Equal(t, common.SLAUpstreamHTTPError, final[0].SLA["upstream_kind"])
	assert.EqualValues(t, http.StatusBadGateway, final[0].SLA["upstream_status"])
}

func TestACallerWhoLeavesDuringTheBackoffIsRecordedAs499(t *testing.T) {
	setResilience(t, map[string]string{operation_setting.OptionRetryBackoffBaseMs: "100"})
	recordBackoff(t, false)
	first := newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, upstream5xxBody))
	second := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, first.server.URL, second.server.URL)

	f.send(t, slaChatBody)

	final := finalRows(f.rows(t))
	require.Len(t, final, 1)
	assert.EqualValues(t, common.SLAStatusClientClosed, final[0].SLA["status"])
	assert.Equal(t, common.SLAUpstreamClientGone, final[0].SLA["upstream_kind"])
	assert.EqualValues(t, http.StatusInternalServerError, final[0].SLA["last_upstream_status"])
}

// What a connected caller is sent, and what its row says, do not change.
func TestACallerStillConnectedKeepsThe5xxItWasSent(t *testing.T) {
	upstream := newSLAUpstream(t, slaAnswerError(http.StatusBadGateway, upstream5xxBody))
	f := setupSLAFixture(t, upstream.server.URL)

	response := f.send(t, slaChatBody)

	final := finalRows(f.rows(t))
	require.Len(t, final, 1)
	assert.Equal(t, http.StatusBadGateway, response.Code)
	assert.EqualValues(t, http.StatusBadGateway, final[0].SLA["status"])
}
