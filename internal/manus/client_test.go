package manus

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTimestampFormats(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      timestamp
	}{
		{"quoted milliseconds", `"1767225600123"`, 1767225600123},
		{"numeric milliseconds", `1767225600123`, 1767225600123},
		{"quoted seconds", `"1767225600"`, 1767225600},
		{"numeric seconds", `1767225600`, 1767225600},
		{"null", `null`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got timestamp
			if err := json.Unmarshal([]byte(tc.raw), &got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
	for _, raw := range []string{`"bad"`, `1.5`, `"9223372036854775808"`} {
		var got timestamp
		if err := json.Unmarshal([]byte(raw), &got); err == nil {
			t.Errorf("accepted invalid timestamp %s", raw)
		}
	}
}

func TestSendDeliveryStatus(t *testing.T) {
	for _, tc := range []struct {
		status, want string
	}{
		{"delivered", ""},
		{"pending_owner_review", "do not resend"},
		{"", "/manus sync"},
		{"unknown", "/manus sync"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "POST" || r.URL.Path != "/v2/task.sendMessage" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				fmt.Fprintf(w, `{"ok":true,"status":%q}`, tc.status)
			}))
			defer server.Close()
			client, err := New(server.URL, "test")
			if err != nil {
				t.Fatal(err)
			}
			msg := Message{Content: []Part{{Type: "text", Text: "follow up"}}}
			err = client.Send(t.Context(), SendRequest{TaskID: "task", Profile: "lite", Message: msg})
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if calls.Load() != 1 {
				t.Fatalf("sent %d times", calls.Load())
			}
		})
	}
}

func TestUploadError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /v2/file.upload":
			fmt.Fprintf(w, `{"ok":true,"file":{"id":"f"},"upload_url":"http://%s/put"}`, r.Host)
		case "PUT /put":
			w.WriteHeader(http.StatusNoContent)
		case "GET /v2/file.detail?file_id=f":
			fmt.Fprint(w, `{"ok":true,"file":{"status":"error","error_message":"invalid file format"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
	}))
	defer server.Close()
	client, err := New(server.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	part, err := client.Upload(t.Context(), "probe.txt", strings.NewReader("abc"), 3)
	if err == nil || !strings.Contains(err.Error(), "invalid file format") || part.FileID != "" {
		t.Fatalf("failed upload returned %+v, %v", part, err)
	}
}

func TestResolve(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/device.list" {
			t.Errorf("unexpected request: %v", r.URL)
		}
		if r.URL.Query().Get("cursor") == "" {
			fmt.Fprint(w, `{"ok":true,"data":[{"kind":"desktop","device_id":"off","state":"offline"}],"has_more":true,"next_cursor":"p2"}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"data":[
        {"kind":"desktop","device_id":"mac","state":"online","folders":[{"path":"/repo"}]},
        {"kind":"cloud_computer","device_id":"cloud","state":"online"}
        ]}`)
	}))
	defer server.Close()
	api, err := New(server.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	desktop := Environment{DeviceID: "mac", Worktree: true}
	resolved, err := api.Resolve(t.Context(), desktop, "/repo")
	if err != nil || resolved.Directory != "/repo" || !resolved.Worktree {
		t.Fatalf("desktop: %v, %v", resolved, err)
	}
	cloud, err := api.Resolve(t.Context(), Environment{DeviceID: "cloud"}, "/repo")
	if err != nil || cloud.Directory != "" {
		t.Fatalf("cloud: %v, %v", cloud, err)
	}
	for _, input := range []Environment{desktop, {DeviceID: "off"}, {DeviceID: "missing"}, {DeviceID: "cloud", Worktree: true}} {
		if _, err := api.Resolve(t.Context(), input, "/repo/subdir"); err == nil {
			t.Fatalf("unexpected success: %+v", input)
		}
	}
}

func TestNoMutationRetryAndRedaction(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.WriteHeader(503)
		fmt.Fprint(w, `{"ok":false,"request_id":"rid","error":{"code":"unavailable","message":"failed test-secret"}}`)
	}))
	defer server.Close()
	api, err := New(server.URL, "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	_, err = api.Create(t.Context(), CreateRequest{})
	if err == nil || strings.Contains(err.Error(), "test-secret") || !strings.Contains(err.Error(), "rid") || !strings.Contains(err.Error(), "unavailable") || count.Load() != 1 {
		t.Fatalf("err=%v count=%d", err, count.Load())
	}
	if _, err := New("http://example.org", "key"); err == nil {
		t.Fatal("plain HTTP must be loopback")
	}
}

func TestReadBackoffCancellation(t *testing.T) {
	reached := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(429)
		fmt.Fprint(w, `{"ok":false,"error":{"code":"rate_limited"}}`)
		reached <- struct{}{}
	}))
	defer server.Close()
	api, err := New(server.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := api.Detail(ctx, "task"); done <- err }()
	select {
	case <-reached:
	case <-time.After(3 * time.Second):
		t.Fatal("no request")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("missing cancellation")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("backoff ignored cancellation")
	}
}

func TestPaginationLoop(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"messages":[],"has_more":true,"next_cursor":"repeat"}`)
	}))
	defer server.Close()
	api, err := New(server.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	err = api.Events(t.Context(), "task", "", func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Fatalf("loop: %v", err)
	}
}
