package manusacp

import (
	"context"
	"strings"

	acp "github.com/caelis-labs/acp-go-sdk"
)

func validProfile(v string) bool {
	switch v {
	case "standard", "lite", "flex", "max", "max-medium", "max-high", "max-extra", "max-ultra":
		return true
	}
	return false
}

func selector(id, name, current string, items ...string) acp.SessionConfigOption {
	options := make(acp.SessionConfigSelectOptionsUngrouped, 0, len(items))
	for _, value := range items {
		options = append(options, acp.SessionConfigSelectOption{
			Value: acp.SessionConfigValueId(value), Name: strings.ToUpper(value[:1]) + value[1:],
		})
	}
	sel := acp.NewSessionConfigOptionSelect(acp.SessionConfigValueId(current), acp.SessionConfigSelectOptions{Ungrouped: &options})
	sel.Select.Id = acp.SessionConfigId(id)
	sel.Select.Name = name
	sel.Select.Category = acp.Ptr(acp.SessionConfigOptionCategory(id))
	return sel
}

func options(profile string) []acp.SessionConfigOption {
	model, level, _ := strings.Cut(profile, "-")
	opts := []acp.SessionConfigOption{selector("model", "Manus profile", model, "standard", "lite", "max", "flex")}
	if model == "max" {
		if level == "" {
			level = "extra"
		}
		opts = append(opts, selector("thought_level", "Thinking level", level, "medium", "high", "extra", "ultra"))
	}
	return opts
}

func (a *Agent) SetSessionConfigOption(ctx context.Context, req acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	var res acp.SetSessionConfigOptionResponse
	v := req.ValueId
	if v == nil {
		return res, acp.NewInvalidParams("expected a select option")
	}
	s, err := a.open(v.SessionId, false)
	if err != nil {
		return res, err
	}
	defer s.close()
	val := string(v.Value)
	switch v.ConfigId {
	case "execution_device":
		if err := a.selectDevice(ctx, s, val); err != nil {
			return res, err
		}
	case "model":
		if !validProfile(val) || strings.Contains(val, "-") {
			return res, acp.NewInvalidParams("unknown Manus model")
		}
		if val != "max" || !strings.HasPrefix(s.Profile, "max") {
			s.Profile = val
		}
	case "thought_level":
		if !strings.HasPrefix(s.Profile, "max") || !validProfile("max-"+val) {
			return res, acp.NewInvalidParams("expected a supported Max thinking level")
		}
		s.Profile = "max-" + val
	default:
		return res, acp.NewInvalidParams("unknown configId")
	}
	if err := s.save(); err != nil {
		return res, err
	}
	res.ConfigOptions = a.sessionOptions(ctx, s)
	err = notify(ctx, s.id, acp.SessionUpdate{ConfigOptionUpdate: &acp.SessionConfigOptionUpdate{
		SessionUpdate: "config_option_update", ConfigOptions: res.ConfigOptions,
	}})
	return res, err
}
