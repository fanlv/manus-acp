package manusacp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

// Keep discovery bounded during model probes. Resolve rechecks the chosen
// device and Desktop folder against the live list immediately before creation.
type deviceCache struct {
	mu      sync.Mutex
	items   []manus.Device
	expires time.Time
}

func (a *Agent) onlineDevices(ctx context.Context) ([]manus.Device, error) {
	a.devices.mu.Lock()
	defer a.devices.mu.Unlock()
	if time.Now().Before(a.devices.expires) {
		return a.devices.items, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	devices, err := a.api.Devices(ctx)
	if err == nil {
		a.devices.items, a.devices.expires = devices, time.Now().Add(time.Minute)
	}
	return devices, err
}

func (s *session) device() manus.Environment {
	if s.Target.Device.DeviceID != "" {
		return s.Target.Device
	}
	return s.Selection
}

// One opaque value per device/folder pair. A config value from the client
// never serves as a path or as an unchecked device ID.
func deviceValue(env manus.Environment) string {
	if env.DeviceID == "" {
		return "sandbox"
	}
	if env.Directory == "" {
		return env.DeviceID
	}
	sum := sha256.Sum256([]byte(env.Directory))
	return fmt.Sprintf("%s-%x", env.DeviceID, sum[:10])
}

type deviceChoice struct {
	env  manus.Environment
	name string
}

func (a *Agent) deviceChoices(ctx context.Context) ([]deviceChoice, error) {
	choices := []deviceChoice{{name: "Manus Sandbox"}}
	devices, err := a.onlineDevices(ctx)
	if err != nil {
		return choices, err
	}
	for _, d := range devices {
		if d.State != "online" || d.ID == "" {
			continue
		}
		switch d.Kind {
		case "cloud_computer":
			choices = append(choices, deviceChoice{manus.Environment{DeviceID: d.ID}, "Cloud Computer · " + first(d.Name, d.ID)})
		case "desktop":
			for _, f := range d.Folders {
				if f.Path == "" {
					continue
				}
				choices = append(choices, deviceChoice{manus.Environment{DeviceID: d.ID, Directory: f.Path}, "Desktop · " + first(d.Name, d.ID) + " · " + f.Path})
			}
		}
	}
	return choices, nil
}

func (a *Agent) sessionOptions(ctx context.Context, s *session) []acp.SessionConfigOption {
	opts := options(s.Profile)
	if s.Target.Device.DeviceID != "" || !a.discoverDevices || !a.api.Authenticated() {
		return opts
	}
	// Missing device access must not break sandbox use or session recovery.
	choices, _ := a.deviceChoices(ctx)
	current := s.device()
	found := false
	var items acp.SessionConfigSelectOptionsUngrouped
	for _, choice := range choices {
		if choice.env == current {
			found = true
		}
		items = append(items, acp.SessionConfigSelectOption{
			Value: acp.SessionConfigValueId(deviceValue(choice.env)), Name: choice.name,
		})
	}
	if !found {
		items = append(items, acp.SessionConfigSelectOption{Value: acp.SessionConfigValueId(deviceValue(current)), Name: "Manus · " + current.DeviceID + " (unavailable)"})
	}
	sel := acp.NewSessionConfigOptionSelect(acp.SessionConfigValueId(deviceValue(current)), acp.SessionConfigSelectOptions{Ungrouped: &items})
	sel.Select.Id = "execution_device"
	sel.Select.Name = "Execution device"
	sel.Select.Category = acp.Ptr(acp.SessionConfigOptionCategoryMode)
	sel.Select.Description = acp.Ptr("Select before the first prompt. Start a new session to change devices.")
	return append(opts, sel)
}

func (a *Agent) selectDevice(ctx context.Context, s *session, value string) error {
	if !a.discoverDevices || s.Target.Device.DeviceID != "" || !a.api.Authenticated() {
		return acp.NewInvalidParams("device selection is disabled or pinned by --device-id")
	}
	if deviceValue(s.device()) == value {
		return nil
	}
	if s.TaskID != "" {
		return acp.NewInvalidParams("the Manus task is bound to its execution device, start a new session to change devices")
	}
	if value == "sandbox" {
		s.Selection = manus.Environment{}
		return nil
	}
	choices, err := a.deviceChoices(ctx)
	if err != nil {
		return err
	}
	for _, choice := range choices {
		if deviceValue(choice.env) == value {
			s.Selection = choice.env
			return nil
		}
	}
	return acp.NewInvalidParams("unknown or offline Manus execution device or folder")
}
