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

package servstate

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/canonical/pebble/internals/logger"
	"github.com/canonical/pebble/internals/overlord/state"
	"github.com/canonical/pebble/internals/plan"
	"github.com/canonical/pebble/internals/schedule"
)

const (
	// serviceScheduleKind is the kind used for the long-lived change that
	// tracks a service's scheduled starts. There is at most one such change
	// per service at any given time, and it persists for as long as the
	// service has a schedule configured: it's never recreated, only ever
	// added to (and trimmed).
	//
	// The change holds a sequence of "start" tasks (the same kind used for
	// manually-requested starts), one per occurrence of the schedule. All
	// but (at most) one of them are Ready (Done or Error), forming a bounded
	// history (see maxScheduleHistory); the remaining one is still pending
	// (DoStatus) with its At time set to the next occurrence, so the task
	// runner starts it automatically once that time arrives. If the schedule
	// has no next occurrence, the remaining task is dormant (WaitStatus)
	// until a plan change supplies a schedule with a next occurrence. Each
	// occurrence has its own lane so that a failed start doesn't abort the
	// task tracking the following occurrence.
	//
	// When a pending task's time arrives and it's processed (see
	// prepareScheduledStart, called from doStart), a new pending task
	// tracking the following occurrence is added to the same change before
	// the current one is allowed to finish, so the change never becomes
	// ready while the service still has a schedule. The only time the
	// change does become ready is when the service's schedule is removed
	// (see scheduleChanged), at which point it's marked Done.
	serviceScheduleKind = "service-schedule"

	// scheduleDetailsAttr is the task attribute holding scheduleDetails. It's
	// set on every task created to track a scheduled occurrence (see
	// newScheduledStartTask), and is what distinguishes those tasks from
	// ordinary "start" tasks created by other means (for example, a manual
	// start request).
	scheduleDetailsAttr = "service-schedule-details"

	// scheduleNoPruneAttr marks the schedule change as one that must never
	// be aborted while it's still tracking a service's schedule (it has no
	// natural "abandoned" state, since it's expected to stay unready
	// indefinitely).
	scheduleNoPruneAttr = "service-schedule-no-prune"

	// scheduleMissThreshold is how overdue a scheduled start has to be before
	// we call it out explicitly as "missed" in the task log.
	scheduleMissThreshold = 5 * time.Second

	// maxScheduleHistory is the maximum number of finished (Done or Error)
	// tasks kept as history in a service-schedule change. Once a new
	// occurrence is scheduled, the oldest finished task is removed if the
	// change already holds this many.
	maxScheduleHistory = 5
)

// scheduleDetails is persisted on every task tracking a scheduled occurrence,
// and records the schedule string, along with the time the service should be
// (or was) started for that occurrence, and the time the schedule last fired
// before it (zero if it hasn't fired yet).
type scheduleDetails struct {
	ServiceName string    `json:"service-name"`
	Schedule    string    `json:"schedule"`
	Next        time.Time `json:"next"`
	Last        time.Time `json:"last,omitzero"`
}

// nextScheduleTime parses the schedule, returning the next time that it fires
// given the last time it fired, according to the current time. It returns the
// zero time if the schedule never fires again.
//
// The result may be before the current time, when the current time is inside
// a span of the schedule which hasn't fired since last.
func nextScheduleTime(scheduleStr string, last time.Time) (time.Time, error) {
	sched, err := schedule.Parse(scheduleStr)
	if err != nil {
		return time.Time{}, err
	}
	next, err := sched.Next(last, timeNow())
	if errors.Is(err, schedule.ErrNoNext) {
		return time.Time{}, nil
	} else if err != nil {
		return time.Time{}, err
	}
	return next, nil
}

// nextScheduleTimeAfter is like nextScheduleTime, but guarantees that the
// result (if non-zero) is strictly after the current time.
//
// This matters because schedule.Next can return a time that isn't after now
// even when "last" is itself a past occurrence: when "last" is far enough in
// the past, a span (or split part of a span) that started after "last" but
// before now is still considered pending. Without this guard, that can
// result in a scheduled start's "next" time never actually advancing into
// the future, causing it to be treated as immediately due again and again.
//
// Re-deriving from the current time instead forces progress, since "now" is
// always considered part of whatever window contains it, so that window gets
// skipped in favour of a later one.
func nextScheduleTimeAfter(scheduleStr string, last time.Time) (time.Time, error) {
	next, err := nextScheduleTime(scheduleStr, last)
	if err != nil {
		return time.Time{}, err
	}
	now := timeNow()
	if !next.IsZero() && !next.After(now) {
		next, err = nextScheduleTime(scheduleStr, now)
		if err != nil {
			return time.Time{}, err
		}
	}
	return next, nil
}

// scheduleShouldRunNow decides whether a scheduled start that was missed should
// still be acted on now, or skipped in favour of waiting for the following
// occurrence.
//
// The decision is based on which of the two candidate times is closer to now.
// If the missed time is closer (or equidistant), we start the service now; if
// the following occurrence is closer, we wait for it instead.
func scheduleShouldRunNow(now, missed, following time.Time) bool {
	if following.IsZero() {
		return now.After(missed)
	}
	missedDelta := max(now.Sub(missed), 0)
	followingDelta := max(following.Sub(now), 0)
	return missedDelta <= followingDelta
}

// newScheduledStartTask creates (but doesn't add to any change) a "start"
// task tracking a service's scheduled occurrence at next, with last being the
// time the schedule last fired (zero if never). A zero next puts the task into
// WaitStatus, keeping the schedule dormant without making the task runnable.
// It's exactly like a task created by Start, except it also carries
// scheduleDetailsAttr, which is what identifies it (to prepareScheduledStart
// and scheduleChanged) as tracking a scheduled occurrence rather than a
// manually-requested start.
func newScheduledStartTask(st *state.State, name, scheduleStr string, next, last time.Time) *state.Task {
	task := st.NewTask("start", fmt.Sprintf("Start service %q", name))
	task.Set("service-request", &ServiceRequest{Name: name})
	task.Set(scheduleDetailsAttr, &scheduleDetails{
		ServiceName: name,
		Schedule:    scheduleStr,
		Next:        next,
		Last:        last,
	})
	if next.IsZero() {
		task.SetToWait(state.DoStatus)
	} else {
		task.At(next)
	}
	return task
}

// serviceScheduleChange creates the long-lived change used to track name's
// scheduled starts, with a single pending task tracking the occurrence at
// next, and returns the change ID.
// The caller must hold the state lock.
func serviceScheduleChange(st *state.State, name, scheduleStr string, next time.Time) string {
	task := newScheduledStartTask(st, name, scheduleStr, next, time.Time{})

	changeSummary := fmt.Sprintf("Schedule service %q", name)
	change := st.NewChange(serviceScheduleKind, changeSummary)
	change.Set(scheduleNoPruneAttr, true)
	change.AddTask(task)
	return change.ID()
}

// pendingScheduleTask returns the task in a service-schedule change that's
// still waiting for its scheduled time to arrive, or is dormant because the
// schedule has no next occurrence, or nil if there is currently none.
//
// The latter is normally only the case right after the service's schedule
// has been removed (see scheduleChanged); while a scheduled occurrence is
// being processed (see prepareScheduledStart), the task for the following
// occurrence is added before the current one finishes, so there's a brief
// window with two unready tasks in the change (the one being processed, and
// the newly-added pending one) rather than none.
func pendingScheduleTask(chg *state.Change) *state.Task {
	for _, t := range chg.Tasks() {
		status := t.Status()
		if (status == state.DoStatus || status == state.WaitStatus) && t.Has(scheduleDetailsAttr) {
			return t
		}
	}
	return nil
}

// scheduleHasPendingTask reports whether chg already has a task (other than
// exclude) tracking a following occurrence, i.e. one still waiting for its
// scheduled time (or dormant). A previous occurrence that's still Doing (for
// example, waiting out the okay delay after starting the service) doesn't
// count, as it has already queued exclude as its following occurrence.
func scheduleHasPendingTask(chg *state.Change, exclude *state.Task) bool {
	for _, t := range chg.Tasks() {
		if t.ID() == exclude.ID() {
			continue
		}
		status := t.Status()
		if (status == state.DoStatus || status == state.WaitStatus) && t.Has(scheduleDetailsAttr) {
			return true
		}
	}
	return false
}

// pruneScheduleHistory removes the oldest finished (Done or Error) tasks
// from a service-schedule change, keeping at most maxScheduleHistory of
// them. reserve accounts for additional tasks (not yet Ready) that are
// guaranteed to become finished imminently but aren't Ready yet at the
// time of this call -- the task currently being processed by
// prepareScheduledStart, still Doing at this point, is one such task.
// The caller must hold the state lock.
func pruneScheduleHistory(chg *state.Change, reserve int) {
	tasks := chg.Tasks()
	finished := make([]*state.Task, 0, len(tasks))
	for _, t := range tasks {
		if t.Status().Ready() {
			finished = append(finished, t)
		}
	}
	excess := len(finished) + reserve - maxScheduleHistory
	for i := range excess {
		chg.RemoveTask(finished[i])
	}
}

// prepareScheduledStart is called from doStart, while holding the state
// lock, for every "start" task. If task isn't tracking a scheduled
// occurrence (i.e. wasn't created by newScheduledStartTask), it's a no-op.
//
// Otherwise, it queues up a task to track the service's following scheduled
// occurrence in the same change (pruning old history in the process, and
// guarding against doing so twice if Pebble restarted partway through
// handling this occurrence), then decides whether the actual start should
// proceed now, logging the outcome either way. It returns skip=true if the
// caller should not go on to actually start the service (because its schedule
// was removed or superseded, the scheduled start was missed by too long, or
// the service is already running).
//
// If the start should proceed, the returned occurrence (non-nil only for a
// scheduled start) is the one this task has been checked against. The plan
// can still change after this returns, so the caller must check the occurrence
// again against the plan it takes the service's config from (see doStart).
func (m *ServiceManager) prepareScheduledStart(task *state.Task) (occurrence *scheduleDetails, skip bool, err error) {
	if !task.Has(scheduleDetailsAttr) {
		return nil, false, nil
	}
	var details scheduleDetails
	if err := task.Get(scheduleDetailsAttr, &details); err != nil {
		return nil, false, fmt.Errorf("cannot get service-schedule-details from task: %w", err)
	}

	// A plan update cannot reconcile a task that is already Doing, so check
	// the latest plan here before carrying its schedule forward. PlanChanged
	// publishes the plan before taking the state lock, so an update this
	// check misses will go on to reconcile the following occurrence queued
	// below; the occurrence being processed is checked again by doStart.
	currentPlan := m.getPlan()
	config, inPlan := currentPlan.Services[details.ServiceName]
	if !inPlan || config.Schedule == "" {
		reason := "its schedule was removed from the plan"
		if !inPlan {
			reason = "it was removed from the plan"
		}
		task.Logf("Service %q unscheduled: %s; no more scheduled starts.", details.ServiceName, reason)
		if chg := task.Change(); chg != nil {
			// A successor may already exist if Pebble restarted after queueing
			// it. Retire it here as PlanChanged will skip the ready change.
			if next := pendingScheduleTask(chg); next != nil {
				next.SetStatus(state.DoneStatus)
			}
			chg.SetStatus(state.DoneStatus)
		}
		return nil, true, nil
	}

	oldSchedule := details.Schedule
	scheduleChanged := config.Schedule != oldSchedule
	details.Schedule = config.Schedule

	now := timeNow()
	missed := details.Next
	following, err := nextScheduleTimeAfter(details.Schedule, missed)
	if err != nil {
		logger.Noticef("Cannot compute next scheduled start for service %q: %v", details.ServiceName, err)
		task.Errorf("Cannot compute next scheduled start for service %q: %v", details.ServiceName, err)
	}

	// The schedule fires for this occurrence unless it was missed by too
	// long, in which case it's skipped in favour of the following one. An
	// occurrence from a superseded schedule never fires.
	fire := !scheduleChanged && scheduleShouldRunNow(now, missed, following)
	last := details.Last
	if fire {
		last = now
	}

	// Queue up the following occurrence in the same change (pruning old
	// history if needed) before acting on the occurrence that's due now, so
	// the change never becomes ready while there's still a schedule to
	// track. The pending-task check guards against doing this twice for the
	// same occurrence, in case Pebble restarted between queuing the next
	// occurrence and finishing this task.
	if chg := task.Change(); chg != nil && !scheduleHasPendingTask(chg, task) {
		next := newScheduledStartTask(m.state, details.ServiceName, details.Schedule, following, last)
		// TaskRunner aborts the failed task's lane when a start fails. Keep
		// every occurrence in a separate lane so the following occurrence
		// survives and the long-lived schedule change remains pending.
		next.JoinLane(task.Lanes()[0] + 1)
		chg.AddTask(next)
		pruneScheduleHistory(chg, 1)
		m.state.EnsureBefore(0)
	}

	followingMsg := "not scheduled again"
	if !following.IsZero() {
		followingMsg = fmt.Sprintf("next scheduled start at %s", following.Format(time.RFC3339))
	}

	if scheduleChanged {
		task.Logf("Schedule for service %q changed from %q to %q; skipped scheduled start at %s; %s.",
			details.ServiceName, oldSchedule, details.Schedule, missed.Format(time.RFC3339), followingMsg)
		return nil, true, nil
	}

	if !fire {
		task.Logf("Skipped scheduled start at %s for service %q (missed by too long); %s.",
			missed.Format(time.RFC3339), details.ServiceName, followingMsg)
		return nil, true, nil
	}

	if now.Sub(missed) > scheduleMissThreshold {
		task.Logf("Missed scheduled start at %s for service %q; starting it now.",
			missed.Format(time.RFC3339), details.ServiceName)
	}
	if m.serviceIsActive(details.ServiceName) {
		task.Logf("Service %q is already running; %s.", details.ServiceName, followingMsg)
		return nil, true, nil
	}

	return &details, false, nil
}

// scheduledStartPrepared is called from doStart, with no locks held, after a
// scheduled occurrence has passed prepareScheduledStart and before the start
// is initiated. It can be faked during testing.
var scheduledStartPrepared = func() {}

// staleScheduledStart reports why a scheduled occurrence must not start under
// the given plan config for its service (nil if the service is not in the
// plan), or returns an empty string if the occurrence is still current.
func staleScheduledStart(config *plan.Service, occurrence *scheduleDetails) string {
	at := occurrence.Next.Format(time.RFC3339)
	switch {
	case config == nil:
		return fmt.Sprintf("Service %q unscheduled: it was removed from the plan; skipped scheduled start at %s.",
			occurrence.ServiceName, at)
	case config.Schedule == "":
		return fmt.Sprintf("Service %q unscheduled: its schedule was removed from the plan; skipped scheduled start at %s.",
			occurrence.ServiceName, at)
	case config.Schedule != occurrence.Schedule:
		return fmt.Sprintf("Schedule for service %q changed from %q to %q; skipped scheduled start at %s.",
			occurrence.ServiceName, occurrence.Schedule, config.Schedule, at)
	}
	return ""
}

// scheduleChanged is called from PlanChanged to create, update, or retire
// the per-service schedule changes/tasks to match the new plan.
func (m *ServiceManager) scheduleChanged(newPlan *plan.Plan) {
	m.state.Lock()
	defer m.state.Unlock()

	shouldEnsure := false
	existing := make(map[string]bool)

	for _, change := range m.state.Changes() {
		if change.Kind() != serviceScheduleKind || change.IsReady() {
			continue
		}
		task := pendingScheduleTask(change)
		if task == nil {
			// A scheduled start that is already Doing will be reconciled with
			// the latest plan by prepareScheduledStart. Still record it as
			// existing so the loop below doesn't create a duplicate change.
			for _, candidate := range change.Tasks() {
				if candidate.Status() != state.DoingStatus || !candidate.Has(scheduleDetailsAttr) {
					continue
				}
				var details scheduleDetails
				if err := candidate.Get(scheduleDetailsAttr, &details); err != nil {
					logger.Noticef("Cannot get %s change %s schedule details: %v", change.Kind(), change.ID(), err)
					candidate.Errorf("Cannot get %s change %s schedule details: %v", change.Kind(), change.ID(), err)
				} else {
					existing[details.ServiceName] = true
				}
				break
			}
			continue
		}
		var details scheduleDetails
		err := task.Get(scheduleDetailsAttr, &details)
		if err != nil {
			logger.Noticef("Cannot get %s change %s schedule details: %v", change.Kind(), change.ID(), err)
			task.Errorf("Cannot get %s change %s schedule details: %v", change.Kind(), change.ID(), err)
			continue
		}
		existing[details.ServiceName] = true

		config, inPlan := newPlan.Services[details.ServiceName]
		if !inPlan || config.Schedule == "" {
			// Service removed from the plan, or no longer has a schedule:
			// mark the pending task (and so the change) Done directly
			// (rather than via change.Abort(), which would go through the
			// Abort/Undo dance) since there's nothing to undo here.
			reason := "its schedule was removed from the plan"
			if !inPlan {
				reason = "it was removed from the plan"
			}
			task.Logf("Service %q unscheduled: %s; no more scheduled starts.", details.ServiceName, reason)
			task.SetStatus(state.DoneStatus)
			change.SetStatus(state.DoneStatus)
			shouldEnsure = true
			continue
		}

		if config.Schedule == details.Schedule {
			// Schedule hasn't changed.
			continue
		}

		// Schedule string changed: recompute the next scheduled start time, but
		// reuse the existing task rather than creating a new one.
		next, err := nextScheduleTimeAfter(config.Schedule, details.Next)
		if err != nil {
			logger.Noticef("Cannot parse schedule %q for service %q: %v", config.Schedule, details.ServiceName, err)
			continue
		}
		nextMsg := "no next scheduled start"
		if !next.IsZero() {
			nextMsg = fmt.Sprintf("next scheduled start at %s", next.Format(time.RFC3339))
		}
		task.Logf("Schedule for service %q changed from %q to %q; %s.",
			details.ServiceName, details.Schedule, config.Schedule, nextMsg)
		task.Set(scheduleDetailsAttr, &scheduleDetails{
			ServiceName: details.ServiceName,
			Schedule:    config.Schedule,
			Next:        next,
			Last:        details.Last,
		})
		if next.IsZero() {
			task.SetToWait(state.DoStatus)
		} else {
			task.SetStatus(state.DoStatus)
			task.At(next)
		}
		shouldEnsure = true
	}

	// Start tracking schedules for services that are newly configured with
	// one (and don't already have a change tracking them).
	names := make([]string, 0, len(newPlan.Services))
	for name := range newPlan.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		config := newPlan.Services[name]
		if existing[name] || config.Schedule == "" {
			continue
		}
		// Use "yesterday" as the reference point so that a schedule span
		// that's already open now is picked up immediately.
		next, err := nextScheduleTime(config.Schedule, timeNow().Add(-24*time.Hour))
		if err != nil {
			logger.Noticef("Cannot parse schedule %q for service %q: %v", config.Schedule, name, err)
			continue
		}
		serviceScheduleChange(m.state, name, config.Schedule, next)
		shouldEnsure = true
	}

	if shouldEnsure {
		m.state.EnsureBefore(0)
	}
}

// serviceIsActive reports whether the named service is currently started,
// starting, or otherwise considered "running" for scheduling purposes.
func (m *ServiceManager) serviceIsActive(name string) bool {
	m.servicesLock.Lock()
	defer m.servicesLock.Unlock()

	s := m.services[name]
	if s == nil {
		return false
	}
	switch s.state {
	case stateInitial, stateStarting, stateRunning:
		return true
	default:
		return false
	}
}

// scheduledStarts returns the schedule details of the task waiting on its
// scheduled time (or dormant with no next occurrence), for every service that
// currently has one. The details hold both the next time the schedule fires
// and the last time it fired.
//
// The caller must hold the state lock.
func (m *ServiceManager) scheduledStarts() map[string]scheduleDetails {
	scheduled := make(map[string]scheduleDetails)
	for _, change := range m.state.Changes() {
		if change.Kind() != serviceScheduleKind {
			continue
		}
		task := pendingScheduleTask(change)
		if task == nil {
			continue
		}
		var details scheduleDetails
		if err := task.Get(scheduleDetailsAttr, &details); err != nil {
			continue
		}
		scheduled[details.ServiceName] = details
	}
	return scheduled
}
