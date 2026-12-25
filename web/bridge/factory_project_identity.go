package bridge

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// factoryProjectIdentity is what a client may be told a project is: never a
// path, and never a remote's own URL, which may carry a credential.
type factoryProjectIdentity struct {
	Name       string // the last element of the project's root
	Repository string // "host/owner/repo" of its origin remote, or ""
}

// factoryRemoteTimeout bounds the git read of a project's origin remote, so a
// slow or hung repository cannot hold a listing open.
const factoryRemoteTimeout = 2 * time.Second

// factoryProjectIdentityOf reads root's identity. A project with no origin
// remote, or whose remote cannot be read within factoryRemoteTimeout, answers
// its name alone.
func (s *Server) factoryProjectIdentityOf(ctx context.Context, root string) factoryProjectIdentity {
	root = strings.TrimSpace(root)
	if root == "" {
		return factoryProjectIdentity{}
	}
	identity := factoryProjectIdentity{Name: filepath.Base(filepath.Clean(root))}
	if s == nil || s.fleet == nil || s.fleet.git == nil {
		return identity
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, factoryRemoteTimeout)
	defer cancel()
	out, err := s.fleet.git.runCtx(ctx, root, Credential{}, "remote", "get-url", "origin")
	if err != nil {
		return identity
	}
	if name, ok := factoryRemoteName(string(out)); ok {
		identity.Repository = name
	}
	return identity
}

// connectedRepo is the connected repository a project's origin names, and
// whether there is one.
func (s *Server) connectedRepo(ctx context.Context, root string) (Repo, bool) {
	root = strings.TrimSpace(root)
	if root == "" || s == nil || s.fleet == nil || s.fleet.ws == nil || s.fleet.git == nil {
		return Repo{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, factoryRemoteTimeout)
	defer cancel()
	out, err := s.fleet.git.runCtx(ctx, root, Credential{}, "remote", "get-url", "origin")
	if err != nil {
		return Repo{}, false
	}
	name, ok := factoryRemoteName(string(out))
	if !ok {
		return Repo{}, false
	}
	var found Repo
	have := false
	for _, repo := range s.fleet.ws.Repos() {
		if strings.TrimSpace(repo.Forge) == "" {
			continue
		}
		repoName, ok := factoryRemoteName(repo.URL)
		if !ok || !strings.EqualFold(name, repoName) {
			continue
		}
		if !have || repo.ID < found.ID {
			found = repo
			have = true
		}
	}
	return found, have
}

// factoryRemoteName answers "host/owner/repo" for an HTTPS or SSH remote URL,
// with the host in lower case and without a user, password, port or ".git".
// ok is false for a local path and for anything it cannot read.
func factoryRemoteName(remoteURL string) (name string, ok bool) {
	remoteURL = strings.TrimSpace(remoteURL)
	if remoteURL == "" {
		return "", false
	}

	host := ""
	if !strings.Contains(remoteURL, "://") {
		// scp-like: [user@]host:owner/repo[.git]. A local path has no colon.
		colon := strings.Index(remoteURL, ":")
		if colon < 0 {
			return "", false
		}
		hostPart := remoteURL[:colon]
		if strings.Contains(hostPart, "/") {
			return "", false
		}
		if at := strings.LastIndex(hostPart, "@"); at >= 0 {
			hostPart = hostPart[at+1:]
		}
		host = hostPart
	} else {
		u, err := url.Parse(remoteURL)
		if err != nil {
			return "", false
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http", "ssh", "git":
		default:
			// file:// and anything else is not a remote this may report.
			return "", false
		}
		host = u.Hostname()
	}
	host = strings.ToLower(host)
	if host == "" {
		return "", false
	}
	owner, repo, err := parseOwnerRepo(remoteURL)
	if err != nil {
		return "", false
	}
	return host + "/" + owner + "/" + repo, true
}
