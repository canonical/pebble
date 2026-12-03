// Copyright (c) 2021 Canonical Ltd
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

package cmdstate

import (
	"context"
	"net/http"
	"runtime/trace"
	"sync"

	"gopkg.in/tomb.v2"

	"github.com/canonical/pebble/internals/overlord/state"
)

type CommandManager struct {
	executions     map[string]*execution
	executionsCond *sync.Cond
}

// NewManager creates a new CommandManager.
func NewManager(runner *state.TaskRunner) *CommandManager {
	manager := &CommandManager{
		executions:     make(map[string]*execution),
		executionsCond: sync.NewCond(&sync.Mutex{}),
	}
	runner.AddHandler("exec", manager.doExec, nil)

	// Delete the in-memory execSetup object when the exec is done.
	runner.AddCleanup("exec", func(ctx context.Context, task *state.Task, tomb *tomb.Tomb) error {
		region := trace.StartRegion(ctx, "exec"+" cleanup")
		defer region.End()
		st := task.State()
		st.Lock()
		defer st.Unlock()
		st.Cache(execSetupKey{task.ID()}, nil)
		return nil
	})

	return manager
}

type execSetupKey struct {
	taskID string
}

// Ensure is part of the overlord.StateManager interface.
func (m *CommandManager) Ensure(ctx context.Context) error {
	region := trace.StartRegion(ctx, "CommandManager.Ensure")
	defer region.End()
	return nil
}

// Connect upgrades the HTTP connection and connects to the given websocket.
func (m *CommandManager) Connect(r *http.Request, w http.ResponseWriter, task *state.Task, websocketID string) error {
	stopWait := make(chan struct{})
	defer func() {
		// So waitExecution wakes up if it's stuck in Wait().
		m.executionsCond.L.Lock()
		close(stopWait)
		m.executionsCond.Broadcast()
		m.executionsCond.L.Unlock()
	}()

	executionCh := make(chan *execution, 1)
	go func() {
		e := m.waitExecution(task.ID(), stopWait)
		if e != nil {
			// executionCh is buffered to avoid a goroutine leak when this is
			// blocked indefinitely.
			executionCh <- e
		}
	}()

	st := task.State()
	st.Lock()
	change := task.Change()
	st.Unlock()

	changeErr := func() error {
		st.Lock()
		defer st.Unlock()
		return change.Err()
	}

	// Prefer returning the change error if the change is already ready. The
	// execution and change channels may both be ready, and select chooses
	// between ready cases at random.
	select {
	case <-change.Ready():
		return changeErr()
	default:
	}

	// Wait till the execution object is ready or the request is cancelled.
	select {
	case e := <-executionCh:
		// The change may have become ready while waiting for the execution.
		// Check again before attempting the websocket upgrade.
		select {
		case <-change.Ready():
			return changeErr()
		default:
		}
		return e.connect(r, w, websocketID)
	case <-r.Context().Done():
		return r.Context().Err()
	// Change unexpectedly marked ready, probably due to the client not sending
	// websocket requests in time.
	case <-change.Ready():
		return changeErr()
	}
}

func (m *CommandManager) waitExecution(taskID string, stop <-chan struct{}) *execution {
	m.executionsCond.L.Lock()
	defer m.executionsCond.L.Unlock()

	for {
		select {
		case <-stop:
			return nil
		default:
		}

		e := m.executions[taskID]
		if e != nil {
			return e
		}
		m.executionsCond.Wait()
	}
}
