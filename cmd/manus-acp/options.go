package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	manusacp "github.com/fanlv/manus-acp"
)

type options struct {
	config  manusacp.Config
	command string
	limit   int
	cursor  string
}

func (o *options) parse(flags *flag.FlagSet, args []string) error {
	cfg := &o.config
	keyFile := flags.String("api-key-file", os.Getenv("MANUS_API_KEY_FILE"), "absolute path to a file containing the Manus API key")
	cfg.BaseURL = os.Getenv("MANUS_API_BASE_URL")
	flags.StringVar(&cfg.StateDir, "state-dir", os.Getenv("MANUS_ACP_STATE_DIR"), "absolute directory for session metadata (default ~/.manus-acp/sessions)")
	flags.StringVar(&cfg.Profile, "profile", os.Getenv("MANUS_AGENT_PROFILE"), "initial Manus profile (standard, lite, max, max-LEVEL, flex)")
	flags.StringVar(&cfg.ProjectID, "project-id", os.Getenv("MANUS_PROJECT_ID"), "optional Manus project ID")
	flags.StringVar(&cfg.MainModelID, "main-model", os.Getenv("MANUS_MAIN_MODEL"), "optional default Manus main model ID")
	flags.StringVar(&cfg.SubModelID, "sub-model", os.Getenv("MANUS_SUB_MODEL"), "optional default Manus sub-agent model ID")
	flags.BoolVar(&cfg.DiscoverDevices, "discover-devices", true, "list online execution devices in ACP configOptions (unless --device-id pins one)")
	flags.StringVar(&cfg.DeviceID, "device-id", os.Getenv("MANUS_DEVICE_ID"), "online device ID (default cloud sandbox)")
	flags.StringVar(&cfg.WorkingDirectory, "working-directory", os.Getenv("MANUS_WORKING_DIRECTORY"), "directory on the selected device (Desktop defaults to ACP cwd)")
	flags.BoolVar(&cfg.Worktree, "worktree", false, "create a Git worktree on the selected Manus Desktop device")
	flags.BoolVar(&cfg.AllowFileLinks, "allow-file-links", false, "upload explicit file:// resource links inside ACP cwd")
	flags.StringVar(&cfg.FileLinkRoot, "file-link-root", os.Getenv("MANUS_FILE_LINK_ROOT"), "only read explicit file:// links under this absolute attachment directory, overriding --allow-file-links")
	flags.DurationVar(&cfg.PollInterval, "poll-interval", 2*time.Second, "delay between message polls")
	flags.IntVar(&o.limit, "limit", 20, "records per --usage-history page (1-100)")
	flags.StringVar(&o.cursor, "cursor", "", "next_cursor from a previous --usage-history page")
	commands := map[string]*bool{
		"list-devices":   flags.Bool("list-devices", false, "print registered Manus devices as JSON and exit"),
		"account":        flags.Bool("account", false, "print the authenticated Manus user as JSON and exit"),
		"usage":          flags.Bool("usage", false, "print available Manus credits and refresh details as JSON and exit"),
		"usage-history":  flags.Bool("usage-history", false, "print a page of signed credit changes as JSON and exit"),
		"version":        flags.Bool("version", false, "print the installed version and exit"),
		"latest-version": flags.Bool("latest-version", false, "print the latest stable version (manus-acp latest-version)"),
		"upgrade":        flags.Bool("upgrade", false, "upgrade this executable to the latest stable release (manus-acp upgrade)"),
	}
	if len(args) == 1 {
		switch args[0] {
		case "version", "latest-version", "upgrade":
			args = []string{"--" + args[0]}
		}
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments, run manus-acp --help")
	}
	for name, enabled := range commands {
		if !*enabled {
			continue
		}
		if o.command != "" {
			return errors.New("choose only one of --version, --latest-version, --upgrade, --list-devices, --account, --usage or --usage-history")
		}
		o.command = name
	}
	var pageFlags bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "limit" || f.Name == "cursor" {
			pageFlags = true
		}
	})
	if o.command != "usage-history" && pageFlags {
		return errors.New("--limit and --cursor require --usage-history")
	}
	switch o.command {
	case "version", "latest-version", "upgrade":
		return nil
	}
	key, err := readKey(*keyFile)
	cfg.APIKey = key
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
