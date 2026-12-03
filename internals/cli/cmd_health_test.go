// Copyright (c) 2023 Canonical Ltd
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

package cli_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"gopkg.in/check.v1"

	"github.com/canonical/pebble/internals/cli"
)

func (s *PebbleSuite) TestHealth(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		c.Assert(r.Method, check.Equals, "GET")
		c.Assert(r.URL.Path, check.Equals, "/v1/health")
		c.Assert(r.URL.Query(), check.DeepEquals, url.Values{})
		fmt.Fprintf(w, `{
			"type": "sync",
			"status-code": 200,
			"result": {"healthy": true}
		}`)
	})

	restore := fakeArgs("pebble", "health")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 0)
	c.Check(s.Stdout(), check.Equals, "healthy\n")
	c.Check(s.Stderr(), check.Equals, "")
}

func (s *PebbleSuite) TestHealthLevel(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		c.Assert(r.Method, check.Equals, "GET")
		c.Assert(r.URL.Path, check.Equals, "/v1/health")
		c.Assert(r.URL.Query(), check.DeepEquals, url.Values{"level": {"alive"}})
		fmt.Fprintf(w, `{
			"type": "sync",
			"status-code": 502,
			"result": {"healthy": false}
		}`)
	})

	restore := fakeArgs("pebble", "health", "--level", "alive")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 1)
	c.Check(s.Stdout(), check.Equals, "unhealthy\n")
	c.Check(s.Stderr(), check.Equals, "")
}

func (s *PebbleSuite) TestHealthSpecificChecks(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		c.Assert(r.Method, check.Equals, "GET")
		c.Assert(r.URL.Path, check.Equals, "/v1/health")
		c.Assert(r.URL.Query(), check.DeepEquals, url.Values{
			"level": {"ready"},
			"names": {"chk1", "chk3"},
		})
		fmt.Fprintf(w, `{
			"type": "sync",
			"status-code": 200,
			"result": {"healthy": true}
		}`)
	})

	restore := fakeArgs("pebble", "health", "--level", "ready", "chk1", "chk3")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 0)
	c.Check(s.Stdout(), check.Equals, "healthy\n")
	c.Check(s.Stderr(), check.Equals, "")
}

func (s *PebbleSuite) TestHealthBadLevel(c *check.C) {
	ctx := context.Background()
	restore := fakeArgs("pebble", "health", "--level", "foo")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 1)
	c.Check(s.Stdout(), check.Equals, "")
	c.Check(s.Stderr(), check.Matches, "error: Invalid value .* Allowed values are: alive or ready\n")
}

func (s *PebbleSuite) TestHealthJSON(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{
			"type": "sync",
			"status-code": 200,
			"result": {"healthy": true}
		}`)
	})

	restore := fakeArgs("pebble", "health", "--format", "json")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 0)
	c.Check(s.Stdout(), check.Equals, `{"healthy":true}`+"\n")
	c.Check(s.Stderr(), check.Equals, "")
}

func (s *PebbleSuite) TestHealthUnhealthyJSON(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{
			"type": "sync",
			"status-code": 502,
			"result": {"healthy": false}
		}`)
	})

	restore := fakeArgs("pebble", "health", "--format", "json")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	// Ensure an unhealthy check does not fail with JSON output.
	c.Check(exitCode, check.Equals, 0)
	c.Check(s.Stdout(), check.Equals, `{"healthy":false}`+"\n")
	c.Check(s.Stderr(), check.Equals, "")
}

func (s *PebbleSuite) TestHealthYAML(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{
			"type": "sync",
			"status-code": 200,
			"result": {"healthy": true}
		}`)
	})

	restore := fakeArgs("pebble", "health", "--format", "yaml")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 0)
	c.Check(s.Stdout(), check.Equals, "healthy: true\n")
	c.Check(s.Stderr(), check.Equals, "")
}

func (s *PebbleSuite) TestHealthUnhealthyYAML(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{
			"type": "sync",
			"status-code": 502,
			"result": {"healthy": false}
		}`)
	})

	restore := fakeArgs("pebble", "health", "--format", "yaml")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	// Ensure an unhealthy check does not fail with YAML output.
	c.Check(exitCode, check.Equals, 0)
	c.Check(s.Stdout(), check.Equals, "healthy: false\n")
	c.Check(s.Stderr(), check.Equals, "")
}

func (s *PebbleSuite) TestHealthInvalidFormat(c *check.C) {
	ctx := context.Background()
	restore := fakeArgs("pebble", "health", "--format", "foobar")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 1)
	c.Check(s.Stdout(), check.Equals, "")
	c.Check(s.Stderr(), check.Matches, "error: Invalid value .* Allowed values are: text, json or yaml\n")
}

func (s *PebbleSuite) TestHealthInvalidResponseYAML(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprintf(w, `bad`)
	})

	restore := fakeArgs("pebble", "health", "--format", "yaml")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 1)
}

func (s *PebbleSuite) TestHealthInvalidResponseJSON(c *check.C) {
	ctx := context.Background()
	s.RedirectClientToTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprintf(w, `bad`)
	})

	restore := fakeArgs("pebble", "health", "--format", "json")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, check.Equals, 1)
}
