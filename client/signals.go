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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"runtime/trace"
)

type SendSignalOptions struct {
	Signal   string
	Services []string
}

// SendSignal sends a signal to each of the specified services.
func (client *Client) SendSignal(ctx context.Context, opts *SendSignalOptions) error {
	ctx, traceTask := trace.NewTask(ctx, "Client.SendSignal")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.SendSignal")
	defer region.End()
	var body bytes.Buffer
	payload := signalsPayload{
		Signal:   opts.Signal,
		Services: opts.Services,
	}
	err := json.NewEncoder(&body).Encode(&payload)
	if err != nil {
		return fmt.Errorf("cannot encode JSON payload: %w", err)
	}
	_, err = client.Requester(ctx).Do(ctx, &RequestOptions{
		Type:   SyncRequest,
		Method: "POST",
		Path:   "/v1/signals",
		Body:   &body,
	})
	return err
}

type signalsPayload struct {
	Signal   string   `json:"signal"`
	Services []string `json:"services"`
}
