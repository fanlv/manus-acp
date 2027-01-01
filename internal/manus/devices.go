package manus

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

type Device struct {
	ID      string `json:"device_id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Folders []struct {
		Path string `json:"path"`
	} `json:"folders,omitempty"`
}

func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	q := url.Values{"limit": {"100"}}
	devices := []Device{}
	seen := make(map[string]bool)
	for {
		var p struct {
			Data    []Device `json:"data"`
			HasMore bool     `json:"has_more"`
			Next    string   `json:"next_cursor"`
		}
		if err := c.get(ctx, "device.list", q, &p); err != nil {
			return nil, err
		}
		devices = append(devices, p.Data...)
		if !p.HasMore {
			return devices, nil
		}
		if p.Next == "" || seen[p.Next] {
			return nil, errors.New("device.list returned an invalid pagination cursor")
		}
		seen[p.Next] = true
		q.Set("cursor", p.Next)
	}
}

// Resolve never falls back to a different machine or an arbitrary desktop folder.
func (c *Client) Resolve(ctx context.Context, target Environment, cwd string) (*Environment, error) {
	if target.DeviceID == "" {
		return nil, nil
	}
	devices, err := c.Devices(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range devices {
		if d.ID != target.DeviceID {
			continue
		}
		if d.State != "online" {
			return nil, fmt.Errorf("expected Manus device %q to be online, got %s", d.Name, d.State)
		}
		switch d.Kind {
		case "cloud_computer":
			if target.Worktree {
				return nil, errors.New("worktree requires a Manus Desktop device")
			}
			return &target, nil
		case "desktop":
			if target.Directory == "" {
				target.Directory = cwd
			}
			for _, folder := range d.Folders {
				if folder.Path == target.Directory {
					return &target, nil
				}
			}
			return nil, fmt.Errorf("add the exact folder %q to Manus Desktop on %q, or specify an authorized --working-directory", target.Directory, d.Name)
		default:
			return nil, fmt.Errorf("unsupported Manus device kind %q", d.Kind)
		}
	}
	return nil, fmt.Errorf("device %q is absent from device.list", target.DeviceID)
}
