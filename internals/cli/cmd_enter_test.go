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
	"os"
	"path/filepath"
	"strings"
	"text/template"

	. "gopkg.in/check.v1"

	"github.com/canonical/pebble/internals/cli"
)

func dumbDedent(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\t", "")
	s += "\n"
	return s
}

func writeTemplate(filename string, templateString string, templateData any) {
	os.MkdirAll(filepath.Dir(filename), 0755)

	t, err := template.New(filename).Parse(templateString)
	if err != nil {
		panic(err)
	}

	f, err := os.Create(filename)
	if err != nil {
		panic(err)
	}
	defer func() { f.Close() }()

	err = t.Execute(f, templateData)
	if err != nil {
		panic(err)
	}
}

func writeMessageServices(s *PebbleSuite) {
	serviceTemplate := dumbDedent(`
		#!/bin/sh
		echo "writing message $1"
		echo $1 >$PEBBLE/$2
		sleep 999
	`)
	servicePath := filepath.Join(s.pebbleDir, "write-message")

	writeTemplate(servicePath, serviceTemplate, nil)
	os.Chmod(servicePath, 0755)

	layerTemplate := dumbDedent(`
		summary: message services
		services:
		  write-message-01:
		    override: replace
		    command: {{.pebbleDir}}/write-message foo msg1
		    startup: enabled
		  write-message-02:
		    override: merge
		    command: {{.pebbleDir}}/write-message bar msg2
		    startup: disabled
	`)
	layerTemplateData := map[string]string{"pebbleDir": s.pebbleDir}
	layerPath := filepath.Join(s.pebbleDir, "layers", "001-messages.yaml")

	writeTemplate(layerPath, layerTemplate, layerTemplateData)
}

func (s *PebbleSuite) TestEnterHelpCommand(c *C) {
	ctx := context.Background()
	restore := fakeArgs("pebble", "enter", "help")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(s.Stderr(), Equals, "")
	c.Check(s.Stdout(), Matches, "(?s)Pebble lets you control services.*Commands can be classified as follows.*")
	c.Check(s.Stdout(), Not(Matches), "^(?s)Usage:\n  pebble enter \\[enter-OPTIONS\\] \\[<subcommand>\\.\\.\\.\\].*")
	c.Check(exitCode, Equals, 0)
}

func (s *PebbleSuite) TestEnterHelpOption(c *C) {
	ctx := context.Background()
	restore := fakeArgs("pebble", "enter", "--help")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(s.Stderr(), Equals, "")
	c.Check(s.Stdout(), Not(Matches), "(?s)Pebble lets you control services.*Commands can be classified as follows.*")
	c.Check(s.Stdout(), Matches, "^(?s)Usage:\n  pebble enter \\[enter-OPTIONS\\] \\[<subcommand>\\.\\.\\.\\].*")
	c.Check(exitCode, Equals, 0)
}

func (s *PebbleSuite) TestEnterUnknownCommand(c *C) {
	ctx := context.Background()
	restore := fakeArgs("pebble", "enter", "foo")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(s.Stderr(), Equals, "error: unknown command \"foo\", see 'pebble help'\n")
	c.Check(s.Stdout(), Equals, "")
	c.Check(exitCode, Equals, 1)
}

func (s *PebbleSuite) TestEnterServicesStatus(c *C) {
	ctx := context.Background()
	expectedOutput := dumbDedent(`
		Service           Startup   Current   Since  Notes
		write-message-01  enabled   inactive  -      -
		write-message-02  disabled  inactive  -      -
	`)

	writeMessageServices(s)

	restore := fakeArgs("pebble", "enter", "services")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(s.Stderr(), Equals, "")
	c.Check(s.Stdout(), Equals, expectedOutput)
	c.Check(exitCode, Equals, 0)
}

func (s *PebbleSuite) TestEnterServicesNoRun(c *C) {
	ctx := context.Background()
	restore := fakeArgs("pebble", "enter", "--run", "services")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(s.Stderr(), Equals, "error: enter: cannot provide --run before \"services\" subcommand\n")
	c.Check(s.Stdout(), Equals, "")
	c.Check(exitCode, Equals, 1)
}

func (s *PebbleSuite) TestEnterExecNoVerbose(c *C) {
	ctx := context.Background()
	restore := fakeArgs("pebble", "enter", "--verbose", "exec", "date")
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(s.Stderr(), Equals, "error: enter: cannot provide -v/--verbose before \"exec\" subcommand\n")
	c.Check(s.Stdout(), Equals, "")
	c.Check(exitCode, Equals, 1)
}

func (s *PebbleSuite) TestEnterExecListDir(c *C) {
	ctx := context.Background()
	files := []string{"foo", "bar", "baz"}
	for _, file := range files {
		path := filepath.Join(s.pebbleDir, file)
		if err := os.WriteFile(path, []byte{}, 0644); err != nil {
			panic(err)
		}
	}

	restore := fakeArgs("pebble", "enter", "exec", "ls", "--hide=identity", s.pebbleDir)
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(s.Stderr(), Equals, "")
	c.Check(s.Stdout(), Equals, "bar\nbaz\nfoo\n")
	c.Check(exitCode, Equals, 0)
}

func (s *PebbleSuite) TestEnterExecReadServiceOutputFile(c *C) {
	ctx := context.Background()
	writeMessageServices(s)

	script := `
		sleep 1
		cd $1
		cat msg1
		cat msg2
	`
	cmd := []string{"pebble", "enter", "--run", "exec", "--",
		"bash", "-c", script, "bash", s.pebbleDir}
	restore := fakeArgs(cmd...)
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	// stderr is written to stdout buffer because of "combine stderr" mode,
	// see cmd/pebble/cmd_exec.go:163
	c.Check(s.Stderr(), Equals, "")
	c.Check(s.Stdout(), Matches, "foo\ncat: msg2: No such file or directory.*\n")
	c.Check(exitCode, Equals, 1)
}

func (s *PebbleSuite) TestEnterExecCommandHelpOption(c *C) {
	ctx := context.Background()
	cmd := []string{"pebble", "enter", "exec", "--help"}
	restore := fakeArgs(cmd...)
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	// stderr is written to stdout buffer because of "combine stderr" mode,
	// see cmd/pebble/cmd_exec.go:163
	c.Check(s.Stderr(), Equals, "")
	stdout := s.Stdout()
	c.Check(stdout, Matches, "^(?s)Usage:\n  pebble exec \\[exec-OPTIONS\\] <command>\n.*")
	c.Check(stdout, Matches, "(?s).*\\bThe exec command runs a remote command and waits for it to finish\\..*")
	c.Check(exitCode, Equals, 0)
}

func (s *PebbleSuite) TestEnterHelpCommandHelpOption(c *C) {
	ctx := context.Background()
	cmd := []string{"pebble", "enter", "help", "--help"}
	restore := fakeArgs(cmd...)
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	// stderr is written to stdout buffer because of "combine stderr" mode,
	// see cmd/pebble/cmd_exec.go:163
	c.Check(s.Stderr(), Equals, "")
	stdout := s.Stdout()
	c.Check(stdout, Matches, "^(?s)Usage:\n  pebble help \\[help-OPTIONS\\] \\[<command>\\.\\.\\.\\]\n.*")
	c.Check(stdout, Matches, "(?s).*\\bThe help command displays information about commands\\..*")
	c.Check(exitCode, Equals, 0)
}

func (s *PebbleSuite) TestEnterHelpCommandExecArg(c *C) {
	ctx := context.Background()
	cmd := []string{"pebble", "enter", "help", "exec"}
	restore := fakeArgs(cmd...)
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	// stderr is written to stdout buffer because of "combine stderr" mode,
	// see cmd/pebble/cmd_exec.go:163
	c.Check(s.Stderr(), Equals, "")
	stdout := s.Stdout()
	c.Check(stdout, Matches, "^(?s)Usage:\n  pebble exec \\[exec-OPTIONS\\] <command>\n.*")
	c.Check(stdout, Matches, "(?s).*\\bThe exec command runs a remote command and waits for it to finish\\..*")
	c.Check(exitCode, Equals, 0)
}

func (s *PebbleSuite) TestEnterHelpCommandHelpArg(c *C) {
	ctx := context.Background()
	cmd := []string{"pebble", "enter", "help", "help"}
	restore := fakeArgs(cmd...)
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	// stderr is written to stdout buffer because of "combine stderr" mode,
	// see cmd/pebble/cmd_exec.go:163
	c.Check(s.Stderr(), Equals, "")
	stdout := s.Stdout()
	c.Check(stdout, Matches, "^(?s)Usage:\n  pebble help \\[help-OPTIONS\\] \\[<command>\\.\\.\\.\\]\n.*")
	c.Check(stdout, Matches, "(?s).*\\bThe help command displays information about commands\\..*")
	c.Check(exitCode, Equals, 0)
}

// TestEnterSubCommandWaits checks that the subcommand in enter
// starts **after** the default services have started.
func (s *PebbleSuite) TestEnterSubCommandWaits(c *C) {
	ctx := context.Background()
	// The service writes a sentinel value to a file on startup. The
	// subcommand cats that file: if enter correctly waited for the
	// service to start before running the subcommand, cat succeeds
	// and outputs the sentinel; otherwise the file does not yet exist
	// and cat fails.
	layerTemplate := dumbDedent(`
		services:
		  stat:
		    override: replace
		    command: /bin/sh -c 'echo started > $PEBBLE/enter-wait; sleep 5'
		    startup: enabled
	`)
	layerPath := filepath.Join(s.pebbleDir, "layers", "001-stat.yaml")
	writeTemplate(layerPath, layerTemplate, nil)

	cmd := []string{"pebble", "enter", "--run", "exec", "cat",
		filepath.Join(s.pebbleDir, "enter-wait")}
	restore := fakeArgs(cmd...)
	defer restore()

	exitCode := cli.PebbleMain(ctx)
	c.Check(exitCode, Equals, 0)
	// stderr is written to stdout buffer because of "combine stderr" mode,
	// see cmd/pebble/cmd_exec.go:163
	c.Check(s.Stderr(), Equals, "")
	c.Check(s.Stdout(), Equals, "started\n")
}
