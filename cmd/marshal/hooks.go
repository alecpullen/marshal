package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"marshal/internal/acpwire"
)

// hooksUsage is what `marshal hooks` prints for a command it does not know.
const hooksUsage = `usage: marshal hooks <command> [args]

  list                                   list hooks and their effective state
  inspect <ID>                           inspect one hook
  validate                               validate the configured hooks
  test <ID> --event-file FILE [--preview]
                                         test one hook against an explicit
                                         version 1 event JSON document;
                                         --preview reports matching and policy
                                         without launching anything

<ID> is a bare hook id or qualified as builtin:ID, global:ID or project:ID.
Without --preview, test launches the hook command and has real side effects.`

// hookArgs parses the hooks subcommand grammar into a management request.
// It reads the sample event only for test/preview, validates it without
// echoing its content, and rejects any other input before anything runs.
func hookArgs(args []string) (acpwire.HooksRequest, error) {
	if len(args) == 0 {
		return acpwire.HooksRequest{}, &usageError{msg: "marshal hooks: a command is required\n" + hooksUsage}
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "list":
		if len(rest) != 0 {
			return acpwire.HooksRequest{}, hookUsageErr("list takes no arguments")
		}
		return acpwire.HooksRequest{Action: "list"}, nil
	case "validate":
		if len(rest) != 0 {
			return acpwire.HooksRequest{}, hookUsageErr("validate takes no arguments")
		}
		return acpwire.HooksRequest{Action: "validate"}, nil
	case "inspect":
		if len(rest) != 1 {
			return acpwire.HooksRequest{}, hookUsageErr("inspect requires exactly one hook ID")
		}
		source, id, err := hookTarget(rest[0])
		if err != nil {
			return acpwire.HooksRequest{}, hookUsageErr(err.Error())
		}
		return acpwire.HooksRequest{Action: "inspect", Source: source, ID: id}, nil
	case "test":
		return hookTestArgs(rest)
	default:
		return acpwire.HooksRequest{}, &usageError{msg: fmt.Sprintf("marshal hooks: unknown command %q\n%s", verb, hooksUsage)}
	}
}

func hookUsageErr(msg string) error {
	return &usageError{msg: "marshal hooks: " + msg + "\n" + hooksUsage}
}

// hookTarget splits an optional source qualifier from a hook id. Bare ids are
// left for the service to disambiguate.
func hookTarget(arg string) (source, id string, err error) {
	if arg == "" {
		return "", "", errors.New("a hook ID is required")
	}
	if i := strings.IndexByte(arg, ':'); i >= 0 {
		source, id = arg[:i], arg[i+1:]
		switch source {
		case "builtin", "global", "project":
		default:
			return "", "", fmt.Errorf("invalid hook source qualifier %q (want builtin, global or project)", source)
		}
		if id == "" {
			return "", "", fmt.Errorf("hook id is empty after source %q", source)
		}
		return source, id, nil
	}
	return "", arg, nil
}

// hookTestArgs parses `test ID --event-file FILE [--preview]`.
func hookTestArgs(args []string) (acpwire.HooksRequest, error) {
	if len(args) == 0 {
		return acpwire.HooksRequest{}, hookUsageErr("test requires a hook ID")
	}
	if strings.HasPrefix(args[0], "-") {
		return acpwire.HooksRequest{}, hookUsageErr("test requires a hook ID before any flags")
	}
	source, id, err := hookTarget(args[0])
	if err != nil {
		return acpwire.HooksRequest{}, hookUsageErr(err.Error())
	}
	var eventFile string
	preview := false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--event-file":
			if eventFile != "" {
				return acpwire.HooksRequest{}, hookUsageErr("--event-file given more than once")
			}
			if i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "--") {
				return acpwire.HooksRequest{}, hookUsageErr("--event-file requires a file path")
			}
			eventFile = args[i+1]
			i++
		case strings.HasPrefix(arg, "--event-file="):
			if eventFile != "" {
				return acpwire.HooksRequest{}, hookUsageErr("--event-file given more than once")
			}
			eventFile = strings.TrimPrefix(arg, "--event-file=")
			if eventFile == "" {
				return acpwire.HooksRequest{}, hookUsageErr("--event-file requires a file path")
			}
		case arg == "--preview":
			if preview {
				return acpwire.HooksRequest{}, hookUsageErr("--preview given more than once")
			}
			preview = true
		case strings.HasPrefix(arg, "-"):
			return acpwire.HooksRequest{}, hookUsageErr(fmt.Sprintf("unexpected flag %q", arg))
		default:
			return acpwire.HooksRequest{}, hookUsageErr(fmt.Sprintf("unexpected argument %q", arg))
		}
	}
	if eventFile == "" {
		return acpwire.HooksRequest{}, hookUsageErr("test requires --event-file FILE")
	}
	data, err := os.ReadFile(eventFile)
	if err != nil {
		return acpwire.HooksRequest{}, hookUsageErr(fmt.Sprintf("cannot read event file: %v", err))
	}
	if err := validateHookEvent(data); err != nil {
		return acpwire.HooksRequest{}, hookUsageErr(err.Error())
	}
	action := "test"
	if preview {
		action = "preview"
	}
	return acpwire.HooksRequest{Action: action, Source: source, ID: id, EventJSON: string(data)}, nil
}

// validateHookEvent checks that data is one UTF-8 JSON object with version 1
// and a known event. Errors never quote the sample document.
func validateHookEvent(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("event file is not valid UTF-8")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("event file must contain one JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var doc map[string]json.RawMessage
	if err := dec.Decode(&doc); err != nil {
		return errors.New("event file is not valid JSON")
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("event file must contain exactly one JSON object with no trailing data")
	}
	rawVersion, ok := doc["version"]
	if !ok {
		return errors.New("event JSON must set version to 1")
	}
	var version int
	if err := json.Unmarshal(rawVersion, &version); err != nil || version != 1 {
		return errors.New("event JSON must set version to 1")
	}
	rawEvent, ok := doc["event"]
	if !ok {
		return errors.New("event JSON must name a known event")
	}
	var event string
	if err := json.Unmarshal(rawEvent, &event); err != nil {
		return errors.New("event JSON must name a known event")
	}
	switch event {
	case "pre_tool_use", "post_tool_use", "post_tool_use_failure", "turn_end":
		return nil
	default:
		return errors.New("event JSON must name a known event (pre_tool_use, post_tool_use, post_tool_use_failure or turn_end)")
	}
}

// runHooks prints the structured reply as one JSON object on stdout, reporting
// service failures, structured error codes and cancellation as a non-nil
// error. A valid negative finding (for example a block decision) is success.
func runHooks(ctx context.Context, args []string, stdout, stderr io.Writer, call func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error)) error {
	req, err := hookArgs(args)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("marshal hooks %s: %w", req.Action, err)
	}
	if req.Action == "test" {
		fmt.Fprintln(stderr, "marshal hooks test: running the hook command with real side effects")
	}
	reply, err := call(ctx, req)
	if err != nil {
		return fmt.Errorf("marshal hooks %s: %w", req.Action, err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("marshal hooks %s: %w", req.Action, err)
	}
	if err := json.NewEncoder(stdout).Encode(reply); err != nil {
		return fmt.Errorf("marshal hooks %s: write reply: %w", req.Action, err)
	}
	if reply.ErrorCode != "" {
		reason := reply.Reason
		if reason == "" {
			reason = reply.ErrorCode
		}
		msg := fmt.Sprintf("marshal hooks %s: %s: %s", req.Action, reply.ErrorCode, reason)
		fmt.Fprintln(stderr, msg)
		return errors.New(msg)
	}
	return nil
}
