package main

import (
	"os"
	"path/filepath"
	"testing"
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
