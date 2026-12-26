package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"marshal/internal/app/config"
	"marshal/internal/picturelook"
	"marshal/internal/quickdecide"
)

// decideFn is the decide the command performs; a test replaces it so the
// command can be pinned without a provider.
var decideFn = picturelook.First

// nitDecideFn is the nit decision the command performs; a test replaces it
// so the command can be pinned without a provider.
var nitDecideFn = quickdecide.Nit

// runDecide implements `marshal decide`: it reads one picturelook.FirstRequest
// as JSON on standard input and prints one picturelook.FirstAnswer as JSON.
// The word `nit` instead reads one quickdecide.NitRequest and prints one
// quickdecide.NitAnswer. It reads the user's configuration only, never a
// project's, so the folder it runs in cannot choose the model or the provider.
func runDecide(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "nit" {
		return runDecideNit(ctx, args[1:], stdin, stdout)
	}
	fs := flag.NewFlagSet("decide", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("marshal decide: unexpected argument %q", fs.Arg(0))
	}
	var req picturelook.FirstRequest
	if err := json.NewDecoder(stdin).Decode(&req); err != nil {
		return fmt.Errorf("marshal decide: read request: %w", err)
	}
	cfg, err := decideConfig()
	if err != nil {
		return err
	}
	ans, err := decideFn(ctx, cfg, req)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(ans)
}

// runDecideNit implements `marshal decide nit`: it reads one
// quickdecide.NitRequest as JSON and prints one quickdecide.NitAnswer.
func runDecideNit(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 {
		return fmt.Errorf("marshal decide nit: unexpected argument %q", args[0])
	}
	var req quickdecide.NitRequest
	if err := json.NewDecoder(stdin).Decode(&req); err != nil {
		return fmt.Errorf("marshal decide nit: read request: %w", err)
	}
	cfg, err := decideConfig()
	if err != nil {
		return err
	}
	ans, err := nitDecideFn(ctx, cfg, req)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(ans)
}

// decideConfig loads the user's configuration only, never a project's.
func decideConfig() (config.Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return config.Config{}, fmt.Errorf("marshal decide: find home directory: %w", err)
	}
	cfg, err := config.Load(config.LoadOptions{HomeDir: home, SkipProjectConfig: true})
	if err != nil {
		return config.Config{}, fmt.Errorf("marshal decide: load user config: %w", err)
	}
	return cfg, nil
}
