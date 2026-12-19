// Package cli implements cmcli with injectable streams and no package-global
// command state. API keys are read only from CMAPI_API_KEY, never stored.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/digglife/cmapi-go"
	"github.com/digglife/cmcli/internal/catalog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type usageError struct{ message string }

func (e *usageError) Error() string           { return e.message }
func usagef(format string, args ...any) error { return &usageError{fmt.Sprintf(format, args...)} }

// ExitCode maps errors to stable, script-friendly statuses.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	var usage *usageError
	if errors.As(err, &usage) {
		return 2
	}
	var apiErr *cmapi.HTTPError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 401, 403:
			return 3
		case 404:
			return 4
		case 429:
			return 5
		}
	}
	return 1
}

// Execute runs a fresh command tree and writes diagnostics only to stderr.
func Execute(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, version string) int {
	root, err := New(version)
	if err == nil {
		root.SetArgs(args)
		root.SetIn(in)
		root.SetOut(out)
		root.SetErr(errOut)
		err = root.ExecuteContext(ctx)
	}
	if errors.Is(err, syscall.EPIPE) {
		// Downstream closed the pipe (e.g. `cmcli orgs list | head`).
		// That is normal Unix filter behavior, not a CLI failure: exit
		// quietly instead of printing a write error to stderr.
		return 0
	}
	if err != nil && strings.HasPrefix(err.Error(), "unknown command ") {
		err = usagef("%v", err)
	}
	if err != nil {
		message := err.Error()
		if key := os.Getenv("CMAPI_API_KEY"); key != "" {
			message = strings.ReplaceAll(message, key, "[REDACTED]")
		}
		fmt.Fprintln(errOut, "cmcli:", message)
	}
	return ExitCode(err)
}

type app struct {
	config     *viper.Viper
	operations []catalog.Operation
	version    string
}

// New constructs the complete command tree without reading credentials or
// contacting a server. --help, completion, and catalog commands work offline.
func New(version string) (*cobra.Command, error) {
	operations, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	a := &app{config: viper.New(), operations: operations, version: version}
	root := &cobra.Command{
		Use: "cmcli", Short: "Classmethod Members API command-line client",
		Long:    "CMAPI CLI. Set CMAPI_API_KEY to an API key issued for your Classmethod ID.\nWrites require --yes. Swagger UI credentials are not API credentials.",
		Version: version, SilenceUsage: true, SilenceErrors: true,
		Args: noArgs, RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	flags := root.PersistentFlags()
	flags.String("config", "", "optional YAML/JSON/TOML config file (no API keys)")
	flags.String("base-url", cmapi.DefaultBaseURL, "CMAPI server URL (CMAPI_BASE_URL)")
	flags.Duration("timeout", 30*time.Second, "request timeout; for downloads it bounds connection and response headers, not body transfer (CMAPI_TIMEOUT)")
	flags.String("output", "json", "output format: json, table, raw (CMAPI_OUTPUT)")
	flags.String("org", "", "default organization ID (CMAPI_ORG_ID)")
	flags.String("project", "", "default project ID (CMAPI_PROJECT_ID)")
	if err := a.config.BindPFlags(flags); err != nil {
		return nil, err
	}
	a.config.SetEnvPrefix("CMAPI")
	a.config.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	a.config.AutomaticEnv()
	if err := a.config.BindEnv("org", "CMAPI_ORG_ID"); err != nil {
		return nil, err
	}
	if err := a.config.BindEnv("project", "CMAPI_PROJECT_ID"); err != nil {
		return nil, err
	}
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if file := a.config.GetString("config"); file != "" {
			a.config.SetConfigFile(file)
			if err := a.config.ReadInConfig(); err != nil {
				return usagef("read config file: %v", err)
			}
		}
		return nil
	}
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error { return usagef("%v", err) })
	root.AddCommand(a.callCommand(), a.rawCommand(), a.operationsCommand())
	if err := a.addResources(root); err != nil {
		return nil, err
	}
	config := &cobra.Command{Use: "config", Short: "Show non-secret effective configuration", Args: noArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return writeJSON(cmd.OutOrStdout(), map[string]any{
			"base-url": a.config.GetString("base-url"), "timeout": a.config.GetString("timeout"),
			"output": a.config.GetString("output"), "org": a.config.GetString("org"), "project": a.config.GetString("project"),
			"api-key-set": os.Getenv("CMAPI_API_KEY") != "",
		})
	}}
	root.AddCommand(config)
	return root, nil
}

func noArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.NoArgs(cmd, args); err != nil {
		return usagef("%v", err)
	}
	return nil
}
func exactArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(n)(cmd, args); err != nil {
			return usagef("%v", err)
		}
		return nil
	}
}

// client builds the SDK client. For streaming downloads (--file or
// --output raw) the timeout bounds connecting and waiting for response
// headers, not the body transfer: http.Client.Timeout would kill large
// PDF/ZIP downloads mid-stream. Body transfer is bounded by the request
// context (Ctrl-C). Other requests keep a total timeout.
func (a *app) client(streaming bool) (*cmapi.Client, error) {
	timeout := a.config.GetDuration("timeout")
	if timeout <= 0 {
		return nil, usagef("timeout must be positive")
	}
	format := a.config.GetString("output")
	if format != "json" && format != "table" && format != "raw" {
		return nil, usagef("output must be json, table, or raw")
	}
	baseURL := a.config.GetString("base-url")
	if err := validateBaseURL(baseURL); err != nil {
		return nil, err
	}
	key := os.Getenv("CMAPI_API_KEY")
	if strings.TrimSpace(key) == "" {
		return nil, usagef("set CMAPI_API_KEY to your Members API key")
	}
	httpClient := &http.Client{Timeout: timeout}
	if streaming {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DialContext = (&net.Dialer{Timeout: timeout}).DialContext
		transport.TLSHandshakeTimeout = timeout
		transport.ResponseHeaderTimeout = timeout
		httpClient = &http.Client{Transport: transport}
	}
	client, err := cmapi.NewClient(key, cmapi.WithBaseURL(baseURL), cmapi.WithHTTPClient(httpClient), cmapi.WithUserAgent("cmcli/"+a.version))
	if err != nil {
		return nil, usagef("%v", err)
	}
	return client, nil
}

// validateBaseURL refuses to send the API key over plaintext HTTP to a
// non-loopback host. A base URL can come from a flag, environment, or a
// config file, so a stray or planted http:// value must not silently leak
// the key. Local test servers (loopback) remain usable over HTTP.
func validateBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return usagef("invalid base-url %q", raw)
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if parsed.Scheme != "http" {
		return usagef("base-url must use https (http is allowed only for loopback test servers)")
	}
	host := parsed.Hostname()
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return usagef("refusing to send the API key over http to non-loopback host %q; use https", host)
}
