// Copyright (c) 2024 Canonical Ltd
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License version 3 as
// published by the Free Software Foundation.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime/trace"
)

// Identity holds the configuration of a single identity.
type Identity struct {
	Access IdentityAccess `json:"access" yaml:"access"`

	// One or more of the following type-specific configuration fields must be
	// non-nil.
	Local *LocalIdentity `json:"local,omitempty" yaml:"local,omitempty"`
	Basic *BasicIdentity `json:"basic,omitempty" yaml:"basic,omitempty"`
	Cert  *CertIdentity  `json:"cert,omitempty" yaml:"cert,omitempty"`
}

// IdentityAccess defines the access level for an identity.
type IdentityAccess string

const (
	AdminAccess     IdentityAccess = "admin"
	ReadAccess      IdentityAccess = "read"
	UntrustedAccess IdentityAccess = "untrusted"
)

// LocalIdentity holds identity configuration specific to the "local" type
// (for ucrednet/UID authentication).
type LocalIdentity struct {
	// This is a pointer so we can distinguish between not set and 0 (a valid
	// user-id meaning root).
	UserID *uint32 `json:"user-id" yaml:"user-id"`
}

// BasicIdentity holds identity configuration specific to the "basic" type
// (for HTTP basic authentication).
type BasicIdentity struct {
	// Password holds the user's sha512-crypt-hashed password.
	Password string `json:"password" yaml:"password"`
}

// CertIdentity holds identity configuration specific to the "cert" type
// (for mTLS authentication)
type CertIdentity struct {
	// PEM holds the PEM-encoded certificate.
	PEM string `json:"pem" yaml:"pem"`
}

// For future extension.
type IdentitiesOptions struct{}

type identitiesPayload struct {
	Action     string               `json:"action"`
	Identities map[string]*Identity `json:"identities"`
}

// Identities returns a map of all identities in the system.
func (client *Client) Identities(ctx context.Context, opts *IdentitiesOptions) (map[string]*Identity, error) {
	ctx, traceTask := trace.NewTask(ctx, "Client.Identities")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.Identities")
	defer region.End()
	resp, err := client.Requester(ctx).Do(ctx, &RequestOptions{
		Type:   SyncRequest,
		Method: "GET",
		Path:   "/v1/identities",
	})
	if err != nil {
		return nil, err
	}
	var identities map[string]*Identity
	err = resp.DecodeResult(&identities)
	if err != nil {
		return nil, err
	}
	for name, identity := range identities {
		if identity == nil {
			return nil, fmt.Errorf("server returned null identity %q", name)
		}
	}
	return identities, nil
}

// AddIdentities adds the given identities to the system. It's an error if any
// of the named identities already exist.
func (client *Client) AddIdentities(ctx context.Context, identities map[string]*Identity) error {
	ctx, traceTask := trace.NewTask(ctx, "Client.AddIdentities")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.AddIdentities")
	defer region.End()
	return client.postIdentities(ctx, "add", identities)
}

// UpdateIdentities updates the given identities in the system. It's an error
// if any of the named identities do not exist.
func (client *Client) UpdateIdentities(ctx context.Context, identities map[string]*Identity) error {
	ctx, traceTask := trace.NewTask(ctx, "Client.UpdateIdentities")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.UpdateIdentities")
	defer region.End()
	return client.postIdentities(ctx, "update", identities)
}

// ReplaceIdentities replaces the named identities in the system with the
// given identities (adding those that don't exist), or removes them if the
// map value is nil.
func (client *Client) ReplaceIdentities(ctx context.Context, identities map[string]*Identity) error {
	ctx, traceTask := trace.NewTask(ctx, "Client.ReplaceIdentities")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.ReplaceIdentities")
	defer region.End()
	return client.postIdentities(ctx, "replace", identities)
}

// RemoveIdentities removes the named identities from the system. It's an
// error if any of the named identities do not exist.
func (client *Client) RemoveIdentities(ctx context.Context, identityNames map[string]struct{}) error {
	ctx, traceTask := trace.NewTask(ctx, "Client.RemoveIdentities")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.RemoveIdentities")
	defer region.End()
	identities := make(map[string]*Identity, len(identityNames))
	for name := range identityNames {
		identities[name] = nil
	}
	return client.postIdentities(ctx, "remove", identities)
}

func (client *Client) postIdentities(ctx context.Context, action string, identities map[string]*Identity) error {
	region := trace.StartRegion(ctx, "Client.postIdentities")
	defer region.End()
	payload := identitiesPayload{
		Action:     action,
		Identities: identities,
	}
	body, err := json.Marshal(&payload)
	if err != nil {
		return fmt.Errorf("cannot marshal identities payload: %w", err)
	}
	_, err = client.Requester(ctx).Do(ctx, &RequestOptions{
		Type:   SyncRequest,
		Method: "POST",
		Path:   "/v1/identities",
		Body:   bytes.NewReader(body),
	})
	return err
}
