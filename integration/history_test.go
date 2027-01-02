package integration_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCopiedMessagesAcrossPollsResumeAndHistory(t *testing.T) {
	const (
		userID     = "UUUUUUUUUUUUUUUUUUUUUU"
		originalID = "AAAAAAAAAAAAAAAAAAAAAA"
		missingID  = "EEEEEEEEEEEEEEEEEEEEEE"
		copySuffix = "BBBBBBBBBBBBBBBBBBBBBB"
		copyID     = originalID + copySuffix + "-9"
		text       = "Checking the current state."
	)
	user := func(id string) object {
		return object{
			"id": id, "timestamp": 1000, "type": "user_message",
			"user_message": object{"content": "Check the release."},
		}
	}
	assistant := func(id, body, kind string, at int) object {
		return object{
			"id": id, "timestamp": at, "type": "assistant_message",
			"assistant_message": object{"content": body, "delivery_kind": kind},
		}
	}
	original := assistant(originalID, text, "progress", 1001)
	copy := assistant(copyID, text, "progress", 1001)
	anotherCopy := assistant(originalID+"CCCCCCCCCCCCCCCCCCCCCC-12", text, "progress", 1001)
	independent := assistant("DDDDDDDDDDDDDDDDDDDDDD", text, "progress", 1001)
	changed := assistant(originalID+copySuffix+"-13", "The check is complete.", "progress", 1001)
	unverified := assistant(missingID+copySuffix+"-14", "Additional progress.", "progress", 1002)
	answer := assistant("answer", "Here is the result.", "result", 2000)
	plan := object{"id": "plan", "type": "plan_update"}
	stopped := object{"id": "stopped", "type": "status_update", "status_update": object{"agent_status": "stopped"}}
	page := func(events ...object) string {
		return asJSON(object{"ok": true, "messages": events})
	}
	var initial, afterCopy, lookups atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"copied-messages"}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		case "/v2/task.listMessages":
			q := r.URL.Query()
			if q.Get("cursor") == "history" {
				return page(user(userID+copySuffix+"-6"), copy, anotherCopy, independent, changed, unverified, answer, stopped)
			}
			switch q.Get("start_event_id") {
			case "":
				events := []object{user(userID), original, plan}
				if initial.Add(1) == 1 {
					return page(events...)
				}
				return asJSON(object{"ok": true, "messages": events, "has_more": true, "next_cursor": "history"})
			case "plan":
				return page(plan, user(userID+copySuffix+"-6"), copy)
			case copyID:
				if afterCopy.Add(1) == 1 {
					return `{"ok":false,"error":{"code":"temporary","message":"poll interrupted"}}`
				}
				return page(copy, anotherCopy, independent, changed, unverified, answer, stopped)
			case originalID:
				if q.Get("limit") == "1" {
					lookups.Add(1)
					return page(original)
				}
			case missingID:
				if q.Get("limit") == "1" {
					return page()
				}
			}
		}
		return unexpected(t, r)
	})

	p := connect(t, cfg)
	p.start()
	p.send("session/prompt", p.prompt("Check the release."))
	if res, out := p.read(); !strings.Contains(asJSON(res["error"]), "poll interrupted") || strings.Count(out, text) != 1 {
		t.Fatalf("original message should be delivered once before interruption: %v %s", res, out)
	}
	p.Close()

	resumed := connect(t, cfg)
	resumed.id = p.id
	params := object{"cwd": p.cwd, "sessionId": p.id, "mcpServers": []any{}}
	resumed.call("session/resume", params)
	if out := resumed.turn("/manus sync"); strings.Count(out, text) != 1 ||
		!strings.Contains(out, "The check is complete.") || !strings.Contains(out, "Additional progress.") ||
		!strings.Contains(out, "Here is the result.") ||
		lookups.Load() != 1 {
		t.Fatalf("expected only the independent progress message and new output: %s (lookups %d)", out, lookups.Load())
	}
	_, history := resumed.call("session/load", params)
	if strings.Count(history, text) != 2 || strings.Count(history, "Check the release.") != 1 ||
		strings.Count(history, "The check is complete.") != 1 || strings.Count(history, "Additional progress.") != 1 ||
		strings.Count(history, "Here is the result.") != 1 ||
		lookups.Load() != 1 {
		t.Fatalf("history should include each original message once: %s (lookups %d)", history, lookups.Load())
	}
}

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
