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
)

// decideFn is the decide the command performs; a test replaces it so the
// command can be pinned without a provider.
var decideFn = picturelook.First

// runDecide implements `marshal decide`: it reads one picturelook.FirstRequest
// as JSON on standard input and prints one picturelook.FirstAnswer as JSON. It
// reads the user's configuration only, never a project's, so the folder it
// runs in cannot choose the model or the provider.
func runDecide(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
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
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("marshal decide: find home directory: %w", err)
	}
	cfg, err := config.Load(config.LoadOptions{HomeDir: home, SkipProjectConfig: true})
	if err != nil {
		return fmt.Errorf("marshal decide: load user config: %w", err)
	}
	ans, err := decideFn(ctx, cfg, req)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(ans)
}
