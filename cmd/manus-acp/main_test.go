package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	manusacp "github.com/fanlv/manus-acp"
)

func TestReadKey(t *testing.T) {
	t.Setenv("MANUS_API_KEY", "from-environment")
	if key, err := readKey(""); err != nil || key != "from-environment" {
		t.Fatal("environment key not selected")
	}
	if _, err := readKey("relative"); err == nil {
		t.Fatal("relative path accepted")
	}
	path := filepath.Join(t.TempDir(), "key")
	for _, data := range []string{"", "two\nlines", "from-file\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		key, err := readKey(path)
		if data == "from-file\n" {
			if err != nil || key != "from-file" {
				t.Fatal("key file not selected")
			}
		} else if err == nil {
			t.Fatal("invalid file silently accepted")
		}
	}
}

func TestCommandOptions(t *testing.T) {
	t.Setenv("MANUS_API_KEY_FILE", "")
	t.Setenv("MANUS_AGENT_PROFILE", "lite")
	t.Setenv("MANUS_PROJECT_ID", "env")
	flags := func() *flag.FlagSet { return flag.NewFlagSet("manus-acp", flag.ContinueOnError) }
	var opts options
	if err := opts.parse(flags(), []string{"--project-id", "override", "--discover-devices=false"}); err != nil {
		t.Fatal(err)
	}
	if opts.config.ProjectID != "override" || opts.config.Profile != "lite" || opts.config.DiscoverDevices || opts.command != "" {
		t.Fatal("incorrect configuration precedence")
	}
	for _, args := range [][]string{{"unexpected"}, {"--usage", "--account"}, {"--limit", "5"}, {"--account", "--cursor", "old"}, {"--usage-history", "--limit", "101"}} {
		if err := run(t.Context(), flags(), args, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	t.Setenv("MANUS_API_KEY_FILE", "invalid")
	var out bytes.Buffer
	if err := run(t.Context(), flags(), []string{"--version"}, &out); err != nil || out.String() != "manus-acp "+manusacp.Version+"\n" {
		t.Fatalf("version requires credentials or incorrect version: %q, %v", out.String(), err)
	}
}

func TestReleaseCommands(t *testing.T) {
	t.Setenv("MANUS_API_KEY_FILE", "invalid")
	for _, name := range []string{"version", "latest-version", "upgrade"} {
		for _, arg := range []string{name, "--" + name} {
			var opts options
			if err := opts.parse(flag.NewFlagSet("manus-acp", flag.ContinueOnError), []string{arg}); err != nil || opts.command != name {
				t.Errorf("%s selected %q, error %v", arg, opts.command, err)
			}
		}
	}
	t.Setenv("MANUS_API_KEY_FILE", "")
	for _, args := range [][]string{{"upgrade", "--version"}, {"--upgrade", "--account"}, {"--latest-version", "--limit", "2"}, {"--latest-version", "--upgrade"}} {
		var opts options
		if err := opts.parse(flag.NewFlagSet("manus-acp", flag.ContinueOnError), args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestReadOnlyCommands(t *testing.T) {
	t.Setenv("MANUS_API_KEY_FILE", "")
	t.Setenv("MANUS_API_KEY", "fake")
	const user = `"user_id":"test","name":"Test","email":"test@example.org","avatar_url":"https://example.org/avatar"`
	const wallet = `"total_credits":12,"free_credits":1,"periodic_credits":2,"addon_credits":3,"pro_monthly_credits":4,"event_credits":5,"refresh_credits":6,"max_refresh_credits":7,"next_refresh_time":"1767225600","refresh_interval":"daily","current_period_end":"1767312000"`
	const device = `[{"device_id":"mac","name":"Computer","kind":"desktop","state":"online","folders":[{"path":"/work"}]}]`
	const history = `{"data":[{"task_id":"task","title":"Example","credits":-3,"created_at":"1767225600","type":"cost","collaborate_infos":[{"user_id":"u","user_name":"User","credits":-3}]},{"credits":2,"created_at":1767225601,"type":"refund"}],"has_more":true,"next_cursor":"abc"}`
	for _, tc := range []struct {
		args                 []string
		path, response, want string
	}{
		{[]string{"--account"}, "user.me", `{"ok":true,` + user + `}`, `{` + user + `}`},
		{[]string{"--usage"}, "usage.availableCredits", `{"ok":true,"total_credits":0}`, `{"total_credits":0}`},
		{[]string{"--usage"}, "usage.availableCredits", `{"ok":true,` + wallet + `}`, `{` + wallet + `}`},
		{[]string{"--usage-history", "--limit", "5", "--cursor", "a+b"}, "usage.list?cursor=a%2Bb&limit=5",
			`{"ok":true,` + history[1:], strings.Replace(history, `"1767225600"`, "1767225600", 1)},
		{[]string{"--list-devices"}, "device.list?limit=100", `{"ok":true,"data":[]}`, `[]`},
		{[]string{"--list-devices"}, "device.list?limit=100", `{"ok":true,"data":` + device + `}`, device},
	} {
		t.Run(tc.args[0], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.RequestURI() != "/v2/"+tc.path || r.Header.Get("x-manus-api-key") != "fake" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				fmt.Fprint(w, tc.response)
			}))
			defer server.Close()
			t.Setenv("MANUS_API_BASE_URL", server.URL)
			var out, result bytes.Buffer
			if err := run(t.Context(), flag.NewFlagSet("manus-acp", flag.ContinueOnError), tc.args, &out); err != nil {
				t.Fatal(err)
			}
			if err := json.Compact(&result, out.Bytes()); err != nil || result.String() != tc.want {
				t.Fatalf("output %s, want %s (%v)", out.String(), tc.want, err)
			}
		})
	}
}
