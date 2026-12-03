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

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"runtime/trace"
	"strings"
	"time"
)

type ServiceOptions struct {
	Names []string
}

// AutoStart starts the services marked as "startup: enabled". opts.Names must
// be empty for this call.
func (client *Client) AutoStart(ctx context.Context, opts *ServiceOptions) (changeID string, err error) {
	ctx, traceTask := trace.NewTask(ctx, "Client.AutoStart")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.AutoStart")
	defer region.End()
	changeID, err = client.doMultiServiceAction(ctx, "autostart", opts.Names)
	return changeID, err
}

// Start starts the services named in opts.Names in dependency order.
func (client *Client) Start(ctx context.Context, opts *ServiceOptions) (changeID string, err error) {
	ctx, traceTask := trace.NewTask(ctx, "Client.Start")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.Start")
	defer region.End()
	changeID, err = client.doMultiServiceAction(ctx, "start", opts.Names)
	return changeID, err
}

// Stop stops the services named in opts.Names in dependency order.
func (client *Client) Stop(ctx context.Context, opts *ServiceOptions) (changeID string, err error) {
	ctx, traceTask := trace.NewTask(ctx, "Client.Stop")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.Stop")
	defer region.End()
	changeID, err = client.doMultiServiceAction(ctx, "stop", opts.Names)
	return changeID, err
}

// Restart stops and then starts the services named in opts.Names in
// dependency order.
func (client *Client) Restart(ctx context.Context, opts *ServiceOptions) (changeID string, err error) {
	ctx, traceTask := trace.NewTask(ctx, "Client.Restart")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.Restart")
	defer region.End()
	changeID, err = client.doMultiServiceAction(ctx, "restart", opts.Names)
	return changeID, err
}

// Replan stops and (re)starts the services whose configuration has changed
// since they were started. opts.Names must be empty for this call.
func (client *Client) Replan(ctx context.Context, opts *ServiceOptions) (changeID string, err error) {
	ctx, traceTask := trace.NewTask(ctx, "Client.Replan")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.Replan")
	defer region.End()
	changeID, err = client.doMultiServiceAction(ctx, "replan", opts.Names)
	return changeID, err
}

type multiActionData struct {
	Action   string   `json:"action"`
	Services []string `json:"services"`
}

func (client *Client) doMultiServiceAction(ctx context.Context, actionName string, services []string) (changeID string, err error) {
	region := trace.StartRegion(ctx, "Client.doMultiServiceAction")
	defer region.End()
	action := multiActionData{
		Action:   actionName,
		Services: services,
	}
	data, err := json.Marshal(&action)
	if err != nil {
		return "", fmt.Errorf("cannot marshal multi-service action: %w", err)
	}

	resp, err := client.Requester(ctx).Do(ctx, &RequestOptions{
		Type:   AsyncRequest,
		Method: "POST",
		Path:   "/v1/services",
		Body:   bytes.NewBuffer(data),
	})
	if err != nil {
		return "", err
	}
	return resp.ChangeID, nil
}

type ServicesOptions struct {
	// Names is the list of service names to query for. If slice is nil or
	// empty, fetch information for all services.
	Names []string
}

// ServiceInfo holds status information for a single service.
type ServiceInfo struct {
	Name         string         `json:"name" yaml:"name"`
	Startup      ServiceStartup `json:"startup" yaml:"startup"`
	Current      ServiceStatus  `json:"current" yaml:"current"`
	CurrentSince time.Time      `json:"current-since,omitzero" yaml:"current-since,omitempty"`
	Outdated     bool           `json:"outdated,omitempty" yaml:"outdated,omitempty"`
}

// ServiceStartup defines the different startup modes for a service.
type ServiceStartup string

const (
	StartupEnabled  ServiceStartup = "enabled"
	StartupDisabled ServiceStartup = "disabled"
)

// ServiceStatus defines the current states for a service.
type ServiceStatus string

const (
	StatusActive   ServiceStatus = "active"
	StatusBackoff  ServiceStatus = "backoff"
	StatusError    ServiceStatus = "error"
	StatusInactive ServiceStatus = "inactive"
)

// Services fetches information about specific services (or all of them),
// ordered by service name.
func (client *Client) Services(ctx context.Context, opts *ServicesOptions) ([]*ServiceInfo, error) {
	ctx, traceTask := trace.NewTask(ctx, "Client.Services")
	defer traceTask.End()
	region := trace.StartRegion(ctx, "Client.Services")
	defer region.End()
	query := url.Values{
		"names": []string{strings.Join(opts.Names, ",")},
	}
	var services []*ServiceInfo
	resp, err := client.Requester(ctx).Do(ctx, &RequestOptions{
		Type:   SyncRequest,
		Method: "GET",
		Path:   "/v1/services",
		Query:  query,
	})
	if err != nil {
		return nil, err
	}
	err = resp.DecodeResult(&services)
	if err != nil {
		return nil, err
	}
	return services, nil
}
