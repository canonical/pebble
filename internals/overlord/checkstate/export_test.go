// Copyright (c) 2026 Canonical Ltd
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

package checkstate

import (
	"context"

	"github.com/canonical/pebble/internals/plan"
)

type fakeChecker func(ctx context.Context) error

func (f fakeChecker) check(ctx context.Context) error { return f(ctx) }

// FakeNewChecker makes every checker created by the package run f instead
// of a real HTTP, TCP, or exec check. It returns a function that restores
// the real implementation.
func FakeNewChecker(f func(ctx context.Context) error) (restore func()) {
	old := newChecker
	newChecker = func(*plan.Check) checker { return fakeChecker(f) }
	return func() { newChecker = old }
}
