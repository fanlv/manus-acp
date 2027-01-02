package turn

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fanlv/manus-acp/internal/manus"
)

func TestOutputContract(t *testing.T) {
	for _, raw := range []string{`{"outputs":["x","x"]}`, `{"outputs":[" "]}`, `{"outputs":[7]}`} {
		if _, err := parseOptions(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted invalid request %s", raw)
		}
	}
	opts, err := parseOptions(json.RawMessage(`{"outputs":["summary"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{}`, `{"summary":null}`, `{"summary":5}`, `{"summary":"ok","extra":"no"}`} {
		if err := opts.setResult(&manus.Extraction{Success: true, Value: json.RawMessage(raw)}); err == nil {
			t.Errorf("accepted invalid result %s", raw)
		}
	}
	if err := opts.setResult(&manus.Extraction{Success: false, Error: "failed"}); err == nil {
		t.Fatal("accepted failed extraction")
	}
	if err := opts.setResult(&manus.Extraction{Success: true, Value: json.RawMessage(`{"summary":""}`)}); err != nil {
		t.Fatal(err)
	}
}

func TestModelIDValidationAndResolution(t *testing.T) {
	tooLong := strings.Repeat("a", 129)
	for _, raw := range []string{`{"mainModelId":"bad\nid"}`, `{"subModelId":"` + tooLong + `"}`} {
		if _, err := parseOptions(json.RawMessage(raw)); err == nil {
			t.Errorf("accepted invalid model option %s", raw)
		}
	}
	opts, err := parseOptions(json.RawMessage(`{"mainModelId":"  claude-opus-4-6  ","subModelId":" gpt-5.4 "}`))
	if err != nil || opts.MainModelID != "claude-opus-4-6" || opts.SubModelID != "gpt-5.4" {
		t.Fatalf("unexpected parsed model options: %+v, %v", opts, err)
	}
	for _, tc := range []struct {
		name, req, def, prev string
		existing             bool
		wantSend, wantNext   string
	}{
		{name: "new default omitted", existing: false, wantSend: "", wantNext: ""},
		{name: "new auto omitted", req: "auto", existing: false, wantSend: "", wantNext: ""},
		{name: "new pinned", req: "opus-5-5", existing: false, wantSend: "opus-5-5", wantNext: "opus-5-5"},
		{name: "new fallback", def: "opus-5-5", existing: false, wantSend: "opus-5-5", wantNext: "opus-5-5"},
		{name: "followup stays unpinned", existing: true, wantSend: "", wantNext: ""},
		{name: "followup pins model", req: "gpt-6-1", existing: true, wantSend: "gpt-6-1", wantNext: "gpt-6-1"},
		{name: "followup clears pinned to auto", prev: "opus-5-5", existing: true, wantSend: "auto", wantNext: ""},
		{name: "followup explicit auto", req: "auto", existing: true, wantSend: "auto", wantNext: ""},
		{name: "followup switches pinned model", req: "gpt-6-1", prev: "opus-5-5", existing: true, wantSend: "gpt-6-1", wantNext: "gpt-6-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotSend, gotNext := resolveModel(tc.req, tc.def, tc.prev, tc.existing)
			if gotSend != tc.wantSend || gotNext != tc.wantNext {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotSend, gotNext, tc.wantSend, tc.wantNext)
			}
		})
	}
}
