package turn

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/fanlv/manus-acp/internal/session"
)

const TaskExtension = "io.github.fanlv.manus-acp/task"

type taskOptions struct {
	Interactive bool     `json:"interactive"`
	ProjectID   string   `json:"projectId"`
	Outputs     []string `json:"outputs"`
	schema      json.RawMessage
	value       json.RawMessage
}

func parseOptions(raw json.RawMessage) (taskOptions, error) {
	var opts taskOptions
	if len(raw) == 0 {
		return opts, nil
	}
	if err := json.Unmarshal(raw, &opts); err != nil {
		return opts, err
	}
	if len(opts.Outputs) == 0 {
		return opts, nil
	}
	// Build the schema while validating field names, before uploading any files.
	props := make(map[string]map[string]string, len(opts.Outputs))
	for _, key := range opts.Outputs {
		if strings.TrimSpace(key) == "" || props[key] != nil {
			return opts, errors.New("output names must be nonempty and unique")
		}
		props[key] = map[string]string{"type": "string"}
	}
	schema, err := json.Marshal(map[string]any{
		"type": "object", "properties": props, "required": opts.Outputs, "additionalProperties": false,
	})
	opts.schema = schema
	return opts, err
}

// During sync the cursor may already be past the result. Only its event ID
// was persisted, so fetch that one event without replaying any messages.
func (r *Runner) collectResult(ctx context.Context, s *session.Session, opts *taskOptions, result *manus.Extraction) error {
	if result == nil {
		event, err := r.API.Target(ctx, s.TaskID, s.OutputEvent)
		if err != nil {
			return err
		}
		result = event.Extraction
	}
	return opts.setResult(result)
}

func (o *taskOptions) setResult(result *manus.Extraction) error {
	if result == nil {
		return errors.New("missing Manus structured_output_result")
	}
	if !result.Success {
		return fmt.Errorf("failed to extract Manus structured output: %s", cmp.Or(result.Error, "extraction failed"))
	}
	var fields map[string]*string
	if err := json.Unmarshal(result.Value, &fields); err != nil {
		return fmt.Errorf("invalid Manus structured output: %w", err)
	}
	for _, name := range o.Outputs {
		if fields[name] == nil {
			return fmt.Errorf("missing string %q in Manus structured output", name)
		}
	}
	if len(fields) != len(o.Outputs) {
		return errors.New("unexpected Manus structured output fields")
	}
	o.value = result.Value
	return nil
}

// Manus reports cumulative task credits, not token counts or a cash price.
// The first known reading for an older session cannot be attributed to a turn.
func reportCost(ctx context.Context, s *session.Session, previous *int64) (map[string]json.RawMessage, error) {
	total := *s.Credits
	usage := struct {
		TaskID          string `json:"taskId"`
		Total           int64  `json:"totalCredits"`
		Delta           *int64 `json:"deltaCredits,omitempty"`
		TokensAvailable bool   `json:"tokensAvailable"`
	}{TaskID: s.TaskID, Total: total}
	if previous != nil {
		usage.Delta = acp.Ptr(total - *previous)
	}
	data, err := json.Marshal(usage)
	if err != nil {
		return nil, err
	}
	meta := map[string]json.RawMessage{"io.github.fanlv.manus-acp/usage": data}
	err = s.Notify(ctx, acp.SessionUpdate{UsageUpdate: &acp.SessionUsageUpdate{
		SessionUpdate: "usage_update", Meta: meta,
		Cost: &acp.Cost{Amount: float64(total), Currency: "credits"},
	}})
	return meta, err
}
