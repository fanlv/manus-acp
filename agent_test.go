package manusacp_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	adapter "github.com/fanlv/manus-acp"
)

type object = map[string]any

// Exercise the SDK's JSON-RPC dispatch and notification order, including
// request cancellation. The Manus endpoint is the only test double.
type peer struct {
	t   *testing.T
	enc *json.Encoder
	dec *json.Decoder
	seq int
	id  string
	cwd string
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
	res, _ := p.call("initialize", object{"protocolVersion": 1, "clientInfo": object{"name": "sophia", "version": "0.1.0"}})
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

func TestConversation(t *testing.T) {
	const ask = `{"id":"w","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"messageAskUser"}}}`
	const question = `{"id":"q","type":"assistant_message","assistant_message":{"content":"Format?","question_expectation":{"options":["PDF","CSV"]}}}`
	const answer = `{"id":"a","type":"assistant_message","assistant_message":{"content":"[Report](/tmp/report.pdf)","attachments":[{"path":"/tmp/report.pdf","url":"https://example.org/report.pdf"}]}}`
	const end = `{"id":"e","type":"status_update","status_update":{"agent_status":"stopped"}}`
	var create, send, requests atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		requests.Add(1)
		q := r.URL.Query()
		switch r.Method + " " + r.URL.Path {
		case "POST /v2/task.create":
			create.Add(1)
			data, _ := io.ReadAll(r.Body)
			body := string(data)
			if strings.Contains(body, "execution_environment") || !strings.Contains(body, `"agent_profile":"max-high"`) || !strings.Contains(body, "first request") {
				t.Errorf("create: %s", body)
			}
			return `{"ok":true,"task_id":"task1"}`
		case "POST /v2/task.sendMessage":
			send.Add(1)
			data, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(data), `"task_id":"task1"`) || !strings.Contains(string(data), `"text":"PDF"`) {
				t.Errorf("follow-up: %s", data)
			}
			return `{"ok":true,"status":"delivered"}`
		case "GET /v2/task.listMessages":
			if q.Get("task_id") != "task1" || q.Get("order") != "asc" || q.Get("verbose") != "true" {
				t.Errorf("bad poll %v", q)
			}
			if q.Get("cursor") == "next" && !q.Has("start_event_id") {
				return `{"ok":true,"messages":[` + question + "," + ask + `]}`
			}
			if q.Get("start_event_id") == "w" {
				return `{"ok":true,"messages":[` + ask + "," + end + "," + answer + `]}`
			}
			if !q.Has("start_event_id") && send.Load() == 1 {
				return `{"ok":true,"messages":[{"id":"u","type":"user_message","user_message":{"content":"first request"}},` + question + "," + ask + "," + answer + "," + end + `]}`
			}
			if !q.Has("start_event_id") {
				return `{"ok":true,"messages":[{"id":"u","type":"user_message","user_message":{"content":"first request"}},{"id":"plan","type":"plan_update","plan_update":{"steps":[{"status":"doing","title":"Prepare"}]}},{"id":"t","type":"tool_used","tool_used":{"tool":"browser","status":"success","brief":"Search"}}],"has_more":true,"next_cursor":"next"}`
			}
		case "GET /v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped","has_running_background_jobs":false}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	for _, pair := range [][2]string{{"model", "max"}, {"thought_level", "high"}} {
		res, _ := p.call("session/set_config_option", object{"sessionId": p.id, "configId": pair[0], "value": pair[1]})
		if !strings.Contains(asJSON(res), `"currentValue":"`+pair[1]+`"`) {
			t.Fatalf("config: %v", res)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("probe contacted Manus")
	}
	out := p.turn("first request")
	for _, want := range []string{"Format?", "CSV", `"sessionUpdate":"plan"`, `"sessionUpdate":"tool_call"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s: %s", want, out)
		}
	}
	if strings.Contains(out, "first request") {
		t.Fatal("live prompt echoed")
	}
	p.Close()
	other := connect(t, cfg)
	other.id = p.id
	restore := object{"sessionId": p.id, "cwd": p.cwd, "mcpServers": []any{}}
	count := requests.Load()
	res, out := other.call("session/resume", restore)
	if out != "" || requests.Load() != count || !strings.Contains(asJSON(res), "high") {
		t.Fatalf("bad resume: %s %v", out, res)
	}
	out = other.turn("PDF")
	if strings.Contains(out, "Format?") || strings.Count(out, "https://example.org/report.pdf") != 1 {
		t.Fatalf("bad follow-up: %s", out)
	}
	if create.Load() != 1 || send.Load() != 1 {
		t.Fatalf("create %d send %d", create.Load(), send.Load())
	}
	_, out = other.call("session/load", restore)
	if !strings.Contains(out, "user_message_chunk") || !strings.Contains(out, "Report") {
		t.Errorf("missing history: %s", out)
	}
	data, err := os.ReadFile(filepath.Join(cfg.StateDir, p.id+".json"))
	if err != nil || strings.Contains(string(data), cfg.APIKey) || strings.Contains(string(data), "first request") {
		t.Fatalf("unsafe state or read failure: %v", err)
	}
}

func TestCancel(t *testing.T) {
	polling := make(chan struct{}, 1)
	var stopped atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"task2"}`
		case "/v2/task.listMessages":
			polling <- struct{}{}
			<-r.Context().Done()
			return ""
		case "/v2/task.stop":
			data, _ := io.ReadAll(r.Body)
			if string(data) != `{"task_id":"task2"}` {
				t.Errorf("stop: %s", data)
			}
			stopped.Add(1)
			return `{"ok":true}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.send("session/prompt", p.prompt("long task"))
	select {
	case <-polling:
	case <-time.After(3 * time.Second):
		t.Fatal("poll never started")
	}
	p.send("session/cancel", object{"sessionId": p.id})
	res, _ := p.read()
	if !strings.Contains(asJSON(res), `"stopReason":"cancelled"`) || stopped.Load() != 1 {
		t.Fatalf("cancel: %v stops=%d", res, stopped.Load())
	}
}

func TestExplicitConfirmation(t *testing.T) {
	var confirmed atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"task3"}`
		case "/v2/task.listMessages":
			switch r.URL.Query().Get("start_event_id") {
			case "target":
				return `{"ok":true,"messages":[{"id":"target","type":"tool_used","tool_used":{"tool":"terminal","params":{"command":"pwd","cwd":"/work"}}}]}`
			case "wait":
				return `{"ok":true,"messages":[{"id":"wait","type":"status_update","status_update":{"agent_status":"waiting"}},{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			default:
				return `{"ok":true,"messages":[{"id":"wait","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"terminalExecute","waiting_for_event_id":"target"}}}]}`
			}
		case "/v2/task.confirmAction":
			confirmed.Add(1)
			data, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(data), `"event_id":"target"`) || !strings.Contains(string(data), `"input":{"accept":true}`) {
				t.Errorf("confirm: %s", data)
			}
			return `{"ok":true,"confirmed":true}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	out := p.turn("test command")
	if !strings.Contains(out, "pwd") || !strings.Contains(out, "/manus approve target") || confirmed.Load() != 0 {
		t.Fatalf("terminal review: %s", out)
	}
	p.send("session/prompt", p.prompt("/manus approve wrong"))
	if res, _ := p.read(); res["error"] == nil || confirmed.Load() != 0 {
		t.Fatalf("accepted wrong event: %v", res)
	}
	p.turn("/manus approve target")
	if confirmed.Load() != 1 {
		t.Fatal("missing approval")
	}
	p.send("session/prompt", p.prompt("/manus approve target"))
	if res, _ := p.read(); res["error"] == nil || confirmed.Load() != 1 {
		t.Fatalf("repeated approval: %v", res)
	}
}

func TestSyncAfterConnectionErrorAndBackgroundWork(t *testing.T) {
	var created, polls, details atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			created.Add(1)
			return `{"ok":true,"task_id":"task4"}`
		case "/v2/task.listMessages":
			switch polls.Add(1) {
			case 1:
				return `{"ok":false,"request_id":"test-request","error":{"code":"unavailable","message":"temporary failure"}}`
			case 2:
				return `{"ok":true,"messages":[{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			case 3:
				if r.URL.Query().Get("start_event_id") != "s1" {
					t.Error("missing event anchor")
				}
				return `{"ok":true,"messages":[{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}},{"id":"final","type":"assistant_message","assistant_message":{"content":"background result"}},{"id":"s2","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
		case "/v2/task.detail":
			return fmt.Sprintf(`{"ok":true,"task":{"status":"stopped","has_running_background_jobs":%t}}`, details.Add(1) == 1)
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.send("session/prompt", p.prompt("run"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "test-request") {
		t.Fatalf("lost error details: %v", res)
	}
	p.Close()
	other := connect(t, cfg)
	other.id = p.id
	other.call("session/resume", object{"cwd": p.cwd, "sessionId": p.id, "mcpServers": []any{}})
	other.send("session/prompt", other.prompt("run"))
	if res, _ := other.read(); !strings.Contains(asJSON(res["error"]), "/manus sync") {
		t.Fatalf("missing recovery hint: %v", res)
	}
	out := other.turn("/manus sync")
	if created.Load() != 1 || details.Load() != 2 || strings.Count(out, "background result") != 1 {
		t.Fatalf("incorrect sync: %s", out)
	}
}

func TestDelayedSuggestionsAreNotToolCalls(t *testing.T) {
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"two-turns"}`
		case "/v2/task.sendMessage":
			return `{"ok":true,"status":"delivered"}`
		case "/v2/task.listMessages":
			if r.URL.Query().Get("start_event_id") == "" {
				return `{"ok":true,"messages":[{"id":"a","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
			return `{"ok":true,"messages":[
				{"id":"a","type":"status_update","status_update":{"agent_status":"stopped"}},
				{"id":"b","type":"tool_used","tool_used":{"tool":"suggestion","status":"success","brief":"suggestion"}},
				{"id":"c","type":"user_message","user_message":{"content":"next"}},
				{"id":"d","type":"tool_used","tool_used":{"tool":"browser","status":"success","brief":"Search"}},
				{"id":"e","type":"status_update","status_update":{"agent_status":"stopped"}},
				{"id":"f","type":"tool_used","tool_used":{"tool":"suggestion","status":"success","brief":"suggestion"}}
			]}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.turn("start")
	out := p.turn("next")
	if strings.Count(out, `"sessionUpdate":"tool_call"`) != 1 || !strings.Contains(out, "Search") || strings.Contains(out, "suggestion") {
		t.Fatalf("unexpected tool events: %s", out)
	}
}

func TestNoKeyProbe(t *testing.T) {
	p := connect(t, adapter.Config{StateDir: t.TempDir()})
	p.start()
	p.send("session/prompt", p.prompt("requires a key"))
	res, _ := p.read()
	if !strings.Contains(asJSON(res["error"]), "MANUS_API_KEY") {
		t.Fatalf("missing auth guidance: %v", res)
	}
}

func TestSyncAfterPartialPage(t *testing.T) {
	var polls atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"partial"}`
		case "/v2/task.listMessages":
			switch polls.Add(1) {
			case 1:
				return `{"ok":true,"messages":[{"id":"a","type":"assistant_message","assistant_message":{"content":"delivered"}}],"has_more":true,"next_cursor":"page2"}`
			case 2:
				return `{"ok":false,"error":{"code":"temporary","message":"retry later"}}`
			case 3:
				if r.URL.Query().Get("start_event_id") != "a" {
					t.Error("lost partial progress")
				}
				return `{"ok":true,"messages":[{"id":"a","type":"assistant_message","assistant_message":{"content":"delivered"}},{"id":"b","type":"assistant_message","assistant_message":{"content":"result"}},{"id":"s","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.send("session/prompt", p.prompt("run"))
	if res, out := p.read(); res["error"] == nil || !strings.Contains(out, "delivered") {
		t.Fatalf("missing page failure: %v %s", res, out)
	}
	if out := p.turn("/manus sync"); strings.Contains(out, "delivered") || !strings.Contains(out, "result") {
		t.Fatalf("bad recovery: %s", out)
	}
}

func TestUnknownActionAndTaskError(t *testing.T) {
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"task5"}`
		case "/v2/task.listMessages":
			if r.URL.Query().Get("start_event_id") == "hold" {
				return `{"ok":true,"messages":[{"id":"bad","type":"error_message","error_message":{"content":"execution failed"}},{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
			return `{"ok":true,"messages":[{"id":"hold","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"otherAction","waiting_for_event_id":"other"}}}]}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	if out := p.turn("review"); !strings.Contains(out, "manus.im/app/task5") || strings.Contains(out, "/manus approve") {
		t.Fatalf("unsafe fallback: %s", out)
	}
	p.send("session/prompt", p.prompt("/manus approve other"))
	if res, _ := p.read(); res["error"] == nil {
		t.Fatal("approved unknown action")
	}
	p.send("session/prompt", p.prompt("/manus sync"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "execution failed") {
		t.Fatalf("missing task failure: %v", res)
	}
}
