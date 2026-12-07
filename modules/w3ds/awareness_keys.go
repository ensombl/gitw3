// Copyright 2026 The GitW3 Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package w3ds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"forgejo.org/modules/json"
)

const maxAwarenessKeyBody = 64 << 10

// ErrAwarenessAccessBlocked means an AaaS admin rejected or revoked the
// platform, so AaaS will not issue it a key.
var ErrAwarenessAccessBlocked = errors.New("an AaaS admin rejected or revoked this platform's access")

// AwarenessKeyRequest asks AaaS for an API key for one hosted app.
type AwarenessKeyRequest struct {
	// EName is the platform's eName: the AaaS consumer the key belongs to.
	EName string `json:"ename"`
	// Label names the app holding the key. AaaS keeps one live key per label.
	Label          string `json:"label"`
	Name           string `json:"name,omitempty"`
	WebhookBaseURL string `json:"webhookBaseUrl,omitempty"`
}

type awarenessKeyResponse struct {
	APIKey string `json:"apiKey"`
}

// awarenessEName returns the @-prefixed form AaaS stores eNames in.
func awarenessEName(ename string) string {
	ename = strings.TrimSpace(ename)
	if ename != "" && !strings.HasPrefix(ename, "@") {
		ename = "@" + ename
	}
	return ename
}

// ProvisionAwarenessKey issues an AaaS API key for a hosted app through the
// provisioning API, authenticated by the shared provisioning secret. AaaS
// approves the platform and revokes any older key with the same label.
func ProvisionAwarenessKey(ctx context.Context, client *http.Client, baseURL, secret string, request AwarenessKeyRequest) (string, error) {
	request.EName = awarenessEName(request.EName)
	if request.EName == "" || request.Label == "" {
		return "", errors.New("an eName and a label are required")
	}
	var result awarenessKeyResponse
	if err := callAwarenessProvisioning(ctx, client, baseURL, secret, "/api/provision/keys", request, &result); err != nil {
		return "", err
	}
	if !strings.HasPrefix(result.APIKey, "aaas_") {
		return "", errors.New("AaaS returned no API key")
	}
	return result.APIKey, nil
}

// RevokeAwarenessKeys revokes the keys AaaS issued for one hosted app.
func RevokeAwarenessKeys(ctx context.Context, client *http.Client, baseURL, secret, ename, label string) error {
	request := AwarenessKeyRequest{EName: awarenessEName(ename), Label: label}
	if request.EName == "" || request.Label == "" {
		return errors.New("an eName and a label are required")
	}
	return callAwarenessProvisioning(ctx, client, baseURL, secret, "/api/provision/keys/revoke", request, nil)
}

func callAwarenessProvisioning(ctx context.Context, client *http.Client, baseURL, secret, path string, request AwarenessKeyRequest, result any) error {
	if client == nil {
		return errors.New("an HTTP client is required")
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	secret = strings.TrimSpace(secret)
	if baseURL == "" || secret == "" {
		return errors.New("AaaS URL and provisioning secret are required")
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create AaaS request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("call AaaS provisioning: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAwarenessKeyBody+1))
	if err != nil {
		return fmt.Errorf("read AaaS response: %w", err)
	}
	if len(data) > maxAwarenessKeyBody {
		return errors.New("AaaS response is too large")
	}
	switch {
	case resp.StatusCode == http.StatusConflict:
		return ErrAwarenessAccessBlocked
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		// The error body never carries a key, only AaaS's reason.
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &failure)
		if failure.Error != "" {
			return fmt.Errorf("AaaS returned HTTP %d: %s", resp.StatusCode, failure.Error)
		}
		return fmt.Errorf("AaaS returned HTTP %d", resp.StatusCode)
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("decode AaaS response: %w", err)
	}
	return nil
}
