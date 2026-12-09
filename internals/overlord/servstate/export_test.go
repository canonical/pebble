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

package servstate

import (
	"os/exec"
	"syscall"
	"time"

	"github.com/canonical/pebble/internals/plan"
	"github.com/canonical/pebble/internals/servicelog"
)

const (
	ServiceScheduleKind = serviceScheduleKind
	ScheduleDetailsAttr = scheduleDetailsAttr
	MaxScheduleHistory  = maxScheduleHistory
	StartedAttr         = startedAttr
)

var (
	ScheduleShouldRunNow  = scheduleShouldRunNow
	NextScheduleTime      = nextScheduleTime
	NextScheduleTimeAfter = nextScheduleTimeAfter
)

var CalculateNextBackoff = calculateNextBackoff
var GetAction = getAction

func (m *ServiceManager) RunningCmds() map[string]*exec.Cmd {
	m.servicesLock.Lock()
	defer m.servicesLock.Unlock()

	cmds := make(map[string]*exec.Cmd)
	for name, s := range m.services {
		if s.state == stateRunning {
			cmds[name] = s.cmd
		}
	}
	return cmds
}

func (m *ServiceManager) BackoffNum(serviceName string) int {
	m.servicesLock.Lock()
	defer m.servicesLock.Unlock()

	s := m.services[serviceName]
	if s == nil {
		return -1
	}
	return s.backoffNum
}

func (m *ServiceManager) Config(serviceName string) *plan.Service {
	m.servicesLock.Lock()
	defer m.servicesLock.Unlock()

	s := m.services[serviceName]
	if s == nil {
		return nil
	}
	return s.config
}

// ServiceLogBuffer returns the ring buffer for the named service, or nil if
// the service or its log buffer does not exist.
func (m *ServiceManager) ServiceLogBuffer(serviceName string) *servicelog.RingBuffer {
	m.servicesLock.Lock()
	defer m.servicesLock.Unlock()

	s := m.services[serviceName]
	if s == nil {
		return nil
	}
	return s.logs
}

func (m *ServiceManager) GetJitter(duration time.Duration) time.Duration {
	return m.getJitter(duration)
}

func FakeOkayWait(wait time.Duration) (restore func()) {
	old := okayDelay
	okayDelay = wait
	return func() {
		okayDelay = old
	}
}

// FakeKillFailDelay changes both the killDelayDefault and failDelay
// respectively for testing purposes.
func FakeKillFailDelay(newKillDelay, newFailDelay time.Duration) (restore func()) {
	old1, old2 := killDelayDefault, failDelay
	killDelayDefault, failDelay = newKillDelay, newFailDelay
	return func() {
		killDelayDefault, failDelay = old1, old2
	}
}

func FakeSetCmdCredential(f func(cmd *exec.Cmd, credential *syscall.Credential)) (restore func()) {
	old := setCmdCredential
	setCmdCredential = f
	return func() {
		setCmdCredential = old
	}
}

// FakeTimeNow fakes the system time for the service manager for testing purposes.
func FakeTimeNow(t time.Time) (restore func()) {
	old := timeNow
	timeNow = func() time.Time {
		return t
	}
	return func() {
		timeNow = old
	}
}

// FakeScheduledStartPrepared sets a function that's called after a scheduled
// start has been checked against the plan, but before it's initiated.
func FakeScheduledStartPrepared(f func()) (restore func()) {
	old := scheduledStartPrepared
	scheduledStartPrepared = f
	return func() {
		scheduledStartPrepared = old
	}
}
