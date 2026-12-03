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

package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"runtime/trace"
	"strconv"
	"time"
)

// This needs to be the size of daemon.logReaderSize once JSON-encoded, plus
// extra to handle the timestamp, service name, and JSON syntax. Encoding can
// make the message up to 6 times longer, as a single byte such as a control
// character or invalid UTF-8 is written as a 6-byte "\uXXXX" escape.
const (
	logReaderSize = 6*4*1024 + 1024
)

type LogsOptions struct {
	// WriteLog is called to write a single log to the output (required).
	WriteLog func(entry LogEntry) error

	// Services is the list of service names to fetch logs for (nil or empty
	// slice means all services).
	Services []string

	// N defines the number of log lines to return from the buffer. In follow
	// mode, the default is zero, in non-follow mode it's server-defined
	// (currently 30). Set to -1 to return the entire buffer.
	N int
}

// LogEntry is the struct passed to the WriteLog function.
type LogEntry struct {
	Time    time.Time `json:"time"`
	Service string    `json:"service"`
	Message string    `json:"message"`
}

// Logs fetches previously-written logs from the given services.
func (client *Client) Logs(ctx context.Context, opts *LogsOptions) error {
	ctx, traceTask := trace.NewTask(ctx, "Client.Logs")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.Logs")
	defer region.End()
	return client.logs(ctx, opts, false)
}

// FollowLogs requests logs from the given services and follows them until the
// context is cancelled.
func (client *Client) FollowLogs(ctx context.Context, opts *LogsOptions) error {
	ctx, traceTask := trace.NewTask(ctx, "Client.FollowLogs")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.FollowLogs")
	defer region.End()
	return client.logs(ctx, opts, true)
}

func (client *Client) logs(ctx context.Context, opts *LogsOptions, follow bool) error {
	region := trace.StartRegion(ctx, "Client.logs")
	defer region.End()
	if opts == nil {
		opts = &LogsOptions{}
	}
	query := url.Values{}
	for _, service := range opts.Services {
		query.Add("services", service)
	}
	if opts.N != 0 {
		query.Set("n", strconv.Itoa(opts.N))
	}
	if follow {
		query.Set("follow", "true")
	}
	resp, err := client.Requester(ctx).Do(ctx, &RequestOptions{
		Type:   RawRequest,
		Method: "GET",
		Path:   "/v1/logs",
		Query:  query,
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	reader := bufio.NewReaderSize(resp.Body, logReaderSize)
	for {
		err = decodeLog(reader, opts.WriteLog)
		if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
			break
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Decode next JSON log from reader and call writeLog on it. Return io.EOF if
// no more logs to read.
func decodeLog(reader *bufio.Reader, writeLog func(entry LogEntry) error) error {
	// Read log JSON and newline separator
	b, err := reader.ReadSlice('\n')
	if errors.Is(err, io.EOF) {
		if len(b) > 0 {
			return fmt.Errorf("cannot decode log: line not terminated by newline: %w", io.ErrUnexpectedEOF)
		}
		return io.EOF
	}
	if err != nil {
		return fmt.Errorf("cannot read log line: %w", err)
	}

	var entry LogEntry
	err = json.Unmarshal(b, &entry)
	if err != nil {
		return fmt.Errorf("cannot unmarshal log: %w", err)
	}

	err = writeLog(entry)
	if err != nil {
		return fmt.Errorf("cannot output log: %w", err)
	}
	return nil
}
