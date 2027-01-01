package integration_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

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

func TestRecoverApprovalAfterPartialPage(t *testing.T) {
	const wait = `{"id":"wait","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"terminalExecute","waiting_for_event_id":"cmd"}}}`
	p := connect(t, mock(t, func(r *http.Request) string {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"partial-wait"}`
		case "/v2/task.listMessages":
			switch {
			case q.Get("cursor") == "page2":
				return `{"ok":false,"error":{"message":"interrupted"}}`
			case q.Get("start_event_id") == "cmd":
				return `{"ok":true,"messages":[{"id":"cmd","type":"tool_used","tool_used":{"tool":"terminal","params":{"command":"pwd"}}}]}`
			case q.Get("start_event_id") == "wait":
				return `{"ok":true,"messages":[` + wait + `]}`
			default:
				return `{"ok":true,"messages":[` + wait + `],"has_more":true,"next_cursor":"page2"}`
			}
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"waiting"}}`
		}
		return unexpected(t, r)
	}))
	p.start()
	p.send("session/prompt", p.prompt("run"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "interrupted") {
		t.Fatalf("expected interruption: %v", res)
	}
	if out := p.turn("/manus sync"); !strings.Contains(out, "pwd") || !strings.Contains(out, "/manus approve cmd") {
		t.Fatalf("lost pending review: %s", out)
	}
}
