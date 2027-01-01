package integration_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	adapter "github.com/fanlv/manus-acp"
)

type object = map[string]any

// Exercise the SDK's JSON-RPC dispatch and notification order, including
// request cancellation. The Manus endpoint is the only test double.
type peer struct {
	t       *testing.T
	enc     *json.Encoder
	dec     *json.Decoder
	seq     int
	id      string
	cwd     string
	confirm func(object) object
	net.Conn
}

func connect(t *testing.T, cfg adapter.Config) *peer {
	t.Helper()
	a, err := adapter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	wire, client := net.Pipe()
	agent, err := acp.NewAgentSideConnectionWithOptions(a, wire, wire, acp.ConnectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); agent.Close() })
	p := &peer{t: t, enc: json.NewEncoder(client), dec: json.NewDecoder(client), Conn: client, cwd: cfg.StateDir}
	res, _ := p.call("initialize", object{"protocolVersion": 1, "clientInfo": object{"name": "test-client", "version": "0.1.0"}})
	if res["protocolVersion"] != float64(1) || !strings.Contains(asJSON(res), `"resume":{}`) {
		t.Fatalf("initialize: %v", res)
	}
	return p
}

func asJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func (p *peer) send(method string, params object) {
	p.t.Helper()
	p.SetDeadline(time.Now().Add(6 * time.Second))
	req := object{"jsonrpc": "2.0", "method": method, "params": params}
	if method != "session/cancel" {
		p.seq++
		req["id"] = p.seq
	}
	if err := p.enc.Encode(req); err != nil {
		p.t.Fatal(err)
	}
}

func (p *peer) read() (object, string) {
	p.t.Helper()
	var updates []string
	for {
		var res object
		if err := p.dec.Decode(&res); err != nil {
			p.t.Fatalf("read request %d: %v, updates %v", p.seq, err, updates)
		}
		if res["method"] == "_manus/confirm" && p.confirm != nil {
			card := res["params"].(object)
			if card["sessionId"] != p.id {
				p.t.Fatalf("wrong session for confirmation: %v", card)
			}
			reply := object{"jsonrpc": "2.0", "id": res["id"], "result": p.confirm(card)}
			if err := p.enc.Encode(reply); err != nil {
				p.t.Fatal(err)
			}
			continue
		}
		if res["method"] == "session/update" {
			params := res["params"].(object)
			if params["sessionId"] != p.id {
				p.t.Fatalf("wrong session: %v", params)
			}
			updates = append(updates, asJSON(params["update"]))
			continue
		}
		if res["id"] != float64(p.seq) {
			p.t.Fatalf("unexpected RPC: %v", res)
		}
		return res, strings.Join(updates, "\n")
	}
}

func (p *peer) call(method string, params object) (object, string) {
	p.t.Helper()
	p.send(method, params)
	res, out := p.read()
	if res["error"] != nil {
		p.t.Fatalf("%s: %v", method, res)
	}
	return res["result"].(object), out
}

func (p *peer) start() {
	p.t.Helper()
	res, _ := p.call("session/new", object{"cwd": p.cwd, "mcpServers": []any{}})
	p.id = res["sessionId"].(string)
	if !strings.Contains(asJSON(res), `"category":"model"`) {
		p.t.Fatalf("no model option: %v", res)
	}
}

func (p *peer) prompt(text string) object {
	return object{"sessionId": p.id, "prompt": []object{{"type": "text", "text": text}}}
}

func (p *peer) turn(text string) string {
	p.t.Helper()
	res, out := p.call("session/prompt", p.prompt(text))
	if res["stopReason"] != "end_turn" {
		p.t.Fatalf("stop: %v", res)
	}
	return out
}

func mock(t *testing.T, handler func(*http.Request) string) adapter.Config {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-manus-api-key") != "test-only-key" {
			t.Error("missing API key")
		}
		if !strings.HasPrefix(r.URL.Path, "/v2/") {
			t.Errorf("bad path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, handler(r))
	}))
	t.Cleanup(server.Close)
	return adapter.Config{StateDir: t.TempDir(), APIKey: "test-only-key", BaseURL: server.URL, PollInterval: 10 * time.Millisecond}
}

func unexpected(t *testing.T, r *http.Request) string {
	t.Helper()
	t.Errorf("unexpected %s %s", r.Method, r.URL)
	return `{"ok":false,"error":{"code":"unexpected"}}`
}
