package turn

import (
	"encoding/json"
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
