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

package cli

import (
	"context"
	"fmt"
	"runtime/trace"
	"strconv"
	"strings"

	"github.com/canonical/go-flags"

	"github.com/canonical/pebble/client"
)

const cmdChecksSummary = "Query the status of configured health checks"
const cmdChecksDescription = `
The checks command lists status information about the configured health
checks, optionally filtered by level and check names provided as positional
arguments.
`

type cmdChecks struct {
	client *client.Client

	formatMixin
	//lint:ignore SA5008 "choice" tag is intentionally duplicated
	Level      string `long:"level" choice:"alive" choice:"ready"`
	Positional struct {
		Checks []string `positional-arg-name:"<check>"`
	} `positional-args:"yes"`
}

func init() {
	AddCommand(&CmdInfo{
		Name:        "checks",
		Summary:     cmdChecksSummary,
		Description: cmdChecksDescription,
		ArgsHelp: merge(map[string]string{
			"--level": "Check level to filter for",
		}, formatArgsHelp),
		New: func(opts *CmdOptions) flags.Commander {
			return &cmdChecks{client: opts.Client}
		},
	})
}

func (cmd *cmdChecks) Execute(args []string) error {
	ctx, traceTask := trace.NewTask(context.Background(), "cmdChecks.Execute")
	defer traceTask.End()
	if len(args) > 0 {
		return ErrExtraArgs
	}

	opts := client.ChecksOptions{
		Level: client.CheckLevel(cmd.Level),
		Names: cmd.Positional.Checks,
	}
	checks, err := cmd.client.Checks(ctx, &opts)
	if err != nil {
		return err
	}

	if cmd.Format == "text" {
		if len(checks) == 0 {
			if len(cmd.Positional.Checks) == 0 && cmd.Level == "" {
				fmt.Fprintln(Stderr, "Plan has no health checks.")
			} else {
				fmt.Fprintln(Stderr, "No matching health checks.")
			}
			return nil
		}
		return cmd.writeText(ctx, checks)
	}

	checkMap := make(map[string]*client.CheckInfo, len(checks))
	for _, check := range checks {
		checkMap[check.Name] = check
	}
	return cmd.formatNonText(checksMap{Checks: checkMap})
}

type checksMap struct {
	Checks map[string]*client.CheckInfo `json:"checks" yaml:"checks"`
}

func (cmd *cmdChecks) writeText(ctx context.Context, checks []*client.CheckInfo) error {
	region := trace.StartRegion(ctx, "cmdChecks.writeText")
	defer region.End()
	w := tabWriter()
	defer w.Flush()

	fmt.Fprintln(w, "Check\tLevel\tStartup\tStatus\tSuccesses\tFailures\tChange")

	for _, check := range checks {
		level := check.Level
		if level == client.UnsetLevel {
			level = "-"
		}
		failures := "-"
		if check.Status != client.CheckStatusInactive {
			failures = fmt.Sprintf("%d/%d", check.Failures, check.Threshold)
		}
		successes := "?"
		if check.Successes != nil {
			successes = "-"
			if check.Status != client.CheckStatusInactive {
				successes = strconv.Itoa(*check.Successes)
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			check.Name, level, check.Startup, check.Status, successes, failures,
			cmd.changeInfo(ctx, check))
	}
	return nil
}

func (cmd *cmdChecks) changeInfo(ctx context.Context, check *client.CheckInfo) string {
	region := trace.StartRegion(ctx, "cmdChecks.changeInfo")
	defer region.End()
	if check.ChangeID == "" {
		return "-"
	}
	// Only include last task log if check is failing.
	if check.Failures == 0 {
		return check.ChangeID
	}
	// Try current change first, fall back to previous change if no logs.
	logChangeID := check.ChangeID
	log, err := cmd.lastTaskLog(ctx, logChangeID)
	if err != nil {
		return fmt.Sprintf("%s (%v)", check.ChangeID, err)
	}
	if log == "" && check.PrevChangeID != "" {
		logChangeID = check.PrevChangeID
		log, err = cmd.lastTaskLog(ctx, logChangeID)
		if err != nil {
			return fmt.Sprintf("%s (%v)", check.ChangeID, err)
		}
	}
	if log == "" {
		return check.ChangeID
	}
	// Truncate to limited number of bytes with ellipsis and "for more" text.
	const maxError = 70
	if len(log) > maxError {
		forMore := fmt.Sprintf(`... run "pebble tasks %s" for more`, logChangeID)
		log = log[:maxError-len(forMore)] + forMore
	}
	return fmt.Sprintf("%s (%s)", check.ChangeID, log)
}

func (cmd *cmdChecks) lastTaskLog(ctx context.Context, changeID string) (string, error) {
	region := trace.StartRegion(ctx, "cmdChecks.lastTaskLog")
	defer region.End()
	change, err := cmd.client.Change(ctx, changeID)
	if err != nil {
		return "", err
	}
	if len(change.Tasks) < 1 {
		return "", nil
	}
	logs := change.Tasks[0].Log
	if len(logs) < 1 {
		return "", nil
	}
	// Strip initial "<timestamp> ERROR|INFO" text from log.
	lastLog := logs[len(logs)-1]
	fields := strings.SplitN(lastLog, " ", 3)
	if len(fields) > 2 {
		lastLog = fields[2]
	}
	lastLog = strings.ReplaceAll(lastLog, "\n", "\\n")
	return lastLog, nil
}
