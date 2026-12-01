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

package logstate

import (
	"sync"

	"github.com/canonical/pebble/internals/logger"
	"github.com/canonical/pebble/internals/overlord/truststate"
	"github.com/canonical/pebble/internals/plan"
	"github.com/canonical/pebble/internals/servicelog"
)

type LogManager struct {
	mu        sync.Mutex
	gatherers map[string]*logGatherer
	buffers   map[string]*servicelog.RingBuffer
	plan      *plan.Plan
	trustMgr  *truststate.TrustManager

	newGatherer func(*plan.LogTarget, *truststate.TrustManager) (*logGatherer, error)
}

func NewLogManager(trustMgr *truststate.TrustManager) *LogManager {
	return &LogManager{
		gatherers:   map[string]*logGatherer{},
		buffers:     map[string]*servicelog.RingBuffer{},
		trustMgr:    trustMgr,
		newGatherer: newLogGatherer,
	}
}

// PlanChanged is called by the service manager when the plan changes.
// Based on the new plan, we will Stop old gatherers and start new ones.
func (m *LogManager) PlanChanged(pl *plan.Plan) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Create a map to hold gatherers for the new plan.
	// Old gatherers will be moved over or deleted.
	newGatherers := make(map[string]*logGatherer, len(pl.LogTargets))

	for _, target := range pl.LogTargets {
		gatherer := m.gatherers[target.Name]
		if gatherer != nil && m.plan != nil && clientConfigChanged(m.plan.LogTargets[target.Name], target) {
			// The log client is configured when the gatherer is created, so
			// the gatherer must be replaced to pick up the changes. The old
			// gatherer is left in m.gatherers so it's shut down below.
			gatherer = nil
		}
		if gatherer == nil {
			// Create new gatherer
			var err error
			gatherer, err = m.newGatherer(target, m.trustMgr)
			if err != nil {
				logger.Noticef("Internal error: cannot create gatherer for target %q: %v",
					target.Name, err)
				continue
			}
			newGatherers[target.Name] = gatherer
		} else {
			// Copy over existing gatherer
			newGatherers[target.Name] = gatherer
			delete(m.gatherers, target.Name)
		}

		// Update iterators for gatherer
		gatherer.PlanChanged(pl, m.buffers)
	}

	// Old gatherers for now-removed targets need to be shut down.
	for _, gatherer := range m.gatherers {
		go gatherer.Stop()
	}
	m.gatherers = newGatherers

	// Remove old buffers
	for svc := range m.buffers {
		if _, ok := pl.Services[svc]; !ok {
			// Service has been removed
			delete(m.buffers, svc)
		}
	}

	m.plan = pl
}

// clientConfigChanged reports whether the log target fields used to
// configure the log client differ between old and new.
func clientConfigChanged(old, new *plan.LogTarget) bool {
	if old == nil {
		return true
	}
	return old.Type != new.Type ||
		old.Location != new.Location ||
		old.TrustContext != new.TrustContext
}

// ServiceStarted notifies the log manager that the named service has started,
// and provides a reference to the service's log buffer.
func (m *LogManager) ServiceStarted(service *plan.Service, buffer *servicelog.RingBuffer) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.buffers[service.Name] == buffer {
		// Service restarted with same buffer. Don't need to update anything
		return
	}

	m.buffers[service.Name] = buffer
	for _, gatherer := range m.gatherers {
		target := m.plan.LogTargets[gatherer.targetName]
		if !service.LogsTo(target) {
			continue
		}
		gatherer.ServiceStarted(service, buffer)
	}
}

// Ensure implements overlord.StateManager.
func (m *LogManager) Ensure() error {
	return nil
}

// Stop implements overlord.StateStopper and stops all log forwarding.
func (m *LogManager) Stop() {
	var wg sync.WaitGroup
	m.mu.Lock()
	defer wg.Wait()
	defer m.mu.Unlock()
	for _, gatherer := range m.gatherers {
		wg.Go(gatherer.Stop)
	}
}
