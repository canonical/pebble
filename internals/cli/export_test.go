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

package cli

import (
	"context"
	"fmt"
	"runtime/trace"

	"github.com/canonical/go-flags"

	"github.com/canonical/pebble/client"
)

func RunMain(ctx context.Context) error {
	region := trace.StartRegion(ctx, "RunMain")
	defer region.End()
	return Run(ctx, RunOptionsForTest())
}

func RunOptionsForTest() *RunOptions {
	o := &RunOptions{
		ClientConfig: newClientConfig(),
	}
	return withDefaultRunOptions(o)
}

var clientConfigBaseURL string

func FakeClientConfigBaseURL(baseURL string) (restore func()) {
	clientConfigBaseURL = baseURL
	return func() {
		clientConfigBaseURL = ""
	}
}

func newClientConfig() *client.Config {
	config := client.Config{BaseURL: clientConfigBaseURL}
	return &config
}

func Client() *client.Client {
	cli, err := client.New(newClientConfig())
	if err != nil {
		panic("cannot create client:" + err.Error())
	}
	return cli
}

var (
	CanUnicode      = canUnicode
	ColorTable      = colorTable
	MonoColorTable  = mono
	ColorColorTable = color
	NoEscColorTable = noesc

	MaybePresentWarnings = maybePresentWarnings

	MaybeCopyPebbleDir = maybeCopyPebbleDir

	SetupTLSOptions = setupTLSOptions

	WithDefaultRunOptions = withDefaultRunOptions
)

func FakeIsStdoutTTY(t bool) (restore func()) {
	oldIsStdoutTTY := isStdoutTTY
	isStdoutTTY = t
	return func() {
		isStdoutTTY = oldIsStdoutTTY
	}
}

func FakeIsStdinTTY(t bool) (restore func()) {
	oldIsStdinTTY := isStdinTTY
	isStdinTTY = t
	return func() {
		isStdinTTY = oldIsStdinTTY
	}
}

func PebbleMain(ctx context.Context) (exitCode int) {
	region := trace.StartRegion(ctx, "PebbleMain")
	defer region.End()
	oldOsExit := osExit
	osExit = func(code int) {
		panic(&exitStatus{code})
	}
	defer func() {
		osExit = oldOsExit
		if v := recover(); v != nil {
			if e, ok := v.(*exitStatus); ok {
				exitCode = e.code
			} else {
				panic(v)
			}
		}
	}()
	if err := RunMain(ctx); err != nil {
		fmt.Fprintf(Stderr, "error: %v\n", err)
		osExit(1)
	}
	return
}

func ParserForTest() *flags.Parser {
	runOpts := RunOptionsForTest()

	return Parser(&ParserOptions{
		Client:     Client(),
		SocketPath: runOpts.ClientConfig.Socket,
		PebbleDir:  runOpts.PebbleDir,
	})
}
