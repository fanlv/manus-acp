package manus

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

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
