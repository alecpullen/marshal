package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
	"marshal/internal/picturelook"
)

// lookFn is the look the command performs; a test replaces it so the command
// can be pinned without a provider.
var lookFn = picturelook.Look

// runLook implements `marshal look`: it reads one picturelook.Request as JSON
// on standard input and prints one picturelook.Answer as JSON. It reads the
// user's configuration only, never a project's, so the folder it runs in
// cannot choose the model or the provider.
func runLook(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("look", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("marshal look: unexpected argument %q", fs.Arg(0))
	}
	var req picturelook.Request
	if err := json.NewDecoder(stdin).Decode(&req); err != nil {
		return fmt.Errorf("marshal look: read request: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("marshal look: find home directory: %w", err)
	}
	cfg, err := config.Load(config.LoadOptions{HomeDir: home, SkipProjectConfig: true})
	if err != nil {
		return fmt.Errorf("marshal look: load user config: %w", err)
	}
	ans, err := lookFn(ctx, cfg, provider.DefaultAuthResolver(), config.DataDir(home), req)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(ans)
}
