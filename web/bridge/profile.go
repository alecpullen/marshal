package bridge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// agentImageRepo is the repository part of the agent image reference,
// without a tag. The tag is chosen by defaultAgentImageFor so the
// containerised marshal speaks the same ACP as the bridge outside it.
const agentImageRepo = "ghcr.io/marshal/agent"

// defaultAgentImage is the fallback agent image. It must carry a C
// toolchain: marshal needs CGO_ENABLED=1 for the tree-sitter dependency
// used by Go symbol extraction, so a scratch or distroless base cannot
// run an agent.
const defaultAgentImage = agentImageRepo + ":latest"

// SourceBuild is buildinfo.IsSource, repeated because web/ imports no
// internal package (decision 3).
func SourceBuild(v string) bool {
	return v == "dev" || strings.HasPrefix(v, "dev+")
}

// defaultAgentImageFor pins the agent image to the bridge's own build,
// so the marshal inside the container speaks the same ACP as the bridge
// outside it.
//
// A source build — dev, or dev+<commit> — has no published tag to pin to
// and falls back to :latest (decision 4). A released build never does —
// that is the case where a silent version mismatch would be hardest to
// diagnose.
func defaultAgentImageFor(version string) string {
	if version == "" || SourceBuild(version) {
		return agentImageRepo + ":latest"
	}
	return agentImageRepo + ":" + version
}

// Default resource caps. Zero would mean unlimited, which lets one
// runaway test suite starve the whole fleet.
const (
	defaultAgentCPUs     = 2.0
	defaultAgentMemoryMB = 4096
)

// RuntimeProfile is the container shape for one agent: which image and
// how much of the machine it may use.
type RuntimeProfile struct {
	Image    string  `json:"image,omitempty"`
	CPUs     float64 `json:"cpus,omitempty"`
	MemoryMB int     `json:"memoryMb,omitempty"`
}

// DefaultRuntimeProfile is the profile used when a project declares
// nothing and the operator overrides nothing.
func DefaultRuntimeProfile() RuntimeProfile {
	return RuntimeProfile{
		Image:    defaultAgentImage,
		CPUs:     defaultAgentCPUs,
		MemoryMB: defaultAgentMemoryMB,
	}
}

// devcontainer is the subset of devcontainer.json we understand.
type devcontainer struct {
	Image string          `json:"image"`
	Build json.RawMessage `json:"build"`
}

// ResolveProfile decides the runtime profile for a project directory.
//
// Precedence: an explicit override field wins; else the project's
// .devcontainer/devcontainer.json "image"; else the default. Unset
// fields in override fall through rather than zeroing the result.
//
// Only devcontainer's "image" is honoured. A devcontainer that builds
// from a Dockerfile or declares features falls back to the default with
// a reason — full devcontainer support is out of scope.
func ResolveProfile(projectDir string, override RuntimeProfile, buildVersion string) (RuntimeProfile, string) {
	out := DefaultRuntimeProfile()
	out.Image = defaultAgentImageFor(buildVersion)
	reason := "default image"

	if img, why, ok := devcontainerImage(projectDir); ok {
		out.Image = img
		reason = why
	} else if why != "" {
		reason = why
	}

	if strings.TrimSpace(override.Image) != "" {
		out.Image = override.Image
		reason = "operator override"
	}
	if override.CPUs > 0 {
		out.CPUs = override.CPUs
	}
	if override.MemoryMB > 0 {
		out.MemoryMB = override.MemoryMB
	}
	return out, reason
}

// devcontainerImage reads .devcontainer/devcontainer.json. The bool is
// false when no usable image was found; the string always explains what
// happened, so the UI can tell the operator why they got the default.
func devcontainerImage(projectDir string) (image, reason string, ok bool) {
	// The checkout is the agent's own working directory, so both the
	// .devcontainer directory and the file in it are agent-controlled: a
	// symlink at either must not turn this read into a read of an arbitrary
	// file on the host. The size is bounded too, because the file is parsed in
	// memory and a devcontainer.json is small.
	dir := filepath.Join(projectDir, ".devcontainer")
	if dfi, err := os.Lstat(dir); err != nil || !dfi.IsDir() {
		return "", "", false
	}
	path := filepath.Join(dir, "devcontainer.json")
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() || fi.Size() > maxRepoTemplateBytes {
		return "", "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}

	var dc devcontainer
	if err := json.Unmarshal(data, &dc); err != nil {
		// devcontainer.json is conventionally JSONC. Retry without
		// line comments before giving up.
		if err2 := json.Unmarshal(stripLineComments(data), &dc); err2 != nil {
			return "", "devcontainer.json is not parseable; using default image", false
		}
	}
	if strings.TrimSpace(dc.Image) != "" {
		return dc.Image, "devcontainer.json image", true
	}
	if len(dc.Build) > 0 {
		return "", "devcontainer.json builds from a Dockerfile, which is unsupported; using default image", false
	}
	return "", "devcontainer.json declares no image; using default image", false
}

// stripLineComments removes // comments that start outside a string
// literal. It handles the common JSONC case; block comments and
// trailing commas are not supported and fall through to the default.
func stripLineComments(data []byte) []byte {
	var out []byte
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		ch := data[i]
		switch {
		case escaped:
			escaped = false
		case ch == '\\' && inString:
			escaped = true
		case ch == '"':
			inString = !inString
		case !inString && ch == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
			continue
		}
		out = append(out, ch)
	}
	return out
}

// String renders the profile for logs and the fleet UI.
func (p RuntimeProfile) String() string {
	return fmt.Sprintf("%s (%.3g cpu, %d MiB)", p.Image, p.CPUs, p.MemoryMB)
}
