package ocr

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// ruleSentinelPattern matches no real repository path (a literal directory
	// name no project uses). It is placed in the Exclude list of the custom
	// rule layer: buildFileFilterFor gives the filter to the first layer that
	// configures any include/exclude pattern, so the custom layer owns the
	// filter and candidate project/global filters never apply; because the
	// sentinel matches nothing and exclude is a denylist (pinned
	// internal/agent/selection.go staticExclusion), file selection is unchanged.
	ruleSentinelPattern = "**/__marshal_ocr_private_sentinel_never_match__/**"

	defaultLocalAPIKey = "marshal-local-no-key"
)

// ruleFile mirrors the pinned OCR rule.json shape (internal/config/rules).
type ruleFile struct {
	Include []string    `json:"include,omitempty"`
	Exclude []string    `json:"exclude,omitempty"`
	Rules   []ruleEntry `json:"rules,omitempty"`
}

type ruleEntry struct {
	Path            string `json:"path"`
	Rule            string `json:"rule"`
	MergeSystemRule bool   `json:"merge_system_rule,omitempty"`
}

type providerConfig struct {
	URL      string `json:"url"`
	Protocol string `json:"protocol"`
	Model    string `json:"model"`
	APIKey   string `json:"api_key"`
}

type configFile struct {
	Provider        string                    `json:"provider"`
	Model           string                    `json:"model"`
	Providers       map[string]providerConfig `json:"providers,omitempty"`
	CustomProviders map[string]providerConfig `json:"custom_providers,omitempty"`
}

// invocation is a prepared, isolated OCR launch. The caller must call cleanup
// on every exit.
type invocation struct {
	argv           []string
	env            []string
	dir            string
	root           string
	backgroundPath string
	rulePath       string
	configPath     string
	homeDir        string
	ocrHomeDir     string
	cleanup        func() error
}

// prepareFailureHook is nil in production; tests set it to exercise cleanup
// when setup fails after the private directory exists.
var prepareFailureHook func(dir string) error

// prepare validates the trusted request, binary and rule file, creates a
// private temporary tree outside the checkout and returns the exact argv,
// minimal environment and cleanup for one OCR range review.
func prepare(req Request) (*invocation, error) {
	root, err := validateRoot(req.Root)
	if err != nil {
		return nil, err
	}
	if !isCommitSHA(req.Base) || !isCommitSHA(req.Head) || req.Base == req.Head {
		return nil, errorWith(CodeInvalidRequest)
	}
	if req.MergeBase != "" && !isCommitSHA(req.MergeBase) {
		return nil, errorWith(CodeInvalidRequest)
	}
	if err := validateProfileFields(req.Profile); err != nil {
		return nil, err
	}
	if err := validateBinary(root, req.Profile); err != nil {
		return nil, err
	}
	approvedRule, generatedRule, err := resolveRule(req.Profile, root)
	if err != nil {
		return nil, err
	}

	background := boundBackground(req.Background)

	dir, err := os.MkdirTemp("", "marshal-ocr-")
	if err != nil {
		return nil, errorWith(CodeSetupFailed)
	}
	fail := func(code Code) (*invocation, error) {
		_ = os.RemoveAll(dir)
		return nil, errorWith(code)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fail(CodeSetupFailed)
	}
	canonDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fail(CodeSetupFailed)
	}
	if within(root, canonDir) {
		// The system temp directory is inside the checkout; refuse to stage
		// candidate-controlled files next to the repository.
		return fail(CodeUnsupportedIsolation)
	}

	homeDir := filepath.Join(dir, "home")
	ocrHomeDir := filepath.Join(dir, "ocrhome")
	tmpDir := filepath.Join(dir, "tmp")
	for _, d := range []string{homeDir, ocrHomeDir, tmpDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return fail(CodeSetupFailed)
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return fail(CodeSetupFailed)
		}
	}

	backgroundPath := filepath.Join(dir, "context.md")
	if err := writePrivateFile(backgroundPath, []byte(background)); err != nil {
		return fail(CodeSetupFailed)
	}

	rulePath := approvedRule
	if generatedRule != nil {
		data, err := json.MarshalIndent(generatedRule, "", "  ")
		if err != nil {
			return fail(CodeSetupFailed)
		}
		data = append(data, '\n')
		rulePath = filepath.Join(dir, "rules.json")
		if err := writePrivateFile(rulePath, data); err != nil {
			return fail(CodeSetupFailed)
		}
	}

	configPath := filepath.Join(ocrHomeDir, "config.json")
	cfgData, err := json.MarshalIndent(buildConfig(req.Profile), "", "  ")
	if err != nil {
		return fail(CodeSetupFailed)
	}
	cfgData = append(cfgData, '\n')
	if err := writePrivateFile(configPath, cfgData); err != nil {
		return fail(CodeSetupFailed)
	}

	gitConfigPath := filepath.Join(dir, "gitconfig")
	gitSystemPath := filepath.Join(dir, "git-systemconfig")
	if err := writePrivateFile(gitConfigPath, nil); err != nil {
		return fail(CodeSetupFailed)
	}
	if err := writePrivateFile(gitSystemPath, nil); err != nil {
		return fail(CodeSetupFailed)
	}

	if prepareFailureHook != nil {
		if err := prepareFailureHook(dir); err != nil {
			_ = os.RemoveAll(dir)
			code := CodeOf(err)
			if code == CodeNone {
				code = CodeSetupFailed
			}
			return nil, errorWith(code)
		}
	}

	argv := []string{
		filepath.Clean(req.Profile.BinaryPath),
		"review",
		"--from", req.Base,
		"--to", req.Head,
		"--format", "json",
		"--audience", "agent",
		"--background-file", backgroundPath,
		"--rule", rulePath,
		"--effort", "low",
		"--concurrency", strconv.Itoa(req.Profile.Limits.resolved().Concurrency),
		"--max-tokens-budget", strconv.Itoa(req.Profile.Limits.resolved().MaxTokens),
	}
	pathEnv := "/usr/local/bin:/usr/bin:/bin"
	if gitPath, err := exec.LookPath("git"); err == nil {
		if dir := filepath.Dir(gitPath); dir != "" && !strings.Contains(pathEnv, dir) {
			pathEnv = dir + ":" + pathEnv
		}
	}
	env := []string{
		"HOME=" + homeDir,
		"OCR_HOME=" + ocrHomeDir,
		"TMPDIR=" + tmpDir,
		"PATH=" + pathEnv,
		"LC_ALL=C",
		"LANG=C",
		"TERM=dumb",
		"NO_COLOR=1",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + gitConfigPath,
		"GIT_CONFIG_SYSTEM=" + gitSystemPath,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=none",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(root),
		"DO_NOT_TRACK=1",
		"OCR_TELEMETRY=0",
	}

	inv := &invocation{
		argv:           argv,
		env:            env,
		dir:            dir,
		root:           root,
		backgroundPath: backgroundPath,
		rulePath:       rulePath,
		configPath:     configPath,
		homeDir:        homeDir,
		ocrHomeDir:     ocrHomeDir,
	}
	inv.cleanup = func() error {
		return os.RemoveAll(dir)
	}
	return inv, nil
}

func validateRoot(raw string) (string, error) {
	if raw == "" || !filepath.IsAbs(raw) {
		return "", errorWith(CodeInvalidRequest)
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return "", errorWith(CodeInvalidRequest)
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.IsDir() {
		return "", errorWith(CodeInvalidRequest)
	}
	if _, err := os.Stat(filepath.Join(resolved, ".git")); err != nil {
		return "", errorWith(CodeInvalidRequest)
	}
	return resolved, nil
}

func validateProfileFields(p Profile) error {
	if !printableBounded(p.Version, maxEngineVersionBytes) || !printableBounded(p.Model, maxSampleTextBytes) {
		return errorWith(CodeInvalidRequest)
	}
	if !validProviderName(p.Provider) {
		return errorWith(CodeInvalidRequest)
	}
	if err := validateEndpoint(p.Endpoint); err != nil {
		return err
	}
	if strings.ContainsAny(p.SecretRef, "\r\n\x00") {
		return errorWith(CodeInvalidRequest)
	}
	return p.Limits.resolved().validate()
}

func validProviderName(name string) bool {
	if name == "" || len(name) > maxProviderBytes || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") ||
		strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func printableBounded(s string, max int) bool {
	if strings.TrimSpace(s) == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func validateEndpoint(raw string) error {
	if raw == "" || len(raw) > 2048 {
		return errorWith(CodeInvalidRequest)
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return errorWith(CodeInvalidRequest)
		}
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errorWith(CodeInvalidRequest)
	}
	return nil
}

func validateBinary(root string, p Profile) error {
	if p.BinaryPath == "" || !filepath.IsAbs(p.BinaryPath) {
		return errorWith(CodeBinaryUntrusted)
	}
	resolved, err := filepath.EvalSymlinks(p.BinaryPath)
	if err != nil {
		return errorWith(CodeBinaryUntrusted)
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return errorWith(CodeBinaryUntrusted)
	}
	if root != "" && within(root, resolved) {
		return errorWith(CodeBinaryUntrusted)
	}
	if !isSHA256Hex(p.BinarySHA256) {
		return errorWith(CodeBinaryUntrusted)
	}
	sum, err := sha256File(resolved)
	if err != nil || !strings.EqualFold(sum, p.BinarySHA256) {
		return errorWith(CodeBinaryUntrusted)
	}
	return nil
}

// resolveRule returns either the approved rule path (passed through as-is once
// verified) or a private rule file to write. Approved rules must be trusted
// files outside the checkout, hash-verified, self-contained and effective for
// every file path; a rule without its own filter gets a private copy with the
// sentinel exclude so the custom layer owns the filter and project/global
// filters can never apply. With no approved rule file the private override
// catches every path in the custom layer (empty rule, merge_system_rule true,
// which resolves to the embedded system rules) and owns the filter with the
// same sentinel exclude.
func resolveRule(p Profile, root string) (approvedPath string, generated *ruleFile, err error) {
	if p.RulePath == "" {
		return "", &ruleFile{
			Exclude: []string{ruleSentinelPattern},
			Rules: []ruleEntry{{
				Path:            "**/*",
				Rule:            "",
				MergeSystemRule: true,
			}},
		}, nil
	}
	if !filepath.IsAbs(p.RulePath) {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	resolved, err := filepath.EvalSymlinks(p.RulePath)
	if err != nil {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.Mode().IsRegular() {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	if root != "" && within(root, resolved) {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	if !isSHA256Hex(p.RuleSHA256) {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	sum, err := sha256File(resolved)
	if err != nil || !strings.EqualFold(sum, p.RuleSHA256) {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	var rf ruleFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rf); err != nil {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return "", nil, errorWith(CodeRuleUntrusted)
	}

	catchAll := false
	for _, entry := range rf.Rules {
		if entry.Path == "" || len(entry.Path) > 1024 || hasControlChars(entry.Path) {
			return "", nil, errorWith(CodeRuleUntrusted)
		}
		effective := strings.TrimSpace(entry.Rule) != "" || entry.MergeSystemRule
		if !effective {
			return "", nil, errorWith(CodeRuleUntrusted)
		}
		if entry.Rule != "" {
			if len(entry.Rule) > 512*1024 {
				return "", nil, errorWith(CodeRuleUntrusted)
			}
			if looksLikeRuleReference(entry.Rule) {
				return "", nil, errorWith(CodeRuleUntrusted)
			}
		}
		if isCatchAllPattern(entry.Path) && effective {
			catchAll = true
		}
	}
	if !catchAll {
		return "", nil, errorWith(CodeRuleUntrusted)
	}
	for _, pat := range append(append([]string{}, rf.Include...), rf.Exclude...) {
		if pat == "" || len(pat) > 1024 || hasControlChars(pat) {
			return "", nil, errorWith(CodeRuleUntrusted)
		}
	}
	if len(rf.Include) == 0 && len(rf.Exclude) == 0 {
		copyRule := rf
		copyRule.Exclude = append([]string{ruleSentinelPattern}, rf.Exclude...)
		return "", &copyRule, nil
	}
	return filepath.Clean(p.RulePath), nil, nil
}

func isCatchAllPattern(p string) bool {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "**/*", "**":
		return true
	default:
		return false
	}
}

// looksLikeRuleReference matches the pinned upstream heuristic
// (rules.looksLikeFilePath): a single line without spaces whose extension is
// a rule document is treated as a file reference and read from disk.
func looksLikeRuleReference(s string) bool {
	if s == "" || strings.ContainsAny(s, "\n ") {
		return false
	}
	switch strings.ToLower(filepath.Ext(s)) {
	case ".md", ".txt", ".markdown":
		return true
	default:
		return false
	}
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func buildConfig(p Profile) configFile {
	secret := p.SecretRef
	if secret == "" {
		secret = defaultLocalAPIKey
	}
	entry := providerConfig{
		URL:      p.Endpoint,
		Protocol: "openai",
		Model:    p.Model,
		APIKey:   secret,
	}
	return configFile{
		Provider:        p.Provider,
		Model:           p.Model,
		Providers:       map[string]providerConfig{p.Provider: entry},
		CustomProviders: map[string]providerConfig{p.Provider: entry},
	}
}

func boundBackground(s string) string {
	s = strings.ToValidUTF8(s, "")
	return truncateUTF8(s, EngineBackgroundBytes)
}

func writePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func sha256File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// within reports whether p is root or lies inside root. Both paths are
// canonicalized when possible so symlinked temp directories cannot bypass it.
func within(root, p string) bool {
	rr := canonicalOrClean(root)
	pp := canonicalOrClean(p)
	rel, err := filepath.Rel(rr, pp)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func canonicalOrClean(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}
