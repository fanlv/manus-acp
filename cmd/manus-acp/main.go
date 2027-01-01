// Command manus-acp serves the Agent Client Protocol over standard I/O.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/eino-contrib/acp"
	"github.com/eino-contrib/acp/conn"
	"github.com/eino-contrib/acp/transport/stdio"
	manusacp "github.com/fanlv/manus-acp"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/fanlv/manus-acp/internal/release"
)

func main() {
	// The SDK's default debug log includes complete prompts and attachments.
	acp.SetLogger(nil, acp.LevelWarn)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, flag.CommandLine, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "manus-acp:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, flags *flag.FlagSet, args []string, out io.Writer) error {
	var opts options
	if err := opts.parse(flags, args); err != nil {
		return err
	}
	switch opts.command {
	case "":
		return serve(ctx, opts.config)
	case "version":
		_, err := fmt.Fprintln(out, "manus-acp", manusacp.Version)
		return err
	case "latest-version", "upgrade":
		latest, err := release.Latest(ctx)
		if err != nil {
			return err
		}
		if opts.command == "latest-version" {
			_, err = fmt.Fprintln(out, latest)
			return err
		}
		updated, err := release.Upgrade(ctx, manusacp.Version, latest)
		if err != nil {
			return err
		}
		if updated {
			_, err = fmt.Fprintf(out, "Upgraded manus-acp %s to %s\n", manusacp.Version, latest)
		} else {
			_, err = fmt.Fprintf(out, "No upgrade needed (installed %s, latest %s)\n", manusacp.Version, latest)
		}
		return err
	}
	client, err := manus.New(opts.config.BaseURL, opts.config.APIKey)
	if err != nil {
		return err
	}
	var data any
	switch opts.command {
	case "list-devices":
		data, err = client.Devices(ctx)
	case "account":
		data, err = client.Account(ctx)
	case "usage":
		data, err = client.AvailableCredits(ctx)
	case "usage-history":
		data, err = client.UsageHistory(ctx, opts.limit, opts.cursor)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(data)
}

func serve(ctx context.Context, cfg manusacp.Config) error {
	agent, err := manusacp.New(cfg)
	if err != nil {
		return err
	}
	const frame = 64 << 20
	transport := stdio.NewTransport(os.Stdin, os.Stdout, stdio.WithMaxMessageSize(frame))
	client := conn.NewAgentConnectionFromTransport(agent, transport)
	agent.SetClientConnection(client)
	defer client.Close()
	if err = client.Start(ctx); err == nil {
		<-client.Done()
		err = client.Err()
	}
	if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
