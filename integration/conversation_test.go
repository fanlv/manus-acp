package integration_test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConversation(t *testing.T) {
	const ask = `{"id":"w","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"messageAskUser"}}}`
	const question = `{"id":"q","type":"assistant_message","assistant_message":{"content":"Format?","question_expectation":{"options":["PDF","CSV"]}}}`
	const reply = `{"id":"reply","type":"user_message","user_message":{"content":"PDF"}}`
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
				return `{"ok":true,"messages":[` + ask + "," + reply + "," + end + "," + answer + `]}`
			}
			if !q.Has("start_event_id") && send.Load() == 1 {
				return `{"ok":true,"messages":[{"id":"u","type":"user_message","user_message":{"content":"first request"}},` + question + "," + ask + "," + reply + "," + end + "," + answer + `]}`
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
	for _, want := range []string{"Format?", "CSV", `"sessionUpdate":"plan"`, `"sessionUpdate":"tool_call"`, `"io.github.fanlv.manus-acp/toolName":"browser"`} {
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
	// Two prompts share a connection. Only the selected task may be stopped.
	polling := make(chan string, 2)
	finish := make(chan struct{})
	var created, stopped atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return fmt.Sprintf(`{"ok":true,"task_id":"task%d"}`, created.Add(1))
		case "/v2/task.listMessages":
			task := r.URL.Query().Get("task_id")
			polling <- task
			select {
			case <-r.Context().Done():
				return ""
			case <-finish:
				return `{"ok":true,"messages":[{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		case "/v2/task.stop":
			checkBody(t, r, object{"task_id": "task2"})
			stopped.Add(1)
			return `{"ok":true}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	begin := func(task string) {
		t.Helper()
		p.start()
		p.send("session/prompt", p.prompt("long task"))
		select {
		case id := <-polling:
			if id != task {
				t.Fatalf("polling %s, want %s", id, task)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("poll never started")
		}
	}
	begin("task1")
	first, requestID := p.id, p.seq
	begin("task2")
	p.send("session/cancel", object{"sessionId": p.id})
	res, _ := p.read()
	if !strings.Contains(asJSON(res), `"stopReason":"cancelled"`) || stopped.Load() != 1 {
		t.Fatalf("cancel: %v stops=%d", res, stopped.Load())
	}
	p.id = first
	close(finish)
	res, _ = p.readResponse(requestID)
	if !strings.Contains(asJSON(res), `"stopReason":"end_turn"`) || stopped.Load() != 1 {
		t.Fatalf("other session was cancelled: %v stops=%d", res, stopped.Load())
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

func TestFollowupWaitsForItsOwnStatus(t *testing.T) {
	const oldStop = `{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}`
	const lateStop = `{"id":"late","type":"status_update","status_update":{"agent_status":"stopped"}}`
	const user = `{"id":"u2","type":"user_message","user_message":{"content":"follow-up"}}`
	const running = `{"id":"r2","type":"status_update","status_update":{"agent_status":"running"}}`
	const finished = `{"id":"s2","type":"status_update","status_update":{"agent_status":"stopped"}}`
	var sent atomic.Bool
	var polls atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"follow-up"}`
		case "/v2/task.sendMessage":
			sent.Store(true)
			return `{"ok":true,"status":"delivered"}`
		case "/v2/task.listMessages":
			if !sent.Load() {
				return `{"ok":true,"messages":[` + oldStop + `]}`
			}
			switch polls.Add(1) {
			case 1, 2:
				return `{"ok":true,"messages":[` + oldStop + `]}`
			case 3:
				return `{"ok":true,"messages":[` + oldStop + "," + lateStop + `]}`
			case 4:
				return `{"ok":true,"messages":[` + lateStop + "," + user + "," + running + `]}`
			case 5, 6:
				return `{"ok":true,"messages":[` + running + `]}`
			case 7:
				return `{"ok":true,"messages":[` + running + `,
					{"id":"a2","type":"assistant_message","assistant_message":{"content":"second answer"}},` + finished + `]}`
			}
		case "/v2/task.detail":
			credits := 2
			if polls.Load() >= 7 {
				credits = 5
			}
			return fmt.Sprintf(`{"ok":true,"task":{"status":"stopped","credit_usage":%d}}`, credits)
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.turn("first")
	if out := p.turn("follow-up"); !strings.Contains(out, "second answer") || !strings.Contains(out, `"deltaCredits":3`) {
		t.Fatalf("follow-up ended early after %d polls: %s", polls.Load(), out)
	}
}
