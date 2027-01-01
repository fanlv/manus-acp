package release

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func mockGitHub(t *testing.T, handle func(http.ResponseWriter, *http.Request) error) {
	t.Helper()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = transport(func(req *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		if err := handle(w, req); err != nil {
			return nil, err
		}
		resp := w.Result()
		resp.Request = req
		return resp, nil
	})
}

func TestLatest(t *testing.T) {
	for _, tc := range []struct {
		name, redirect, api, want string
	}{
		{"one request", releases + "/tag/v1.10.0", "", "1.10.0"},
		{"relative redirect", "/fanlv/manus-acp/releases/tag/v0.2.3", "", "0.2.3"},
		{"HEAD blocked", "", `{"tag_name":"v1.2.3"}`, "1.2.3"},
		{"foreign redirect", "https://example.com/releases/tag/v9.9.9", `{"tag_name":"v1.2.3"}`, "1.2.3"},
		{"invalid tag", releases + "/tag/v1.2", `{"tag_name":"v1.2.3/other"}`, ""},
		{"prerelease", releases + "/tag/v1.2.3-rc.1", `{"tag_name":"v1.2.3","prerelease":true}`, ""},
		{"draft", "", `{"tag_name":"v1.2.3","draft":true}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			mockGitHub(t, func(w http.ResponseWriter, r *http.Request) error {
				calls++
				switch {
				case calls == 1 && r.Method == "HEAD" && r.URL.String() == releases+"/latest":
					if tc.redirect == "" {
						w.WriteHeader(http.StatusMethodNotAllowed)
					} else {
						w.Header().Set("Location", tc.redirect)
						w.WriteHeader(http.StatusFound)
					}
				case calls == 2 && r.Method == "GET" && r.URL.String() == latestAPI && tc.api != "":
					fmt.Fprint(w, tc.api)
				default:
					t.Fatalf("unexpected request %s %s", r.Method, r.URL)
				}
				return nil
			})
			got, err := Latest(t.Context())
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("latest = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestUpgradeSkipsCurrentAndNewer(t *testing.T) {
	mockGitHub(t, func(http.ResponseWriter, *http.Request) error {
		t.Fatal("unnecessary asset download")
		return nil
	})
	for _, current := range []string{"0.2.9", "0.2.10", "0.10.0", "1.0.0"} {
		if updated, err := Upgrade(t.Context(), current, "0.2.9"); err != nil || updated {
			t.Errorf("upgrading %s returned %v, %v", current, updated, err)
		}
	}
}

func TestInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test executable uses /bin/sh")
	}
	const binary = "#!/bin/sh\n[ \"$1\" = --version ] && echo 'manus-acp 0.2.10'\n"
	for _, tc := range []struct {
		name, content, wantError string
	}{
		{"verified", binary, ""},
		{"corrupt", binary, "SHA-256 mismatch"},
		{"wrong version", strings.Replace(binary, "0.2.10", "0.2.9", 1), "version mismatch"},
		{"missing checksum", binary, "missing SHA-256"},
		{"asset network failure", binary, "release-assets.githubusercontent.com: connection refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "manus-acp")
			if err := os.WriteFile(target, []byte("original"), 0755); err != nil {
				t.Fatal(err)
			}
			const base = releases + "/download/v0.2.10/"
			mockGitHub(t, func(w http.ResponseWriter, r *http.Request) error {
				switch r.URL.String() {
				case base + "sha256sums.txt":
					fmt.Fprintf(w, "%x  other\n", sha256.Sum256(nil))
					if tc.name != "missing checksum" {
						fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte(tc.content)), assetName())
					}
				case base + assetName():
					w.Header().Set("Location", "https://release-assets.githubusercontent.com/binary?sig=secret")
					w.WriteHeader(http.StatusFound)
				case "https://release-assets.githubusercontent.com/binary?sig=secret":
					if tc.name == "asset network failure" {
						return errors.New("connection refused")
					}
					fmt.Fprint(w, tc.content)
					if tc.name == "corrupt" {
						fmt.Fprintln(w, "corrupt")
					}
				default:
					t.Fatalf("unexpected URL %s", r.URL)
				}
				return nil
			})
			err := install(t.Context(), target, "0.2.10")
			want := binary
			if tc.wantError != "" {
				want = "original"
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || strings.Contains(err.Error(), "secret") {
					t.Fatalf("expected %q without signed URL, got %v", tc.wantError, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != want {
				t.Fatalf("unexpected installed file %q, %v", data, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
				t.Fatalf("unexpected staging files %v, %v", files, err)
			}
		})
	}
}
