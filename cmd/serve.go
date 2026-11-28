package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/nlink-jp/splunk-mcp/internal/client"
	"github.com/nlink-jp/splunk-mcp/internal/config"
	"github.com/nlink-jp/splunk-mcp/internal/logging"
	"github.com/nlink-jp/splunk-mcp/internal/mcpserver"
	"github.com/nlink-jp/splunk-mcp/internal/tools"
	"github.com/nlink-jp/splunk-mcp/internal/transport"
	"github.com/spf13/cobra"
)

// configPath is bound to a persistent flag on rootCmd so both
// `splunk-mcp serve --config=…` and the bare `splunk-mcp --config=…`
// pick it up.
var configPath string

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the MCP stdio server",
	Long:  "Read JSON-RPC messages from stdin and serve MCP tool calls. This is the default when no subcommand is given.",
	RunE:  runServe,
}

// notifyContext is signal.NotifyContext, and serveStdin and serveStdout the
// process's streams; tests stand in for them.
var (
	notifyContext           = signal.NotifyContext
	serveStdin    io.Reader = os.Stdin
	serveStdout   io.Writer = os.Stdout
)

func runServe(cmd *cobra.Command, args []string) error {
	cfg, err := resolveConfig(configPath)
	if err != nil {
		return err
	}
	config.ApplyEnvVars(cfg)
	if cfg.Host == "" {
		return errors.New("no Splunk host configured: set [splunk] host in config.toml or SPLUNK_HOST")
	}

	logger, logFile, err := logging.Setup(cfg.LogLevel, cfg.LogFile)
	if err != nil {
		return err
	}
	if logFile != nil {
		defer logFile.Close()
	}

	c, err := client.New(cfg, logger)
	if err != nil {
		return err
	}

	srv := newServer(transport.NewStdioTransport(serveStdin, serveStdout), logger, c, cfg)

	ctx, cancel := notifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger.Info("splunk-mcp serving", "host", cfg.Host, "version", Version)
	// Serve returns nil for EOF and for a signal's cancellation.
	return srv.Serve(ctx)
}

// newServer builds the MCP server that serve runs. It is the only place in
// this package that constructs one, so a test that drives it sees what the
// binary answers.
func newServer(tr *transport.StdioTransport, logger *slog.Logger, c *client.Client, cfg *config.Config) *mcpserver.Server {
	srv := mcpserver.New("splunk-mcp", Version, tr, logger)
	tools.Register(srv, c, cfg, logger)
	return srv
}

// resolveConfig loads the explicit path if given, then $SPLUNK_MCP_CONFIG,
// then searches standard locations. Returns config defaults when no file is
// found.
func resolveConfig(explicit string) (*config.Config, error) {
	if explicit != "" {
		return config.Load(explicit)
	}
	if env := os.Getenv("SPLUNK_MCP_CONFIG"); env != "" {
		return config.Load(env)
	}
	home, _ := os.UserHomeDir()
	for _, c := range []string{
		filepath.Join(home, ".config", "splunk-mcp", "config.toml"),
		"config.toml",
	} {
		if _, err := os.Stat(c); err == nil {
			return config.Load(c)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("stat %s: %w", c, err)
		}
	}
	return config.Default(), nil
}

func init() {
	rootCmd.AddCommand(serveCmd)
}
