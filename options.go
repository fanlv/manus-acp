package manusacp

import (
	"context"
	"strings"

	"github.com/eino-contrib/acp"
	"github.com/fanlv/manus-acp/internal/session"
)

func selectOption(id acp.SessionConfigID, name string, category acp.SessionConfigOptionCategory, current string, items []acp.SessionConfigSelectOption) acp.SessionConfigOption {
	return acp.NewSessionConfigOptionSelect(acp.SessionConfigOptionSelect{
		ID: &id, Name: &name, Category: &category,
		SessionConfigSelect: acp.SessionConfigSelect{
			CurrentValue: acp.SessionConfigValueID(current),
			Options:      acp.NewSessionConfigSelectOptionsSessionConfigSelectOptionList(items),
		},
	})
}

func selector(id, name, current string, items ...string) acp.SessionConfigOption {
	options := make([]acp.SessionConfigSelectOption, 0, len(items))
	for _, value := range items {
		options = append(options, acp.SessionConfigSelectOption{
			Value: acp.SessionConfigValueID(value), Name: strings.ToUpper(value[:1]) + value[1:],
		})
	}
	return selectOption(acp.SessionConfigID(id), name, acp.SessionConfigOptionCategory(id), current, options)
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
	v := req.ValueID
	if v == nil || v.SessionID == nil || v.ConfigID == nil || v.Value == nil {
		return res, acp.ErrInvalidParams("expected a select option")
	}
	s, err := a.sessions.Open(*v.SessionID)
	if err != nil {
		return res, err
	}
	defer s.Close()
	val := string(*v.Value)
	switch *v.ConfigID {
	case "execution_device":
		if err := a.selectDevice(ctx, s, val); err != nil {
			return res, err
		}
	case "model":
		if !session.ValidProfile(val) || strings.Contains(val, "-") {
			return res, acp.ErrInvalidParams("unknown Manus model")
		}
		if val != "max" || !strings.HasPrefix(s.Profile, "max") {
			s.Profile = val
		}
	case "thought_level":
		if !strings.HasPrefix(s.Profile, "max") || !session.ValidProfile("max-"+val) {
			return res, acp.ErrInvalidParams("expected a supported Max thinking level")
		}
		s.Profile = "max-" + val
	default:
		return res, acp.ErrInvalidParams("unknown configId")
	}
	if err := s.Save(); err != nil {
		return res, err
	}
	res.ConfigOptions = a.sessionOptions(ctx, s)
	err = s.Notify(ctx, acp.NewSessionUpdateConfigOptionUpdate(acp.ConfigOptionUpdate{ConfigOptions: res.ConfigOptions}))
	return res, err
}
