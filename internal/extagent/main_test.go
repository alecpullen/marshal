package extagent

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/internal/testenv"
)

// programEnv selects the script a re-executed test binary runs, and is how the
// tests use the test binary itself as the program they start.
const programEnv = "EXTAGENT_TEST_PROGRAM"

// testSecret is stderr the ring must not answer back: redact.Secrets masks
// token-shaped values.
const testSecret = "sk-ant-api03-extagenttests0123456789"

// TestMain runs the package's tests, or, when the test binary is itself the
// program under test, one script.
func TestMain(m *testing.M) {
	if script := os.Getenv(programEnv); script != "" {
		os.Exit(runScript(script))
	}
	os.Exit(testenv.Run(m))
}

// runScript is the program's half: re-executed with programEnv set, the test
// binary does what the named script says and exits.
func runScript(script string) int {
	switch script {
	case "env":
		// One frame per variable, so a test can read what the program saw.
		for _, entry := range os.Environ() {
			fmt.Println(entry)
		}
	case "cwd":
		dir, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(dir)
	case "stderr":
		// More than the ring keeps, so the oldest bytes have to go, and a
		// secret it must not answer.
		fmt.Fprintln(os.Stderr, "first line")
		for i := 0; i < 2000; i++ {
			fmt.Fprintf(os.Stderr, "filler %d\n", i)
		}
		fmt.Fprintln(os.Stderr, "API_KEY="+testSecret)
		fmt.Fprintln(os.Stderr, "last line")
	case "child":
		// A child of its own, whose pid the test reads, and no end of its own
		// when its input closes: only the process group's end takes it.
		child := exec.Command(os.Args[0])
		child.Env = []string{programEnv + "=sleep"}
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(child.Process.Pid)
		sleepForever()
	case "orphanstderr":
		// A descendant that inherits the stderr pipe and holds it, while the
		// program itself ends at once: nothing here keeps the write end open
		// except the descendant, so only closing the read end ends the copy.
		child := exec.Command(os.Args[0])
		child.Env = []string{programEnv + "=holdstderr"}
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(child.Process.Pid)
	case "holdstderr":
		fmt.Fprintln(os.Stderr, "the descendant holds the stderr pipe")
		sleepForever()
	case "sleep", "ignorestdin":
		sleepForever()
	case "usage":
		return runUsageScript(os.Getenv("EXTAGENT_USAGE_MODE"))
	case "antigravityusage":
		return runAntigravityUsageScript()
	}
	return 0
}

// claudeNormalUsagePayload is the get_usage payload the observed program
// answered with.
const claudeNormalUsagePayload = `{"subscription_type":"pro","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":48,"utilization_precise":48,"resets_at":"2026-12-24T16:20:00+00:00"},"seven_day":{"utilization":35,"utilization_precise":34.1,"resets_at":"2026-12-27T13:00:00+00:00"},"seven_day_opus":null,"seven_day_sonnet":null}}`

// runUsageScript is the fake claude program's half: it reads the two control
// requests it was sent, logs them and its environment when a test asked, and
// answers the second with the payload its mode names.
func runUsageScript(mode string) int {
	if mode == "exit" {
		return 1
	}
	if mode == "hang" {
		sleepForever()
	}
	if path := os.Getenv("EXTAGENT_USAGE_PID_LOG"); path != "" {
		_ = os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o600)
	}
	scanner := bufio.NewScanner(os.Stdin)
	var lines []string
	for len(lines) < 2 && scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if path := os.Getenv("EXTAGENT_USAGE_LOG"); path != "" {
		_ = os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	}
	if path := os.Getenv("EXTAGENT_USAGE_ENV_LOG"); path != "" {
		_ = os.WriteFile(path, []byte(strings.Join(os.Environ(), "\n")+"\n"), 0o600)
	}
	if mode == "error" {
		fmt.Println(`{"type":"control_response","response":{"subtype":"error","request_id":"2","error":"not signed in"}}`)
		return 0
	}
	fmt.Println(`{"type":"control_response","response":{"subtype":"success","request_id":"1","response":{}}}`)
	payload := claudeNormalUsagePayload
	switch mode {
	case "nolimits":
		payload = `{"subscription_type":"pro","rate_limits_available":false,"rate_limits":null}`
	case "unknown":
		payload = `{"something_else":true}`
	}
	fmt.Printf("{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"2\",\"response\":%s}}\n", payload)
	if mode == "linger" {
		sleepForever()
	}
	return 0
}

// antigravityNormalUsagePayload is the body `agy usage --output-format json`
// answered in the trial.
const antigravityNormalUsagePayload = `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
 {"name":"Gemini Models","buckets":[
  {"id":"gemini-weekly","window":"weekly","remaining_fraction":0.977,"reset_time":"2027-01-04T22:08:43Z"},
  {"id":"gemini-5h","window":"5h","remaining_fraction":0.936,"reset_time":"2026-12-29T03:08:43Z"}]},
 {"name":"Claude and GPT models","buckets":[
  {"id":"3p-weekly","window":"weekly","remaining_fraction":1},
  {"id":"3p-5h","window":"5h","remaining_fraction":1}]}]}}}`

// runAntigravityUsageScript is the fake agy program's half: it logs its
// arguments and HOME when a test asked, and prints the usage body its mode
// names.
func runAntigravityUsageScript() int {
	if path := os.Getenv("EXTAGENT_USAGE_ARGS_LOG"); path != "" {
		_ = os.WriteFile(path, []byte(strings.Join(os.Args[1:], "\n")+"\n"), 0o600)
	}
	if path := os.Getenv("EXTAGENT_USAGE_HOME_LOG"); path != "" {
		_ = os.WriteFile(path, []byte(os.Getenv("HOME")), 0o600)
	}
	payload := antigravityNormalUsagePayload
	switch os.Getenv("EXTAGENT_USAGE_MODE") {
	case "notjson":
		payload = "not json"
	case "empty":
		payload = `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`
	case "gemini-limit":
		payload = `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
		 {"name":"Gemini Models","buckets":[
		  {"id":"gemini-weekly","window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-30T00:00:00Z"},
		  {"id":"gemini-5h","window":"5h","remaining_fraction":0,"reset_time":"2026-12-29T03:08:43Z"}]},
		 {"name":"Claude and GPT models","buckets":[
		  {"id":"3p-weekly","window":"weekly","remaining_fraction":1},
		  {"id":"3p-5h","window":"5h","remaining_fraction":1}]}]}}}`
	case "claude-limit":
		payload = `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
		 {"name":"Gemini Models","buckets":[
		  {"id":"gemini-weekly","window":"weekly","remaining_fraction":1},
		  {"id":"gemini-5h","window":"5h","remaining_fraction":1}]},
		 {"name":"Claude and GPT models","buckets":[
		  {"id":"3p-weekly","window":"weekly","remaining_fraction":0,"reset_time":"2026-12-30T00:00:00Z"},
		  {"id":"3p-5h","window":"5h","remaining_fraction":0,"reset_time":"2026-12-29T03:08:43Z"}]}]}}}`
	case "both-limit":
		payload = `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
		 {"name":"Gemini Models","buckets":[
		  {"id":"gemini-5h","window":"5h","remaining_fraction":0,"reset_time":"2026-12-29T03:08:43Z"}]},
		 {"name":"Claude and GPT models","buckets":[
		  {"id":"3p-5h","window":"5h","remaining_fraction":0,"reset_time":"2026-12-30T00:00:00Z"}]}]}}}`
	}
	fmt.Println(payload)
	return 0
}

// sleepForever blocks without ever reading standard input. Sleeping rather than
// selecting on nothing keeps the runtime's deadlock detector quiet.
func sleepForever() {
	for {
		time.Sleep(time.Hour)
	}
}
