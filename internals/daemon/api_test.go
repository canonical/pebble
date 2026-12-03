// Copyright (c) 2014-2020 Canonical Ltd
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

package daemon

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime/trace"
	"time"

	"gopkg.in/check.v1"

	"github.com/canonical/pebble/internals/overlord/pairingstate"
	"github.com/canonical/pebble/internals/overlord/restart"
	"github.com/canonical/pebble/internals/plan"
	"github.com/canonical/pebble/internals/reaper"
)

var _ = check.Suite(&apiSuite{})

type apiSuite struct {
	d *Daemon

	pebbleDir string

	overlordStarted bool
}

func (s *apiSuite) SetUpTest(c *check.C) {
	plan.RegisterSectionExtension(pairingstate.PairingField, &pairingstate.SectionExtension{})
	err := reaper.Start()
	if err != nil {
		c.Fatalf("cannot start reaper: %v", err)
	}

	s.pebbleDir = c.MkDir()
}

func (s *apiSuite) TearDownTest(c *check.C) {
	ctx := context.Background()
	if s.d != nil {
		s.d.Overlord().Stop()
		s.d = nil
	}
	s.overlordStarted = false
	s.pebbleDir = ""

	err := reaper.Stop(ctx)
	if err != nil {
		c.Fatalf("cannot stop reaper: %v", err)
	}
	plan.UnregisterSectionExtension(pairingstate.PairingField)
}

func (s *apiSuite) daemon(ctx context.Context, c *check.C) *Daemon {
	region := trace.StartRegion(ctx, "apiSuite.daemon")
	defer region.End()
	if s.d != nil {
		panic("called daemon() twice")
	}
	d, err := New(ctx, &Options{Dir: s.pebbleDir})
	c.Assert(err, check.IsNil)
	d.addRoutes()

	c.Assert(d.overlord.StartUp(), check.IsNil)

	s.d = d
	return d
}

func (s *apiSuite) startOverlord() {
	s.overlordStarted = true
	s.d.overlord.Loop()
}

func apiCmd(path string) *Command {
	for _, cmd := range API {
		if cmd.Path == path {
			return cmd
		}
	}
	panic("no command with path " + path)
}

func (s *apiSuite) TestSysInfo(c *check.C) {
	ctx := context.Background()
	sysInfoCmd := apiCmd("/v1/system-info")
	c.Assert(sysInfoCmd.GET, check.NotNil)
	c.Check(sysInfoCmd.PUT, check.IsNil)
	c.Check(sysInfoCmd.POST, check.IsNil)

	rec := httptest.NewRecorder()

	d := s.daemon(ctx, c)
	d.Version = "42b1"
	d.options.HTTPAddress = ":4000"
	d.options.HTTPSAddress = ":4443"
	state := d.overlord.State()
	state.Lock()
	_, err := restart.Manager(state, "ffffffff-ffff-ffff-ffff-ffffffffffff", nil)
	state.Unlock()
	c.Assert(err, check.IsNil)

	sysInfoCmd.GET(sysInfoCmd, &http.Request{}, nil).ServeHTTP(rec, nil)
	c.Check(rec.Code, check.Equals, 200)
	c.Check(rec.Result().Header.Get("Content-Type"), check.Equals, "application/json")

	expected := map[string]any{
		"boot-id":       "ffffffff-ffff-ffff-ffff-ffffffffffff",
		"http-address":  ":4000",
		"https-address": ":4443",
		"version":       "42b1",
	}
	var rsp resp
	c.Assert(json.Unmarshal(rec.Body.Bytes(), &rsp), check.IsNil)
	c.Check(rsp.Status, check.Equals, 200)
	c.Check(rsp.Type, check.Equals, ResponseTypeSync)
	c.Check(rsp.Result, check.DeepEquals, expected)
}

func fakeEnv(key, value string) (restore func()) {
	oldEnv, envWasSet := os.LookupEnv(key)
	err := os.Setenv(key, value)
	if err != nil {
		panic(err)
	}
	return func() {
		var err error
		if envWasSet {
			err = os.Setenv(key, oldEnv)
		} else {
			err = os.Unsetenv(key)
		}
		if err != nil {
			panic(err)
		}
	}
}

func createTestClientCertificate(c *check.C) *x509.Certificate {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	c.Assert(err, check.IsNil)

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, privateKey.Public(), privateKey)
	c.Assert(err, check.IsNil)

	cert, err := x509.ParseCertificate(certDER)
	c.Assert(err, check.IsNil)
	return cert
}
