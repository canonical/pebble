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

package servstate_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	. "gopkg.in/check.v1"

	"github.com/canonical/pebble/internals/overlord/servstate"
	"github.com/canonical/pebble/internals/overlord/state"
)

// fakeCheckWaiters gives us `pendingCheckWait`s on a channel as they
// are started with `waitForSuccess`. Production does not have an
// equivalent structure -- in-flight waiters are tracked implicitly by
// goroutines parked in real CheckWaiters. When you receive on the
// `waiters` channel, this represents the function call being made,
// and when you send on its `result` channel, this models the function
// returning (you determine the value it returns). Waits deliberately
// do not return when their ctx is canceled, so that tests can deliver
// a result after the service has left the latching state.
type fakeCheckWaiters struct {
	waiters chan *pendingCheckWait
	closed  chan struct{}
}

// pendingCheckWait represents a single in-progress call to a
// `CheckWaiter`. It effectively models a "stack frame" for the
// `CheckWaiter` call -- `check` and `ctx` are the inputs, and
// `result` receives the return value.
type pendingCheckWait struct {
	check  string
	ctx    context.Context
	result chan error
}

// newFakeCheckWaiters creates a fakeCheckWaiters and sets its
// waitForSuccess method as the service manager's check waiter. Any
// waiters still in progress at the end of the test are released.
func (s *S) newFakeCheckWaiters() *fakeCheckWaiters {
	w := &fakeCheckWaiters{
		waiters: make(chan *pendingCheckWait, 10),
		closed:  make(chan struct{}),
	}
	s.AddCleanup(func() { close(w.closed) })
	s.manager.SetCheckWaiter(w.waitForSuccess)
	return w
}

// waitForSuccess is the mock CheckWaiter. Unlike the real
// CheckWaiter, we can control the value returned here by sending on
// the pendingCheckWait's `result` channel.
func (w *fakeCheckWaiters) waitForSuccess(ctx context.Context, check string) error {
	lw := &pendingCheckWait{check: check, ctx: ctx, result: make(chan error, 1)}
	w.waiters <- lw
	select {
	case err := <-lw.result:
		return err
	case <-w.closed:
		return context.Canceled
	}
}

// next returns the next n waiters, sorted by check name.
func (w *fakeCheckWaiters) next(c *C, n int) []*pendingCheckWait {
	var waiters []*pendingCheckWait
	for range n {
		select {
		case lw := <-w.waiters:
			waiters = append(waiters, lw)
		case <-time.After(10 * time.Second):
			c.Fatalf("timed out waiting for latch check waiters (got %d of %d)", len(waiters), n)
		}
	}
	sort.Slice(waiters, func(i, j int) bool { return waiters[i].check < waiters[j].check })
	return waiters
}

// assertNoMoreWaits asserts that no further waiters have been started.
func (w *fakeCheckWaiters) assertNoMoreWaits(c *C) {
	select {
	case lw := <-w.waiters:
		c.Fatalf("unexpected wait for latch check %q", lw.check)
	default:
	}
}

func waiterCanceled(c *C, lw *pendingCheckWait) {
	select {
	case <-lw.ctx.Done():
	case <-time.After(10 * time.Second):
		c.Fatalf("timed out waiting for latch check %q wait to be canceled", lw.check)
	}
}

func assertNotReady(c *C, chg *state.Change) {
	select {
	case <-chg.Ready():
		c.Fatalf("change %q unexpectedly ready", chg.Summary())
	default:
	}
}

// startServicesNoWait creates a change to start the services, without
// waiting for it to be ready.
func (s *S) startServicesNoWait(c *C, lanes [][]string) *state.Change {
	s.st.Lock()
	ts, err := servstate.Start(s.st, lanes)
	c.Assert(err, IsNil)
	chg := s.st.NewChange("test", "Start test")
	chg.AddAll(ts)
	s.st.Unlock()
	s.runner.Ensure()
	return chg
}

const latchLayer = `
services:
    latch1:
        override: replace
        command: %s
        on-failure: ignore
        on-check-success:
            chk1: latch
            chk2: latch
            chk3: ignore
checks:
    chk1:
        override: replace
        exec:
            command: "true"
    chk2:
        override: replace
        startup: disabled
        exec:
            command: "true"
    chk3:
        override: replace
        exec:
            command: "true"
`

// latchFailureLayer is like latchLayer, but with a single latch check
// that also has an on-check-failure action, so tests can trigger
// check failures for a latching or running service.
const latchFailureLayer = `
services:
    latch1:
        override: replace
        command: %s
        kill-delay: 100ms
        on-failure: ignore
        on-check-success:
            chk1: latch
        on-check-failure:
            chk1: restart
checks:
    chk1:
        override: replace
        exec:
            command: "true"
`

func (s *S) TestLatchChecks(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	s.planAddLayer(c, fmt.Sprintf(latchLayer, "sleep 10"))
	s.planChanged(c)

	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})

	// Only the latch checks are waited for, not the "ignore" one.
	waiters := w.next(c, 2)
	c.Assert(waiters[0].check, Equals, "chk1")
	c.Assert(waiters[1].check, Equals, "chk2")

	svc := s.serviceByName(c, "latch1")
	c.Check(svc.Current, Equals, servstate.StatusActive)
	c.Check(svc.Latching, Equals, true)

	// One check passing isn't enough to latch.
	waiters[0].result <- nil
	time.Sleep(50 * time.Millisecond)
	w.assertNoMoreWaits(c)
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, true)
	assertNotReady(c, chg)

	// Once all latch checks pass, the service is running and the start
	// change completes.
	waiters[1].result <- nil
	waitChangeReady(c, s.runner, chg, "Start test")
	s.st.Lock()
	c.Check(chg.Status(), Equals, state.DoneStatus, Commentf("Error: %v", chg.Err()))
	s.st.Unlock()

	svc = s.serviceByName(c, "latch1")
	c.Check(svc.Current, Equals, servstate.StatusActive)
	c.Check(svc.Latching, Equals, false)

	// Latching cancels the waiters.
	waiterCanceled(c, waiters[0])
	waiterCanceled(c, waiters[1])
}

// TestOnCheckFailureIgnoredWhileLatching pins the deliberate behavior
// that on-check-failure actions are not applied to a service that is
// still latching. Latch checks are essentially readiness checks, so
// they may fail a few times before the service latches: for example,
// a check can depend on another service that is not ready yet. While
// the service is waiting for its checks, it would be pointless to
// restart it, and wrong to shut it down. The second half of the test
// shows that the same failure is acted on once the service has
// latched, so the first half is meaningful.
func (s *S) TestOnCheckFailureIgnoredWhileLatching(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	s.planAddLayer(c, fmt.Sprintf(latchFailureLayer, "sleep 100"))
	s.planChanged(c)

	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})
	waiters := w.next(c, 1)

	// Check failure while the service is latching: the restart action
	// must not be applied.
	s.manager.CheckFailed("chk1")
	svc := s.serviceByName(c, "latch1")
	c.Check(svc.Current, Equals, servstate.StatusActive)
	c.Check(svc.Latching, Equals, true)
	w.assertNoMoreWaits(c)

	// Let the service latch and reach the running state.
	waiters[0].result <- nil
	waitChangeReady(c, s.runner, chg, "Start test")
	svc = s.serviceByName(c, "latch1")
	c.Check(svc.Current, Equals, servstate.StatusActive)
	c.Check(svc.Latching, Equals, false)

	// The same failure now applies the restart action: the process is
	// killed, and the restart's new bring-up must latch again (a new
	// waiter appears; a restart is the only path that would produce
	// one, so w.next would time out if the action had been ignored).
	s.manager.CheckFailed("chk1")
	waiters2 := w.next(c, 1)

	// The restart goes through the backoff machinery, and the new
	// bring-up goes through latching rather than straight to running.
	c.Check(s.manager.BackoffNum("latch1"), Equals, 1)
	s.waitUntilService(c, "latch1", func(svc *servstate.ServiceInfo) bool {
		return svc.Latching
	})
	w.assertNoMoreWaits(c)

	waiters2[0].result <- nil
	s.waitUntilService(c, "latch1", func(svc *servstate.ServiceInfo) bool {
		return svc.Current == servstate.StatusActive && !svc.Latching
	})
}

func (s *S) TestLatchStopWhileLatching(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	s.planAddLayer(c, fmt.Sprintf(latchLayer, "sleep 10"))
	s.planChanged(c)

	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})
	waiters := w.next(c, 2)

	stopChg := s.stopServices(c, [][]string{{"latch1"}})
	s.st.Lock()
	c.Check(stopChg.Status(), Equals, state.DoneStatus, Commentf("Error: %v", stopChg.Err()))
	s.st.Unlock()

	waiterCanceled(c, waiters[0])
	waiterCanceled(c, waiters[1])

	waitChangeReady(c, s.runner, chg, "Start test")
	s.st.Lock()
	c.Check(chg.Status(), Equals, state.ErrorStatus)
	c.Check(chg.Err(), ErrorMatches, `(?s).*stopped before latch checks passed.*`)
	s.st.Unlock()
}

func (s *S) TestLatchExitWhileLatching(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	exitPath := filepath.Join(s.dir, "exit")
	command := fmt.Sprintf(`/bin/sh -c "while [ ! -f %s ]; do sleep 0.01; done; exit 3"`, exitPath)
	s.planAddLayer(c, fmt.Sprintf(latchLayer, command))
	s.planChanged(c)

	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})
	waiters := w.next(c, 2)

	// Make the service exit while it's latching.
	err := os.WriteFile(exitPath, nil, 0o644)
	c.Assert(err, IsNil)

	waiterCanceled(c, waiters[0])
	waiterCanceled(c, waiters[1])

	waitChangeReady(c, s.runner, chg, "Start test")
	s.st.Lock()
	c.Check(chg.Status(), Equals, state.ErrorStatus)
	c.Check(chg.Err(), ErrorMatches, `(?s).*exited while latching with code 3, will ignore.*`)
	s.st.Unlock()

	svc := s.serviceByName(c, "latch1")
	c.Check(svc.Current, Equals, servstate.StatusError)
	c.Check(svc.Latching, Equals, false)
}

func (s *S) TestLatchRestartAfterExitDuringLatching(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	exitPath := filepath.Join(s.dir, "exit")
	// The service waits for the exit file, removes it, and exits with a
	// failure. The restarted instance finds no file, so it stays up long
	// enough to pass the okay delay and re-latch.
	command := fmt.Sprintf(`/bin/sh -c "while [ ! -f %s ]; do sleep 0.01; done; rm %s; exit 3"`, exitPath, exitPath)
	s.planAddLayer(c, fmt.Sprintf(`
services:
    latch1:
        override: replace
        command: %s
        on-failure: restart
        backoff-delay: 10ms
        on-check-success:
            chk1: latch
checks:
    chk1:
        override: replace
        startup: disabled
        exec:
            command: "true"
`, command))
	s.planChanged(c)

	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})
	waiters1 := w.next(c, 1)
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, true)

	// Make the service exit while it's latching. With on-failure: restart
	// this fails the start task and puts the service into backoff.
	err := os.WriteFile(exitPath, nil, 0o644)
	c.Assert(err, IsNil)
	waiterCanceled(c, waiters1[0])

	waitChangeReady(c, s.runner, chg, "Start test")
	s.st.Lock()
	c.Check(chg.Status(), Equals, state.ErrorStatus)
	c.Check(chg.Err(), ErrorMatches, `(?s).*exited while latching with code 3, will restart.*`)
	s.st.Unlock()
	c.Check(s.manager.BackoffNum("latch1"), Equals, 1)

	// After the backoff, the service must be brought up again from
	// scratch, since it did not finish latching before the restart.
	waiters2 := w.next(c, 1)
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, true)
	c.Check(s.manager.BackoffNum("latch1"), Equals, 1)

	waiters2[0].result <- nil
	s.waitUntilService(c, "latch1", func(svc *servstate.ServiceInfo) bool {
		return !svc.Latching && svc.Current == servstate.StatusActive
	})
	// Check that there was not another backoff after the first
	c.Check(s.manager.BackoffNum("latch1"), Equals, 1)
}

func (s *S) TestLatchStaleSuccessIgnored(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	s.planAddLayer(c, fmt.Sprintf(latchLayer, "sleep 10"))
	s.planChanged(c)

	// Start the service, then stop it while it's latching.
	chg1 := s.startServicesNoWait(c, [][]string{{"latch1"}})
	oldWaits := w.next(c, 2)
	s.stopServices(c, [][]string{{"latch1"}})
	waitChangeReady(c, s.runner, chg1, "Start test")

	// Start it again, so it's latching for a second time.
	chg2 := s.startServicesNoWait(c, [][]string{{"latch1"}})
	newWaits := w.next(c, 2)

	// Successes from the first latching period arrive late, and must not
	// count towards the second.
	oldWaits[0].result <- nil
	oldWaits[1].result <- nil
	time.Sleep(50 * time.Millisecond)
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, true)
	assertNotReady(c, chg2)

	newWaits[0].result <- nil
	newWaits[1].result <- nil
	waitChangeReady(c, s.runner, chg2, "Start test")
	s.st.Lock()
	c.Check(chg2.Status(), Equals, state.DoneStatus, Commentf("Error: %v", chg2.Err()))
	s.st.Unlock()
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, false)
}

func (s *S) TestStopWaitsForEarlierLatchWaiters(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	s.planAddLayer(c, `
services:
    latch1:
        override: replace
        command: sleep 10
        on-check-success:
            chk1: latch
checks:
    chk1:
        override: replace
        startup: disabled
        exec:
            command: "true"
`)
	s.planChanged(c)

	// Start the service, then stop it while it's latching.
	// Stopping kills the first run's latch tomb and cancels its
	// waiter, but the fake waiter does not return on
	// cancellation, so its goroutine is still running.
	chg1 := s.startServicesNoWait(c, [][]string{{"latch1"}})
	oldWait := w.next(c, 1)[0]
	s.stopServices(c, [][]string{{"latch1"}})
	waitChangeReady(c, s.runner, chg1, "Start test")
	waiterCanceled(c, oldWait)

	// Start the service again. The second run's latch tomb
	// replaces the first in serviceData.latchTomb.
	s.startServicesNoWait(c, [][]string{{"latch1"}})
	newWait := w.next(c, 1)[0]

	stopped := make(chan struct{})
	go func() {
		s.manager.Stop()
		close(stopped)
	}()

	// Stop cancels the second run's wait.
	waiterCanceled(c, newWait)

	// Once the second run has exited, Stop must
	// still be waiting for the first.
	newWait.result <- context.Canceled
	select {
	case <-stopped:
		c.Fatalf("Stop returned before the earlier latch run exited")
	case <-time.After(100 * time.Millisecond):
	}

	// Stop returns once the first run has exited too.
	oldWait.result <- context.Canceled
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		c.Fatalf("timed out waiting for Stop to return")
	}
}

func (s *S) TestLatchCheckWaitError(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	s.planAddLayer(c, fmt.Sprintf(latchLayer, "sleep 10"))
	s.planChanged(c)

	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})
	waiters := w.next(c, 2)

	// A wait that fails (rather than being canceled) doesn't latch the
	// service, even if the other check passes.
	waiters[0].result <- fmt.Errorf("check gone")
	waiters[1].result <- nil
	time.Sleep(50 * time.Millisecond)
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, true)
	assertNotReady(c, chg)

	s.stopServices(c, [][]string{{"latch1"}})
	waitChangeReady(c, s.runner, chg, "Start test")
}

// waitRunningCmd waits until the service is in the running state with a
// process other than notPID, and returns the new process's PID.
func (s *S) waitRunningCmd(c *C, service string, notPID int) int {
	for range 1000 {
		if cmd, ok := s.manager.RunningCmds()[service]; ok && cmd.Process.Pid != notPID {
			return cmd.Process.Pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.Fatalf("timed out waiting for service %q to be running", service)
	return 0
}

func (s *S) TestLatchBackoffAfterRunningRelatches(c *C) {
	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	exitPath := filepath.Join(s.dir, "exit")
	// The service waits for the exit file, removes it, and exits with a
	// failure. The restarted instance finds no file, so it stays up.
	command := fmt.Sprintf(`/bin/sh -c "while [ ! -f %s ]; do sleep 0.01; done; rm %s; exit 3"`, exitPath, exitPath)
	s.planAddLayer(c, fmt.Sprintf(`
services:
    latch1:
        override: replace
        command: %s
        on-failure: restart
        backoff-delay: 10ms
        on-check-success:
            chk1: latch
checks:
    chk1:
        override: replace
        startup: disabled
        exec:
            command: "true"
`, command))
	s.planChanged(c)

	// Latch the service so that it reaches running.
	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})
	waiters := w.next(c, 1)
	waiters[0].result <- nil
	waitChangeReady(c, s.runner, chg, "Start test")
	s.st.Lock()
	c.Check(chg.Status(), Equals, state.DoneStatus, Commentf("Error: %v", chg.Err()))
	s.st.Unlock()
	pid := s.waitRunningCmd(c, "latch1", 0)

	// Make the running service exit, so that it's restarted by the
	// backoff logic.
	err := os.WriteFile(exitPath, nil, 0o644)
	c.Assert(err, IsNil)

	// The restarted process is brought up from scratch: after its okay
	// delay it must latch again before it's considered running.
	waiters2 := w.next(c, 1)
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, true)
	waiters2[0].result <- nil
	s.waitRunningCmd(c, "latch1", pid)
	c.Check(s.manager.BackoffNum("latch1"), Equals, 1)
	c.Check(s.serviceByName(c, "latch1").Latching, Equals, false)
	w.assertNoMoreWaits(c)
}

func (s *S) TestLatchIgnoresOkayDelayFromEarlierBringUp(c *C) {
	// Use an okay delay that's longer than the backoff delay, so that the
	// first bring-up's okay-delay timer fires during the second
	// bring-up's okay delay.
	const okayDelay = 600 * time.Millisecond
	const backoffDelay = 300 * time.Millisecond
	s.AddCleanup(servstate.FakeOkayWait(okayDelay))

	s.newServiceManager(c)
	w := s.newFakeCheckWaiters()
	markerPath := filepath.Join(s.dir, "marker")
	// The first instance exits immediately (during the okay delay), the
	// restarted instance stays up.
	command := fmt.Sprintf(`/bin/sh -c "if [ ! -f %s ]; then touch %s; exit 3; fi; sleep 10"`, markerPath, markerPath)
	s.planAddLayer(c, fmt.Sprintf(`
services:
    latch1:
        override: replace
        command: %s
        on-failure: restart
        backoff-delay: %s
        on-check-success:
            chk1: latch
checks:
    chk1:
        override: replace
        startup: disabled
        exec:
            command: "true"
`, command, backoffDelay))
	s.planChanged(c)

	start := time.Now()
	chg := s.startServicesNoWait(c, [][]string{{"latch1"}})
	waitChangeReady(c, s.runner, chg, "Start test")
	s.st.Lock()
	c.Check(chg.Status(), Equals, state.ErrorStatus)
	c.Check(chg.Err(), ErrorMatches, `(?s).*exited quickly with code 3, will restart.*`)
	s.st.Unlock()

	// The first instance exited during its okay delay, before latching,
	// so no waiter was started for the first bring-up. Any waiter
	// received below belongs to the second bring-up.
	w.assertNoMoreWaits(c)

	// The second bring-up's latch must start only after its own okay
	// delay, which can't elapse before backoffDelay+okayDelay. If the
	// first bring-up's timer were applied, the latch would start at
	// around okayDelay.
	waiters := w.next(c, 1)
	elapsed := time.Since(start)
	c.Check(elapsed >= backoffDelay+okayDelay, Equals, true,
		Commentf("latch started %s after start, before the second okay delay elapsed", elapsed))
	c.Check(s.manager.BackoffNum("latch1"), Equals, 1)

	waiters[0].result <- nil
	s.waitRunningCmd(c, "latch1", 0)
	w.assertNoMoreWaits(c)
}
