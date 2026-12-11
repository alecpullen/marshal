package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/viewmodel"
)

// runTranscript implements `marshal transcript <session-id>`: the session's
// stored transcript as the session/stack snapshot a client draws, read from
// the project database in the working directory and printed as JSON.
//
// It is the read for a session nobody is running. It opens the database
// read-only, builds the session's state from it and projects it; it starts no
// agent, takes no lock a running session holds, and writes nothing, not even
// a migration. What it prints is the transcript as of the last write, so a
// caller that shows it says so.
func runTranscript(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("transcript", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return errors.New("marshal transcript: a session id is required (usage: marshal transcript <session-id>)")
	}
	sessionID := rest[0]

	workingDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	database, err := db.OpenReadOnly(db.Path(workingDir))
	if err != nil {
		return fmt.Errorf("open project database: %w", err)
	}
	defer database.Close()
	if _, err := database.GetSession(sessionID); err != nil {
		return fmt.Errorf("session %s: %w", sessionID, err)
	}

	state := session.New(config.Default(), workingDir, time.Now(), session.Persistence{DB: database, SessionID: sessionID, Logger: slog.New(slog.DiscardHandler)})
	if err := state.LoadError(); err != nil {
		return fmt.Errorf("read session %s: %w", sessionID, err)
	}
	tree := viewmodel.ProjectState(state, false, state.Now()).Tree
	snapshot := acpwire.StackSnapshot{
		SessionID: sessionID,
		Rev:       1,
		Roots:     append([]string{}, tree.Roots...),
		Nodes:     append([]acpwire.WireNode{}, tree.Nodes...),
	}
	return json.NewEncoder(stdout).Encode(snapshot)
}
