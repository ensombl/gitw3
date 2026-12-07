// Copyright 2026 The GitW3 Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package w3ds

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"forgejo.org/modules/json"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvisionAwarenessKey(t *testing.T) {
	var got AwarenessKeyRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/provision/keys", r.URL.Path)
		assert.Equal(t, "Bearer provision-secret", r.Header.Get("Authorization"))
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &got))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"apiKey":"aaas_0123","keyPrefix":"aaas_0123"}`))
	}))
	defer server.Close()

	key, err := ProvisionAwarenessKey(t.Context(), server.Client(), server.URL+"/", "provision-secret", AwarenessKeyRequest{
		EName: "platform-uuid", Label: "gitw3:target:7", Name: "owner/app", WebhookBaseURL: "https://app.example",
	})
	require.NoError(t, err)
	assert.Equal(t, "aaas_0123", key)
	assert.Equal(t, AwarenessKeyRequest{EName: "@platform-uuid", Label: "gitw3:target:7", Name: "owner/app", WebhookBaseURL: "https://app.example"}, got)
}

func TestProvisionAwarenessKeyErrors(t *testing.T) {
	status, body := http.StatusConflict, `{"error":"rejected"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	request := AwarenessKeyRequest{EName: "@p", Label: "gitw3:target:1"}

	_, err := ProvisionAwarenessKey(t.Context(), server.Client(), server.URL, "s", request)
	require.ErrorIs(t, err, ErrAwarenessAccessBlocked)

	status, body = http.StatusUnauthorized, `{"error":"invalid provisioning secret"}`
	_, err = ProvisionAwarenessKey(t.Context(), server.Client(), server.URL, "s", request)
	require.ErrorContains(t, err, "HTTP 401: invalid provisioning secret")

	status, body = http.StatusCreated, `{}`
	_, err = ProvisionAwarenessKey(t.Context(), server.Client(), server.URL, "s", request)
	require.ErrorContains(t, err, "no API key")

	_, err = ProvisionAwarenessKey(t.Context(), server.Client(), server.URL, "", request)
	require.ErrorContains(t, err, "provisioning secret are required")
}

func TestRevokeAwarenessKeys(t *testing.T) {
	var got AwarenessKeyRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/provision/keys/revoke", r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &got))
		_, _ = w.Write([]byte(`{"revoked":1}`))
	}))
	defer server.Close()

	require.NoError(t, RevokeAwarenessKeys(t.Context(), server.Client(), server.URL, "s", "@p", "gitw3:target:1"))
	assert.Equal(t, AwarenessKeyRequest{EName: "@p", Label: "gitw3:target:1"}, got)
}
