// Command manus-acp serves the Agent Client Protocol over standard I/O.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/acp-go-sdk/transport/stdio"
	manusacp "github.com/fanlv/manus-acp"
	"github.com/fanlv/manus-acp/internal/manus"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "manus-acp:", err)
		os.Exit(1)
	}
}

func run() error {
	var cfg manusacp.Config
	keyFile := flag.String("api-key-file", os.Getenv("MANUS_API_KEY_FILE"), "absolute path to a file containing the Manus API key")
	cfg.BaseURL = os.Getenv("MANUS_API_BASE_URL")
	flag.StringVar(&cfg.StateDir, "state-dir", os.Getenv("MANUS_ACP_STATE_DIR"), "absolute directory for session metadata (default ~/.manus-acp/sessions)")
	flag.StringVar(&cfg.Profile, "profile", os.Getenv("MANUS_AGENT_PROFILE"), "initial Manus profile (standard, lite, max, max-LEVEL, flex)")
	flag.StringVar(&cfg.ProjectID, "project-id", os.Getenv("MANUS_PROJECT_ID"), "optional Manus project ID")
	flag.BoolVar(&cfg.DiscoverDevices, "discover-devices", true, "list online execution devices in ACP configOptions (unless --device-id pins one)")
	flag.StringVar(&cfg.DeviceID, "device-id", os.Getenv("MANUS_DEVICE_ID"), "online device ID (default cloud sandbox)")
	flag.StringVar(&cfg.WorkingDirectory, "working-directory", os.Getenv("MANUS_WORKING_DIRECTORY"), "directory on the selected device (Desktop defaults to ACP cwd)")
	flag.BoolVar(&cfg.Worktree, "worktree", false, "create a Git worktree on the selected Manus Desktop device")
	flag.BoolVar(&cfg.AllowFileLinks, "allow-file-links", false, "upload explicit file:// resource links inside ACP cwd")
	flag.StringVar(&cfg.FileLinkRoot, "file-link-root", os.Getenv("MANUS_FILE_LINK_ROOT"), "only read explicit file:// links under this absolute attachment directory, overriding --allow-file-links")
	flag.DurationVar(&cfg.PollInterval, "poll-interval", 2*time.Second, "delay between message polls")
	devices := flag.Bool("list-devices", false, "print registered Manus devices as JSON and exit")
	account := flag.Bool("account", false, "print the authenticated Manus user as JSON and exit")
	usage := flag.Bool("usage", false, "print available Manus credits and refresh details as JSON and exit")
	history := flag.Bool("usage-history", false, "print a page of signed credit changes as JSON and exit")
	limit := flag.Int("limit", 20, "records per --usage-history page (1-100)")
	cursor := flag.String("cursor", "", "next_cursor from a previous --usage-history page")
	version := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected positional arguments, run manus-acp --help")
	}
	var commands int
	for _, enabled := range []bool{*version, *devices, *account, *usage, *history} {
		if enabled {
			commands++
		}
	}
	if commands > 1 {
		return errors.New("choose only one of --version, --list-devices, --account, --usage or --usage-history")
	}
	var pageFlags bool
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "limit" || f.Name == "cursor" {
			pageFlags = true
		}
	})
	if !*history && pageFlags {
		return errors.New("--limit and --cursor require --usage-history")
	}
	if *version {
		fmt.Println("manus-acp", manusacp.Version)
		return nil
	}

	key, err := readKey(*keyFile)
	if err != nil {
		return err
	}
	cfg.APIKey = key
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if commands == 1 {
		client, err := manus.New(cfg.BaseURL, cfg.APIKey)
		if err != nil {
			return err
		}
		var data any
		switch {
		case *devices:
			data, err = client.Devices(ctx)
		case *account:
			data, err = client.Account(ctx)
		case *usage:
			data, err = client.AvailableCredits(ctx)
		case *history:
			data, err = client.UsageHistory(ctx, *limit, *cursor)
		}
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(data)
	}
	agent, err := manusacp.New(cfg)
	if err != nil {
		return err
	}
	const frame = 64 << 20
	err = stdio.ServeAgent(ctx, agent, acp.ConnectionOptions{MaxFrameSize: frame, MaxNotificationBytes: frame})
	if errors.Is(err, acp.ErrPeerClosed) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// A provider definition can refer to a file outside the workspace without
// including the secret in the command line or in the client's settings.
func readKey(path string) (string, error) {
	if path == "" {
		return strings.TrimSpace(os.Getenv("MANUS_API_KEY")), nil
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("API key file path must be absolute")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read Manus API key: %w", err)
	}
	key := strings.TrimSpace(string(data))
	if key == "" || strings.ContainsAny(key, "\r\n") {
		return "", errors.New("expected one nonempty line in Manus API key file")
	}
	return key, nil
}
