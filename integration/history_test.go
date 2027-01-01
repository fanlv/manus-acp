package integration_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLoadHistoryKeepsActiveFollowup(t *testing.T) {
	const oldStop = `{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}`
	const late = `{"id":"late","type":"tool_used","tool_used":{"tool":"suggestion","status":"success"}}`
	const staleStop = `{"id":"stale-stop","type":"status_update","status_update":{"agent_status":"stopped"}}`
	var sends atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"active-follow-up"}`
		case "/v2/task.sendMessage":
			sends.Add(1)
			return `{"ok":true,"status":"delivered"}`
		case "/v2/task.listMessages":
			if sends.Load() == 0 {
				return `{"ok":true,"messages":[` + oldStop + `]}`
			}
			switch r.URL.Query().Get("start_event_id") {
			case "s1":
				return `{"ok":false,"error":{"code":"temporary","message":"poll interrupted"}}`
			case "":
				return `{"ok":true,"messages":[` + oldStop + "," + late + `]}`
			case "late":
				return `{"ok":true,"messages":[` + late + "," + staleStop + `]}`
			case "stale-stop":
				return `{"ok":true,"messages":[` + staleStop + `,
					{"id":"u2","type":"user_message","user_message":{"content":"follow-up"}},
					{"id":"a2","type":"assistant_message","assistant_message":{"content":"second answer"}},
					{"id":"s2","type":"status_update","status_update":{"agent_status":"stopped"}}
				]}`
			}
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.turn("first")
	p.send("session/prompt", p.prompt("follow-up"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "/manus sync") {
		t.Fatalf("expected an interrupted active turn: %v", res)
	}
	p.Close()
	reopened := connect(t, cfg)
	reopened.id = p.id
	reopened.call("session/load", object{"cwd": p.cwd, "sessionId": p.id, "mcpServers": []any{}})
	reopened.send("session/prompt", reopened.prompt("third"))
	if res, _ := reopened.read(); !strings.Contains(asJSON(res["error"]), "/manus sync") || sends.Load() != 1 {
		t.Fatalf("expected to keep tracking the active turn: %v (sent %d)", res, sends.Load())
	}
	if out := reopened.turn("/manus sync"); strings.Count(out, "second answer") != 1 || sends.Load() != 1 {
		t.Fatalf("sync did not recover the existing turn: %s (sent %d)", out, sends.Load())
	}
}

func TestLoadHistoryChecksBackgroundWork(t *testing.T) {
	const stopped = `{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}`
	var history, details atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"background"}`
		case "/v2/task.listMessages":
			if r.URL.Query().Get("start_event_id") == "s1" {
				return `{"ok":true,"messages":[` + stopped + `,
					{"id":"result","type":"assistant_message","assistant_message":{"content":"background result"}},
					{"id":"s2","type":"status_update","status_update":{"agent_status":"stopped"}}
				]}`
			}
			if history.Add(1) == 1 {
				return `{"ok":false,"error":{"code":"temporary","message":"poll interrupted"}}`
			}
			return `{"ok":true,"messages":[{"id":"a","type":"assistant_message","assistant_message":{"content":"main result"}},` + stopped + `]}`
		case "/v2/task.detail":
			return fmt.Sprintf(`{"ok":true,"task":{"status":"stopped","has_running_background_jobs":%t}}`, details.Add(1) == 1)
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.send("session/prompt", p.prompt("first"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "/manus sync") {
		t.Fatalf("expected an interrupted active turn: %v", res)
	}
	p.Close()
	reopened := connect(t, cfg)
	reopened.id = p.id
	_, out := reopened.call("session/load", object{"cwd": p.cwd, "sessionId": p.id, "mcpServers": []any{}})
	if !strings.Contains(out, "main result") || details.Load() != 1 {
		t.Fatalf("history replay did not check the stopped task: %s", out)
	}
	reopened.send("session/prompt", reopened.prompt("second"))
	if res, _ := reopened.read(); !strings.Contains(asJSON(res["error"]), "/manus sync") {
		t.Fatalf("expected to keep tracking background work: %v", res)
	}
	if out := reopened.turn("/manus sync"); !strings.Contains(out, "background result") || strings.Contains(out, "main result") {
		t.Fatalf("sync did not recover background work: %s", out)
	}
}
