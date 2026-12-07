// Copyright 2026 The GitW3 Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package hosting

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	hosting_model "forgejo.org/models/hosting"
	repo_model "forgejo.org/models/repo"
	w3ds_model "forgejo.org/models/w3ds"
	"forgejo.org/modules/log"
	"forgejo.org/modules/setting"
	"forgejo.org/modules/w3ds"
)

const (
	// awarenessTokenEnvVar carries the app's AaaS API key.
	awarenessTokenEnvVar = "AAAS_TOKEN"
	// awarenessURLEnvVar is the AaaS base URL the key works against.
	awarenessURLEnvVar = "AAAS_URL"
)

// AwarenessProvisioner issues and revokes the AaaS keys of hosted apps.
type AwarenessProvisioner interface {
	Provision(ctx context.Context, request w3ds.AwarenessKeyRequest) (string, error)
	Revoke(ctx context.Context, ename, label string) error
}

type aaasProvisioner struct {
	http *http.Client
}

// NewAwarenessProvisioner calls AaaS's provisioning API with the configured secret.
func NewAwarenessProvisioner() AwarenessProvisioner {
	return aaasProvisioner{http: &http.Client{Timeout: setting.Hosting.HTTPTimeout}}
}

func (p aaasProvisioner) Provision(ctx context.Context, request w3ds.AwarenessKeyRequest) (string, error) {
	return w3ds.ProvisionAwarenessKey(ctx, p.http, setting.W3DSIdentity.AwarenessURL, setting.W3DSIdentity.AwarenessProvisionSecret, request)
}

func (p aaasProvisioner) Revoke(ctx context.Context, ename, label string) error {
	return w3ds.RevokeAwarenessKeys(ctx, p.http, setting.W3DSIdentity.AwarenessURL, setting.W3DSIdentity.AwarenessProvisionSecret, ename, label)
}

// AwarenessEnabled reports whether hosted apps get AAAS_URL and AAAS_TOKEN.
func AwarenessEnabled() bool {
	return current().Awareness != nil
}

// awarenessLabel names a target's key in AaaS, which keeps one live key per label.
func awarenessLabel(target *hosting_model.Target) string {
	return "gitw3:target:" + strconv.FormatInt(target.ID, 10)
}

// awarenessURL is the AaaS base URL given to apps.
func awarenessURL() string {
	return strings.TrimRight(strings.TrimSpace(setting.W3DSIdentity.AwarenessURL), "/")
}

// targetPlatformEName is the platform eName of the target's W3DS deployment.
func targetPlatformEName(ctx context.Context, target *hosting_model.Target) string {
	if target.W3DSDeploymentID == "" {
		return ""
	}
	deployment, err := w3ds_model.GetDeployment(ctx, target.W3DSDeploymentID)
	if err != nil || deployment == nil {
		return ""
	}
	return strings.TrimSpace(deployment.PlatformEName)
}

// ensureAwarenessToken gives a target its platform's AaaS key the first time
// it deploys, stored as the secret variable AAAS_TOKEN, and adds it to env.
// A key the user set themselves is kept. Awareness is optional, so a failure
// is logged and the deploy goes ahead without a key; the next deploy retries.
func ensureAwarenessToken(ctx context.Context, repo *repo_model.Repository, target *hosting_model.Target, env map[string]string) {
	provisioner := current().Awareness
	if provisioner == nil {
		return
	}
	if _, ok := env[awarenessTokenEnvVar]; ok {
		return
	}
	ename := targetPlatformEName(ctx, target)
	if ename == "" {
		return
	}
	key, err := provisioner.Provision(ctx, w3ds.AwarenessKeyRequest{
		EName: ename, Label: awarenessLabel(target), Name: repo.FullName(), WebhookBaseURL: PublicURL(ctx, target),
	})
	if errors.Is(err, w3ds.ErrAwarenessAccessBlocked) {
		log.Info("Hosting target %d: no AaaS key for %s: %v", target.ID, ename, err)
		return
	}
	if err != nil {
		log.Warn("Hosting target %d: provision AaaS key for %s: %v", target.ID, ename, err)
		return
	}
	if err := hosting_model.SetEnvVar(ctx, target.ID, awarenessTokenEnvVar, key, true); err != nil {
		// The key is lost; the next deploy issues a new one under the same
		// label, which revokes this one.
		log.Error("Hosting target %d: store AaaS key: %v", target.ID, err)
		return
	}
	env[awarenessTokenEnvVar] = key
}

// revokeAwarenessToken revokes a removed target's AaaS key. Best effort: a
// key left behind belongs to a platform whose app no longer runs.
func revokeAwarenessToken(ctx context.Context, target *hosting_model.Target) {
	provisioner := current().Awareness
	if provisioner == nil {
		return
	}
	ename := targetPlatformEName(ctx, target)
	if ename == "" {
		return
	}
	if err := provisioner.Revoke(ctx, ename, awarenessLabel(target)); err != nil {
		log.Warn("Hosting target %d: revoke AaaS key: %v", target.ID, err)
	}
}
