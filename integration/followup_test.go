package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func followupState(t *testing.T, path string) object {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "second answer") {
		t.Fatal("session file contains the reply body")
	}
	var state object
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestFollowupWithoutStopEvent(t *testing.T) {
	const reply = `{"id":"a2","type":"assistant_message","assistant_message":{"content":"second answer"}}`
	for _, tc := range []struct {
		name        string
		interrupted bool
		legacy      bool
		noCredits   bool
	}{
		{name: "live"},
		{name: "no credits", noCredits: true},
		{name: "resume and sync", interrupted: true},
		{name: "resume old session", interrupted: true, legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sends, polls, details atomic.Int32
			cfg := mock(t, func(r *http.Request) string {
				switch r.URL.Path {
				case "/v2/task.create":
					return `{"ok":true,"task_id":"missing-stop"}`
				case "/v2/task.sendMessage":
					sends.Add(1)
					return `{"ok":true,"status":"delivered"}`
				case "/v2/task.listMessages":
					switch r.URL.Query().Get("start_event_id") {
					case "":
						return `{"ok":true,"messages":[{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
					case "s1":
						return `{"ok":true,"messages":[
							{"id":"u2","type":"user_message","user_message":{"content":"follow-up"}},
							{"id":"r2","type":"status_update","status_update":{"agent_status":"running"}},` + reply + `]}`
					case "a2":
						n := polls.Add(1)
						if tc.interrupted && n == 1 {
							return `{"ok":false,"error":{"message":"poll interrupted"}}`
						}
						if n > 30 {
							return fmt.Sprintf(`{"ok":false,"error":{"message":"no completion after 30 polls and %d detail lookups"}}`, details.Load())
						}
						if tc.interrupted && !tc.legacy {
							return `{"ok":true,"messages":[]}`
						}
						return `{"ok":true,"messages":[` + reply + `]}`
					}
				case "/v2/task.detail":
					credits := 2
					if sends.Load() != 0 {
						details.Add(1)
						credits = 5
					}
					if tc.noCredits {
						return `{"ok":true,"task":{"status":"stopped"}}`
					}
					return fmt.Sprintf(`{"ok":true,"task":{"status":"stopped","credit_usage":%d}}`, credits)
				}
				return unexpected(t, r)
			})
			p := connect(t, cfg)
			p.start()
			p.turn("first")
			path := filepath.Join(cfg.StateDir, p.id+".json")
			if tc.interrupted {
				p.send("session/prompt", p.prompt("follow-up"))
				res, first := p.read()
				if !strings.Contains(asJSON(res["error"]), "/manus sync") || strings.Count(first, "second answer") != 1 {
					t.Fatalf("expected interruption after answer: %v %s", res, first)
				}
				p.Close()
				state := followupState(t, path)
				if state["last_event"] != "a2" || state["pending_reply_at"] != float64(0) {
					t.Fatalf("missing reply marker or cursor: %v", state)
				}
				if tc.legacy {
					// Earlier versions saved the cursor but no reply timestamp.
					delete(state, "pending_reply_at")
					if err := os.WriteFile(path, []byte(asJSON(state)), 0600); err != nil {
						t.Fatal(err)
					}
				}
				other := connect(t, cfg)
				other.id = p.id
				other.call("session/resume", object{"cwd": p.cwd, "sessionId": p.id, "mcpServers": []any{}})
				out := other.turn("/manus sync")
				if strings.Contains(out, "second answer") || strings.Contains(out, "deltaCredits") || !strings.Contains(out, `"totalCredits":5`) {
					t.Fatalf("bad sync: %s", out)
				}
			} else {
				out := p.turn("follow-up")
				if strings.Count(out, "second answer") != 1 || (!tc.noCredits && !strings.Contains(out, `"deltaCredits":3`)) {
					t.Fatalf("bad follow-up: %s", out)
				}
			}
			if state := followupState(t, path); state["status"] != "stopped" || state["pending_reply_at"] != nil || state["awaiting_event"] != nil {
				t.Fatalf("session not ready for the next prompt: %v", state)
			}
			if details.Load() != 2 || sends.Load() != 1 {
				t.Fatalf("detail checks=%d, messages sent=%d", details.Load(), sends.Load())
			}
		})
	}
}

func TestFollowupProgressWithStaleStop(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    string
		quiet   int32
		updated int
	}{
		{name: "unmarked interim reply", quiet: 3},
		{name: "opening", kind: "opening", quiet: 6},
		{name: "progress", kind: "progress", quiet: 6},
		{name: "old timestamp", updated: 299, quiet: 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls atomic.Int32
			cfg := mock(t, func(r *http.Request) string {
				switch r.URL.Path {
				case "/v2/task.create":
					return `{"ok":true,"task_id":"progress"}`
				case "/v2/task.sendMessage":
					return `{"ok":true,"status":"delivered"}`
				case "/v2/task.listMessages":
					switch r.URL.Query().Get("start_event_id") {
					case "":
						return `{"ok":true,"messages":[{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
					case "s1":
						return fmt.Sprintf(`{"ok":true,"messages":[
							{"id":"u2","type":"user_message","user_message":{"content":"follow-up"}},
							{"id":"r2","type":"status_update","status_update":{"agent_status":"running"}},
							{"id":"progress","type":"assistant_message","timestamp":300123,"assistant_message":{"content":"working...","delivery_kind":%q}}]}`, tc.kind)
					case "progress":
						if polls.Add(1) <= tc.quiet {
							return `{"ok":true,"messages":[]}`
						}
						return `{"ok":true,"messages":[
							{"id":"a2","type":"assistant_message","assistant_message":{"content":"second answer"}},
							{"id":"s2","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
					}
				case "/v2/task.detail":
					if polls.Load() <= tc.quiet {
						return fmt.Sprintf(`{"ok":true,"task":{"status":"stopped","updated_at":%d,"credit_usage":2}}`, tc.updated)
					}
					return `{"ok":true,"task":{"status":"stopped","credit_usage":5}}`
				}
				return unexpected(t, r)
			})
			p := connect(t, cfg)
			p.start()
			p.turn("first")
			if out := p.turn("follow-up"); !strings.Contains(out, "second answer") || !strings.Contains(out, `"deltaCredits":3`) {
				t.Fatalf("progress mistaken for final answer: %s", out)
			}
		})
	}
}

func TestFollowupStaleDetailCanSync(t *testing.T) {
	var caughtUp atomic.Bool
	var sends, polls, details atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"lagging-detail"}`
		case "/v2/task.sendMessage":
			sends.Add(1)
			return `{"ok":true,"status":"delivered"}`
		case "/v2/task.listMessages":
			switch r.URL.Query().Get("start_event_id") {
			case "":
				return `{"ok":true,"messages":[{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			case "s1":
				return `{"ok":true,"messages":[
					{"id":"u2","type":"user_message","user_message":{"content":"follow-up"}},
					{"id":"a2","type":"assistant_message","timestamp":"1767225600123","assistant_message":{"content":"second answer","delivery_kind":"result"}}]}`
			case "a2":
				if polls.Add(1) > 30 {
					return `{"ok":false,"error":{"message":"too many polls"}}`
				}
				return `{"ok":true,"messages":[]}`
			}
		case "/v2/task.detail":
			if caughtUp.Load() {
				details.Add(1)
				return `{"ok":true,"task":{"status":"stopped","updated_at":"1767225599","last_activity_at":"1767225600","credit_usage":5}}`
			}
			return `{"ok":true,"task":{"status":"stopped","updated_at":"1767225599","credit_usage":2}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.turn("first")
	p.send("session/prompt", p.prompt("follow-up"))
	res, out := p.read()
	msg := asJSON(res["error"])
	if !strings.Contains(msg, "/manus sync") || !strings.Contains(msg, "task.detail") || strings.Count(out, "second answer") != 1 {
		t.Fatalf("expected a recoverable stale detail error: %v %s", res, out)
	}
	caughtUp.Store(true)
	if out := p.turn("/manus sync"); !strings.Contains(out, `"totalCredits":5`) || strings.Contains(out, "second answer") || details.Load() != 2 || sends.Load() != 1 {
		t.Fatalf("expected two fresh reads and no duplicate send or reply: %s, reads=%d, sends=%d", out, details.Load(), sends.Load())
	}
}
