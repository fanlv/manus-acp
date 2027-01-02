package integration_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRemoteCatalogPaginationAndResume(t *testing.T) {
	var requests []string
	cfg := mock(t, func(r *http.Request) string {
		if r.Method != "GET" {
			t.Fatalf("catalog/load wrote to Manus: %s", r.Method)
		}
		switch r.URL.Path {
		case "/v2/task.list":
			q := r.URL.Query()
			if q.Get("sort") != "last_activity" || q.Get("limit") != "100" {
				t.Error(q)
			}
			requests = append(requests, q.Get("is_archived")+":"+q.Get("cursor"))
			switch requests[len(requests)-1] {
			case "false:":
				return `{"ok":true,"data":[{"id":"web-task","title":"Web history","status":"stopped","agent_profile":"manus-1.6-max-high","updated_at":"1767225600"}],"has_more":true,"next_cursor":"page-two"}`
			case "false:page-two":
				return `{"ok":true,"data":[{"id":"desktop-task","title":"Desktop history","status":"stopped"}]}`
			case "true:":
				return `{"ok":true,"data":[{"id":"archived-task","title":"Archive","status":"stopped"}]}`
			}
		case "/v2/task.listMessages":
			if r.URL.Query().Get("task_id") != "web-task" {
				t.Error("wrong task")
			}
			return `{"ok":true,"messages":[{"id":"u","type":"user_message","user_message":{"content":"original"}},{"id":"a","type":"assistant_message","assistant_message":{"content":"history-replayed"}},{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	init, _ := p.call("initialize", object{"protocolVersion": 1})
	if !strings.Contains(asJSON(init), `"list":{}`) {
		t.Fatal(init)
	}
	first, _ := p.call("session/list", object{})
	rows := first["sessions"].([]any)
	if len(rows) != 1 {
		t.Fatal(first)
	}
	row := rows[0].(object)
	p.id, p.cwd = row["sessionId"].(string), row["cwd"].(string)
	if row["title"] != "Web history" || row["updatedAt"] != "2026-01-01T00:00:00Z" {
		t.Fatal(row)
	}
	second, _ := p.call("session/list", object{"cursor": first["nextCursor"]})
	third, _ := p.call("session/list", object{"cursor": second["nextCursor"]})
	if len(third["sessions"].([]any)) != 1 || third["nextCursor"] != nil || len(requests) != 3 {
		t.Fatal(third, requests)
	}
	_, replay := p.call("session/load", object{"sessionId": p.id, "cwd": p.cwd, "mcpServers": []any{}})
	if !strings.Contains(replay, "history-replayed") {
		t.Fatal(replay)
	}
	// A fresh adapter process finds the same ID and must not reset replay state.
	path := filepath.Join(cfg.StateDir, p.id+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p2 := connect(t, cfg)
	again, _ := p2.call("session/list", object{})
	if again["sessions"].([]any)[0].(object)["sessionId"] != p.id {
		t.Fatal(again)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("catalog changed live state", err)
	}
}

func TestImportedTaskContinuesOriginalTask(t *testing.T) {
	var sends, creates atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.list":
			return `{"ok":true,"data":[{"id":"original-desktop-task","status":"stopped","project_id":"original-project","agent_profile":"manus-1.6-max-high"}]}`
		case "/v2/task.create":
			creates.Add(1)
			return `{"ok":false,"error":{"message":"must continue the imported task"}}`
		case "/v2/task.sendMessage":
			sends.Add(1)
			checkBody(t, r, object{"task_id": "original-desktop-task", "agent_profile": "max-high",
				"message": object{"content": []object{{"type": "text", "text": "follow-up"}}}})
			return `{"ok":true,"status":"delivered"}`
		case "/v2/task.listMessages":
			if r.URL.Query().Get("task_id") != "original-desktop-task" {
				t.Error("changed task ID")
			}
			return `{"ok":true,"messages":[{"id":"u2","type":"user_message","user_message":{"content":"follow-up"}},{"id":"r2","type":"status_update","status_update":{"agent_status":"running"}},{"id":"a2","type":"assistant_message","assistant_message":{"content":"continued-original-task"}},{"id":"end2","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	listed, _ := p.call("session/list", object{"cwd": p.cwd})
	row := listed["sessions"].([]any)[0].(object)
	p.id = row["sessionId"].(string)
	p.call("session/resume", object{"sessionId": p.id, "cwd": p.cwd, "mcpServers": []any{}})
	if reply := p.turn("follow-up"); !strings.Contains(reply, "continued-original-task") {
		t.Fatal(reply)
	}
	if sends.Load() != 1 || creates.Load() != 0 {
		t.Fatalf("sends=%d creates=%d", sends.Load(), creates.Load())
	}
}

func TestCatalogHonorsConfiguredDirectory(t *testing.T) {
	cfg := mock(t, func(r *http.Request) string {
		if r.URL.Path == "/v2/task.list" {
			return `{"ok":true,"data":[{"id":"remote-task","status":"stopped"}]}`
		}
		return unexpected(t, r)
	})
	cfg.DeviceID = "pinned-device"
	cfg.WorkingDirectory = t.TempDir()
	p := connect(t, cfg)
	first, _ := p.call("session/list", object{"cwd": t.TempDir()})
	if len(first["sessions"].([]any)) != 0 {
		t.Fatal("ignored workspace filter", first)
	}
	all, _ := p.call("session/list", object{})
	row := all["sessions"].([]any)[0].(object)
	if row["cwd"] != cfg.WorkingDirectory {
		t.Fatal("assigned incorrect workspace", row)
	}
}

func TestCatalogRejectsInvalidCursorAndMissingPageCursor(t *testing.T) {
	p := connect(t, mock(t, func(r *http.Request) string {
		if r.URL.Path == "/v2/task.list" {
			return `{"ok":true,"data":[],"has_more":true}`
		}
		return unexpected(t, r)
	}))
	for _, params := range []object{{"cursor": "!"}, {}} {
		p.send("session/list", params)
		res, _ := p.read()
		if res["error"] == nil {
			t.Fatal(res)
		}
	}
}
