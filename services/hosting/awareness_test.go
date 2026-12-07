// Copyright 2026 The GitW3 Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package hosting

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"forgejo.org/models/db"
	hosting_model "forgejo.org/models/hosting"
	user_model "forgejo.org/models/user"
	w3ds_model "forgejo.org/models/w3ds"
	"forgejo.org/modules/setting"
	"forgejo.org/modules/test"
	"forgejo.org/modules/w3ds"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withAwareness turns AaaS provisioning on and links the target to a W3DS
// deployment of platform @platform.
func withAwareness(t *testing.T, f *fakes, target *hosting_model.Target, user *user_model.User) *fakeAwareness {
	t.Helper()
	ctx := db.DefaultContext
	t.Cleanup(test.MockVariableValue(&setting.W3DSIdentity.AwarenessURL, "https://aaas.example/"))
	aaas := &fakeAwareness{}
	c := current()
	c.Awareness = aaas
	SetClients(c)
	id := "w3ds-" + strconv.FormatInt(target.ID, 10)
	require.NoError(t, w3ds_model.CreateDeployment(ctx, &w3ds_model.Deployment{
		ID: id, SigningPayload: "payload-" + id, RepositoryID: target.RepoID, UserID: user.ID,
		DeployerEName: "@deployer", Name: "app", Environment: "production", Version: "1.0.0", ReleaseTag: "v1.0.0",
		CommitSHA: strings.Repeat("a", 40), PlatformEName: "@platform", VersionEName: "@version", DeploymentEName: "@deployment",
		PublicKey: "z", BundlePayload: "{}", Status: w3ds_model.DeploymentCompleted,
	}))
	target.W3DSDeploymentID = id
	require.NoError(t, hosting_model.UpdateTargetCols(ctx, target, "w3ds_deployment_id"))
	return aaas
}

func deployRelease(t *testing.T, f *fakes, target *hosting_model.Target, user *user_model.User, tag string) (*hosting_model.Deployment, map[string]string) {
	t.Helper()
	deployment, job := queueDeployment(t, target, user, tag)
	f.registry.images["user2-repo1-web@"+testDigest] = true
	body, signature := signedCallback(t, BuildCallback{JobID: job.ID, Nonce: job.Nonce, Status: "success", Digests: map[string]string{"": testDigest}})
	require.NoError(t, HandleBuildCallback(db.DefaultContext, body, signature))
	return reload(t, deployment.ID), f.dokploy.env[target.DokployAppID]
}

func TestDeployProvisionsAwarenessToken(t *testing.T) {
	f := setupFakes(t)
	ctx := db.DefaultContext
	_, user, target := newTarget(t)
	aaas := withAwareness(t, f, target, user)

	deployment, env := deployRelease(t, f, target, user, "v1.0.0")
	assert.Equal(t, "aaas_key1", env[awarenessTokenEnvVar])
	assert.Equal(t, "https://aaas.example", env[awarenessURLEnvVar])
	require.Len(t, aaas.requests, 1)
	assert.Equal(t, w3ds.AwarenessKeyRequest{
		EName: "@platform", Label: "gitw3:target:" + strconv.FormatInt(target.ID, 10),
		Name: "user2/repo1", WebhookBaseURL: PublicURL(ctx, target),
	}, aaas.requests[0])

	vars, err := hosting_model.ListEnvVars(ctx, target.ID)
	require.NoError(t, err)
	require.Len(t, vars, 1)
	assert.Equal(t, awarenessTokenEnvVar, vars[0].Key)
	assert.True(t, vars[0].IsSecret, "the key is stored as a secret")
	snapshot, err := deployment.EnvSnapshot()
	require.NoError(t, err)
	assert.Equal(t, "aaas_key1", snapshot[awarenessTokenEnvVar], "a rollback keeps the key")

	_, env = deployRelease(t, f, target, user, "v1.0.1")
	assert.Equal(t, "aaas_key1", env[awarenessTokenEnvVar], "later deploys reuse the key")
	assert.Len(t, aaas.requests, 1)

	require.NoError(t, removeTarget(ctx, target))
	assert.Equal(t, []string{"@platform gitw3:target:" + strconv.FormatInt(target.ID, 10)}, aaas.revoked)
}

func TestDeployKeepsUserAwarenessSettings(t *testing.T) {
	f := setupFakes(t)
	ctx := db.DefaultContext
	_, user, target := newTarget(t)
	aaas := withAwareness(t, f, target, user)
	require.NoError(t, hosting_model.SetEnvVar(ctx, target.ID, awarenessTokenEnvVar, "aaas_mine", true))
	require.NoError(t, hosting_model.SetEnvVar(ctx, target.ID, awarenessURLEnvVar, "https://my-aaas.example", false))

	_, env := deployRelease(t, f, target, user, "v1.0.0")
	assert.Equal(t, "aaas_mine", env[awarenessTokenEnvVar])
	assert.Equal(t, "https://my-aaas.example", env[awarenessURLEnvVar])
	assert.Empty(t, aaas.requests)
}

func TestDeployWithoutAwarenessKey(t *testing.T) {
	f := setupFakes(t)
	ctx := db.DefaultContext
	_, user, target := newTarget(t)
	aaas := withAwareness(t, f, target, user)
	aaas.err = w3ds.ErrAwarenessAccessBlocked

	deployment, env := deployRelease(t, f, target, user, "v1.0.0")
	assert.Equal(t, hosting_model.StatusDeploying, deployment.Status, "awareness is optional")
	assert.NotContains(t, env, awarenessTokenEnvVar)
	vars, err := hosting_model.ListEnvVars(ctx, target.ID)
	require.NoError(t, err)
	assert.Empty(t, vars)

	aaas.err = errors.New("AaaS is down")
	_, env = deployRelease(t, f, target, user, "v1.0.1")
	assert.NotContains(t, env, awarenessTokenEnvVar)

	aaas.err = nil
	_, env = deployRelease(t, f, target, user, "v1.0.2")
	assert.Equal(t, "aaas_key1", env[awarenessTokenEnvVar], "the next deploy retries")
}

func TestNoAwarenessWithoutProvisioning(t *testing.T) {
	f := setupFakes(t)
	_, user, target := newTarget(t)
	_, env := deployRelease(t, f, target, user, "v1.0.0")
	assert.NotContains(t, env, awarenessTokenEnvVar)
	assert.NotContains(t, env, awarenessURLEnvVar)
	assert.False(t, AwarenessEnabled())
}
