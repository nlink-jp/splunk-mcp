package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/serve"
	"github.com/spf13/cobra"

	"github.com/nlink-jp/splunk-mcp/internal/client"
	"github.com/nlink-jp/splunk-mcp/internal/config"
	"github.com/nlink-jp/splunk-mcp/internal/logging"
	"github.com/nlink-jp/splunk-mcp/internal/tools"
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

// serveStdin and serveStdout are the process's streams; tests stand in for
// them (and for the signal, through serve.NotifyContext).
var (
	serveStdin  io.Reader = os.Stdin
	serveStdout io.Writer = os.Stdout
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
		defer func() { _ = logFile.Close() }()
	}

	c, err := client.New(cfg, logger)
	if err != nil {
		return err
	}

	ms, err := newServer(logger, c, cfg)
	if err != nil {
		return err
	}

	logger.Info("splunk-mcp serving", "host", cfg.Host, "version", Version)
	// serve.Run cancels the server's ctx on SIGINT and SIGTERM and returns nil
	// for EOF and for a signal's cancellation.
	return serve.Run(context.Background(), ms, serve.Options{Stdin: serveStdin, Stdout: serveStdout})
}

// newServer builds the MCP server that serve runs. It is the only place in
// this package that constructs one, so a test that drives it sees what the
// binary answers.
func newServer(logger *slog.Logger, c *client.Client, cfg *config.Config) (*mcptool.Server, error) {
	ms, err := mcptool.New(mcptool.Info{Name: "splunk-mcp", Version: Version}, mcptool.Options{Logger: logger})
	if err != nil {
		return nil, err
	}
	if err := tools.Register(ms, c, cfg, logger); err != nil {
		return nil, err
	}
	return ms, nil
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
