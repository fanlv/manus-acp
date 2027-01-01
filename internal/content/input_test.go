package content

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

func TestAttachments(t *testing.T) {
	var puts atomic.Int32
	upload := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-manus-api-key") != "" || r.Method != http.MethodPut {
			t.Error("unexpected credentials or method for upload")
		}
		data, _ := io.ReadAll(r.Body)
		if string(data) != "data" {
			t.Errorf("upload: %q", data)
		}
		puts.Add(1)
		w.WriteHeader(204)
	}))
	defer upload.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-manus-api-key") != "fake" {
			t.Error("missing key")
		}
		switch r.URL.Path {
		case "/v2/file.upload":
			fmt.Fprintf(w, `{"ok":true,"file":{"id":"abc"},"upload_url":%q}`, upload.URL+"/put")
		case "/v2/file.detail":
			if r.URL.Query().Get("file_id") != "abc" {
				t.Error("bad file ID")
			}
			fmt.Fprint(w, `{"ok":true,"file":{"id":"abc","status":"uploaded"}}`)
		default:
			t.Errorf("unexpected API request %s", r.URL)
		}
	}))
	defer api.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "sample file.txt")
	if err := os.WriteFile(file, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	var files Files
	client, err := manus.New(api.URL, "fake")
	if err != nil {
		t.Fatal(err)
	}
	resource := func(file string) acp.ContentBlock {
		return acp.ContentBlock{ResourceLink: &acp.ContentBlockResourceLink{Uri: (&url.URL{Scheme: "file", Path: filepath.ToSlash(file)}).String()}}
	}
	if _, err := files.Message(t.Context(), client, dir, []acp.ContentBlock{resource(file)}); err == nil {
		t.Fatal("access enabled by default")
	}
	files.AllowFileLinks = true
	if _, err := files.Message(t.Context(), client, dir, []acp.ContentBlock{resource(filepath.Join(dir, "..", "other"))}); err == nil {
		t.Fatal("allowed traversal")
	}
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if os.Symlink(outside, link) == nil {
		if _, err := files.Message(t.Context(), client, dir, []acp.ContentBlock{resource(link)}); err == nil {
			t.Fatal("allowed escaping symlink")
		}
	}
	var blocks []acp.ContentBlock
	if err := json.Unmarshal([]byte(`[
        {"type":"text","text":"See also file:///tmp/secret"},
        {"type":"image","data":"aW1hZ2U=","mimeType":"image/png"},
        {"type":"audio","data":"YXVkaW8=","mimeType":"audio/wav"},
        {"type":"resource","resource":{"text":"hello","uri":"file:///tmp/example.txt"}},
        {"type":"resource_link","name":"remote","uri":"https://example.org/test.csv"}
    ]`), &blocks); err != nil {
		t.Fatal(err)
	}
	msg, err := files.Message(t.Context(), client, dir, append(blocks, resource(file)))
	if err != nil {
		t.Fatal(err)
	}
	c := msg.Content
	if puts.Load() != 1 || len(c) != 6 || !strings.HasPrefix(c[1].FileData, "data:image/png;base64,") || c[2].Type != "voice" || c[3].Filename != "example.txt" || c[4].FileURL == "" || c[5].FileID != "abc" {
		t.Fatalf("wrong message: %+v", msg)
	}
}

func TestInlineValidation(t *testing.T) {
	// The first padded block lands exactly at a decoder read boundary.
	for _, data := range []string{"", "bad", "YQ==YQ==", strings.Repeat("YWFh", 4095) + "YQ==YQ=="} {
		if _, err := inline("file", "photo", data, "image/png"); err == nil {
			t.Errorf("accepted invalid base64 of length %d", len(data))
		}
	}
	if _, err := inline("file", "photo", "YQ==\r\n", "image/png"); err != nil {
		t.Fatal(err)
	}
	if _, err := inlineText("message.txt", strings.Repeat("x", inlineLimit+1), "text/plain"); err == nil {
		t.Fatal("accepted oversized text")
	}
	if part, err := inlineText("message.txt", "hello", "text/plain"); err != nil || part.FileData != "data:text/plain;base64,aGVsbG8=" {
		t.Fatalf("invalid text attachment: %+v (%v)", part, err)
	}
}
