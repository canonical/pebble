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

package overlord_test

// test the various managers and their operation together through overlord

import (
	"context"
	. "gopkg.in/check.v1"

	"github.com/canonical/pebble/internals/overlord"
	"github.com/canonical/pebble/internals/testutil"
)

type mgrsSuite struct {
	testutil.BaseTest

	dir string

	o *overlord.Overlord
}

var (
	_ = Suite(&mgrsSuite{})
)

func (s *mgrsSuite) SetUpTest(c *C) {
	ctx := context.Background()
	s.BaseTest.SetUpTest(c)

	s.dir = c.MkDir()

	o, err := overlord.New(ctx, &overlord.Options{PebbleDir: s.dir})
	c.Assert(err, IsNil)
	err = o.StartUp()
	c.Assert(err, IsNil)
	s.o = o
}

func (s *mgrsSuite) TearDownTest(c *C) {
	if s.o != nil {
		c.Assert(s.o.Stop(), IsNil)
	}
}
