// Copyright (c) 2025 Canonical Ltd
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

package pairingstate_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	. "gopkg.in/check.v1"
	"gopkg.in/yaml.v3"

	"github.com/canonical/pebble/internals/overlord"
	"github.com/canonical/pebble/internals/overlord/identities"
	"github.com/canonical/pebble/internals/overlord/pairingstate"
	"github.com/canonical/pebble/internals/overlord/state"
	"github.com/canonical/pebble/internals/plan"
	"github.com/canonical/pebble/internals/testutil"
)

// Hook up check.v1 into the "go test" runner.
func Test(t *testing.T) {
	testutil.PrintGoroutineLeaks(t, TestingT)
}

type pairingSuite struct {
	overlord      *overlord.Overlord
	state         *state.State
	manager       *pairingstate.PairingManager
	identitiesMgr *identities.Manager
}

var _ = Suite(&pairingSuite{})

func (ps *pairingSuite) SetUpTest(c *C) {
	ctx := context.Background()
	plan.RegisterSectionExtension(pairingstate.PairingField, &pairingstate.SectionExtension{})

	ps.overlord = overlord.Fake(ctx)
	ps.state = ps.overlord.State()
	ps.overlord.Loop()
}

func (ps *pairingSuite) TearDownTest(c *C) {
	ps.overlord.Stop()
	plan.UnregisterSectionExtension(pairingstate.PairingField)
}

// newManager creates a new pairing manager only after it
// persists the paired state.
func (ps *pairingSuite) newManager(c *C, s *pairingstate.PairingDetails) {

	if s != nil {
		ps.state.Lock()
		ps.state.Set(pairingstate.PairingDetailsAttr, *s)
		ps.state.Unlock()
	}

	var err error
	ps.identitiesMgr, err = identities.NewManager(ps.state)
	c.Assert(err, IsNil)

	ps.manager, err = pairingstate.NewManager(ps.state, ps.identitiesMgr)
	c.Assert(err, IsNil)

	ps.overlord.AddManager(ps.manager)
	err = ps.overlord.StartUp()
	c.Assert(err, IsNil)
}

// PairingDetails returns the persisted pairing state.
func (ps *pairingSuite) PairingDetails() *pairingstate.PairingDetails {
	ps.state.Lock()
	defer ps.state.Unlock()

	s := &pairingstate.PairingDetails{}
	ps.state.Get(pairingstate.PairingDetailsAttr, &s)
	return s
}

// updatePlan simulates a plan update with the supplied option set.
func (ps *pairingSuite) updatePlan(mode pairingstate.Mode) {
	config := &pairingstate.PairingConfig{Mode: mode}
	testPlan := plan.NewPlan()
	testPlan.Sections[pairingstate.PairingField] = config
	ps.manager.PlanChanged(testPlan)
}

// expectWindowEnableDisable makes sure that the pairing window enable phase,
// and the following transition to disable happens within reasonable bounds.
// The overlord's ensure loop will automatically handle calling Ensure() on the manager.
func (ps *pairingSuite) expectWindowEnableDisable(c *C, timeout time.Duration) {
	start := time.Now()

	// 25% jitter
	testJitter := timeout / 4

	// 1. Window just opened, so should be enabled.
	c.Assert(ps.manager.PairingEnabled(), Equals, true)

	// 2. Let's wait for the timeout to almost elapse, so that we can
	//    check the state towards the end of the window.
	time.Sleep(timeout - testJitter)

	// 3. Window should still be open just before timeout.
	if !ps.manager.PairingEnabled() {
		c.Fatalf("pairing window disable happened before %v timeout", timeout)
	}

	// 4. Window should disable itself towards the end of the timeout.
	// The overlord's ensure loop will call Ensure() automatically.
	deadline := start.Add(timeout + testJitter)
	for time.Now().Before(deadline) {
		if !ps.manager.PairingEnabled() {
			// Window should be disabled soon after timeout.
			return
		}
		time.Sleep(time.Millisecond)
	}
	c.Fatalf("pairing window did not disable within expected %v", timeout)
}

// generateTestClientCert creates a self-signed client certificate for testing.
func generateTestClientCert(c *C) *x509.Certificate {
	// Generate ed25519 key pair
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	c.Assert(err, IsNil)

	// Generate serial number
	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	c.Assert(err, IsNil)

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName: "test-client",
		},
		NotBefore:             now,
		NotAfter:              now.Add(24 * time.Hour), // Valid for 24 hours
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}

	// Create self-signed certificate
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, privateKey.Public(), privateKey)
	c.Assert(err, IsNil)

	// Parse certificate from DER
	cert, err := x509.ParseCertificate(certDER)
	c.Assert(err, IsNil)

	return cert
}

// parseCombineLayers combines layers into a final plan, allowing us to confirm
// the section extension works.
func parseCombineLayers(yamls []string) (*plan.Layer, error) {
	var layers []*plan.Layer
	for i, yaml := range yamls {
		layer, err := plan.ParseLayer(i, fmt.Sprintf("test-plan-layer-%v", i), []byte(yaml))
		if err != nil {
			return nil, err
		}
		layers = append(layers, layer)
	}
	return plan.CombineLayers(layers...)
}

// layerYAML presents a plan as a marshalled YAML string.
func layerYAML(c *C, layer *plan.Layer) string {
	yml, err := yaml.Marshal(layer)
	c.Assert(err, IsNil)
	return strings.TrimSpace(string(yml))
}
