// Copyright (c) 2022 Canonical Ltd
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

package client_test

import (
	"context"
	"encoding/json"
	"net/url"

	"gopkg.in/check.v1"

	"github.com/canonical/pebble/client"
)

func (cs *clientSuite) TestChecksGet(c *check.C) {
	ctx := context.Background()
	cs.rsp = `{
		"result": [
			{"name": "chk1", "status": "up"},
			{"name": "chk3", "status": "down", "failures": 42},
			{"name": "chk5", "status": "inactive"}
		],
		"status": "OK",
		"status-code": 200,
		"type": "sync"
	}`

	opts := client.ChecksOptions{
		Level: client.AliveLevel,
		Names: []string{"chk1", "chk3", "chk5"},
	}
	checks, err := cs.cli.Checks(ctx, &opts)
	c.Assert(err, check.IsNil)
	c.Assert(checks, check.DeepEquals,
		[]*client.CheckInfo{{
			Name:   "chk1",
			Status: client.CheckStatusUp,
		}, {
			Name:     "chk3",
			Status:   client.CheckStatusDown,
			Failures: 42,
		}, {
			Name:   "chk5",
			Status: client.CheckStatusInactive,
		}})
	c.Assert(cs.req.Method, check.Equals, "GET")
	c.Assert(cs.req.URL.Path, check.Equals, "/v1/checks")
	c.Assert(cs.req.URL.Query(), check.DeepEquals, url.Values{
		"level": {"alive"},
		"names": {"chk1", "chk3", "chk5"},
	})
}

func (cs *clientSuite) TestChecksNilOptions(c *check.C) {
	ctx := context.Background()
	cs.rsp = `{
		"type": "sync",
		"status-code": 200,
		"status": "OK",
		"result": []
	}`

	checks, err := cs.cli.Checks(ctx, nil)
	c.Assert(err, check.IsNil)
	c.Assert(checks, check.HasLen, 0)
	c.Assert(cs.req.URL.Query(), check.DeepEquals, url.Values{})
}
func (cs *clientSuite) TestStartChecks(c *check.C) {
	ctx := context.Background()
	cs.rsp = `{
		"result": {"changed": ["chk1", "chk2"]},
		"status": "OK",
		"status-code": 200,
		"type": "sync"
	}`

	opts := client.ChecksActionOptions{
		Names: []string{"chk1", "chk2"},
	}
	results, err := cs.cli.StartChecks(ctx, &opts)
	c.Check(err, check.IsNil)
	c.Check(results.Changed, check.DeepEquals, []string{"chk1", "chk2"})
	c.Assert(cs.req.Method, check.Equals, "POST")
	c.Assert(cs.req.URL.Path, check.Equals, "/v1/checks")

	var body map[string]any
	c.Assert(json.NewDecoder(cs.req.Body).Decode(&body), check.IsNil)
	c.Check(body, check.HasLen, 2)
	c.Check(body["action"], check.Equals, "start")
	c.Check(body["checks"], check.DeepEquals, []any{"chk1", "chk2"})
}

func (cs *clientSuite) TestStopChecks(c *check.C) {
	ctx := context.Background()
	cs.rsp = `{
		"result": {"changed": ["chk1"]},
		"status": "OK",
		"status-code": 200,
		"type": "sync"
	}`

	opts := client.ChecksActionOptions{
		Names: []string{"chk1", "chk2"},
	}
	results, err := cs.cli.StopChecks(ctx, &opts)
	c.Check(err, check.IsNil)
	c.Check(results.Changed, check.DeepEquals, []string{"chk1"})
	c.Assert(cs.req.Method, check.Equals, "POST")
	c.Assert(cs.req.URL.Path, check.Equals, "/v1/checks")

	var body map[string]any
	c.Assert(json.NewDecoder(cs.req.Body).Decode(&body), check.IsNil)
	c.Check(body, check.HasLen, 2)
	c.Check(body["action"], check.Equals, "stop")
	c.Check(body["checks"], check.DeepEquals, []any{"chk1", "chk2"})
}

func (cs *clientSuite) TestRefreshCheck(c *check.C) {
	ctx := context.Background()
	cs.rsp = `{
		"result": {
			"info": {
				"name": "chk1",
				"startup": "enabled",
				"status": "up",
				"failures": 0,
				"threshold": 3,
				"change-id": "42"
			}
		},
		"status": "OK",
		"status-code": 200,
		"type": "sync"
}`

	opts := client.RefreshCheckOptions{
		Name: "chk1",
	}
	results, err := cs.cli.RefreshCheck(ctx, &opts)
	c.Check(err, check.IsNil)
	c.Check(results.Info, check.DeepEquals, client.CheckInfo{
		Name:      "chk1",
		Startup:   "enabled",
		Status:    "up",
		Failures:  0,
		Threshold: 3,
		ChangeID:  "42",
	})
	c.Check(results.Error, check.Equals, "")
	c.Assert(cs.req.Method, check.Equals, "POST")
	c.Assert(cs.req.URL.Path, check.Equals, "/v1/checks/refresh")
	var body map[string]any
	c.Assert(json.NewDecoder(cs.req.Body).Decode(&body), check.IsNil)
	c.Check(body, check.HasLen, 1)
	c.Check(body["name"], check.Equals, "chk1")
}

func (cs *clientSuite) TestRefreshCheckError(c *check.C) {
	ctx := context.Background()
	cs.rsp = `{
		"result": {
			"info": {
				"name": "chk1",
				"startup": "enabled",
				"status": "up",
				"failures": 0,
				"threshold": 3,
				"change-id": "42"
			},
			"error": "some error"
		},
		"status": "OK",
		"status-code": 200,
		"type": "sync"
}`

	opts := client.RefreshCheckOptions{
		Name: "chk1",
	}
	results, err := cs.cli.RefreshCheck(ctx, &opts)
	c.Check(err, check.IsNil)
	c.Check(results.Info, check.DeepEquals, client.CheckInfo{
		Name:      "chk1",
		Startup:   "enabled",
		Status:    "up",
		Failures:  0,
		Threshold: 3,
		ChangeID:  "42",
	})
	c.Check(results.Error, check.Equals, "some error")
	c.Assert(cs.req.Method, check.Equals, "POST")
	c.Assert(cs.req.URL.Path, check.Equals, "/v1/checks/refresh")
}
