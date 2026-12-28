package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// argosProject is where one Argos project's page and API are.
type argosProject struct {
	Site string // scheme://host, no trailing slash
	API  string // the API root, such as https://api.argos-ci.com/v2
	Path string // "owner/project"
}

// parseArgosProject reads a project's page address. The API of
// https://app.argos-ci.com is https://api.argos-ci.com/v2; any other site's is
// <site>/v2. It accepts only an https address with exactly two path segments,
// and no user, query or fragment.
func parseArgosProject(raw string) (argosProject, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return argosProject{}, fmt.Errorf("not a project address")
	}
	if u.Scheme != "https" || u.Host == "" {
		return argosProject{}, fmt.Errorf("must be an https project address")
	}
	if u.User != nil {
		return argosProject{}, fmt.Errorf("must not name a user")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return argosProject{}, fmt.Errorf("must not carry a query or fragment")
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	path = strings.TrimPrefix(path, "/")
	segments := strings.Split(path, "/")
	if len(segments) != 2 || segments[0] == "" || segments[1] == "" {
		return argosProject{}, fmt.Errorf("must name a project as <owner>/<project>")
	}
	for _, seg := range segments {
		if seg == "." || seg == ".." {
			return argosProject{}, fmt.Errorf("must name a project as <owner>/<project>")
		}
	}
	site := "https://" + strings.ToLower(u.Host)
	api := site + "/v2"
	if strings.EqualFold(u.Hostname(), "app.argos-ci.com") {
		api = "https://api.argos-ci.com/v2"
	}
	return argosProject{Site: site, API: api, Path: segments[0] + "/" + segments[1]}, nil
}

// buildNumber reads the build a check's link names, when the link is a build
// of this project on this site.
func (p argosProject) buildNumber(checkURL string) (int, bool) {
	u, err := url.Parse(strings.TrimSpace(checkURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return 0, false
	}
	if !strings.EqualFold("https://"+u.Host, p.Site) {
		return 0, false
	}
	prefix := "/" + p.Path + "/builds/"
	if !strings.HasPrefix(u.EscapedPath(), prefix) {
		return 0, false
	}
	rest := strings.TrimPrefix(u.EscapedPath(), prefix)
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" || strings.Contains(rest, "/") {
		return 0, false
	}
	number, err := strconv.Atoi(rest)
	if err != nil || number <= 0 {
		return 0, false
	}
	return number, true
}

// argosBuild is one Argos build's state.
type argosBuild struct {
	Number           int
	HeadSHA, BaseSHA string // BaseSHA is empty when the build has no reference
	Status           string
}

// finished reports whether Argos is done with the build: any status but
// "pending" and "progress".
func (b argosBuild) finished() bool {
	return b.Status != "pending" && b.Status != "progress"
}

// broken reports whether the build ended without all its pictures: "error",
// "aborted" or "expired".
func (b argosBuild) broken() bool {
	switch b.Status {
	case "error", "aborted", "expired":
		return true
	}
	return false
}

// argosDiff is one changed or added screen of a build.
type argosDiff struct {
	Name   string // the picture's file name
	Story  string // the story it shows: metadata.story.id, else Name without its " mode-[…]" part
	Status string // "changed" or "added"
	Score  float64
	Before string // picture address, empty for an added screen
	After  string
}

// errArgosRefused is an answer of 401, 403 or 404: a wrong token or project.
var errArgosRefused = errors.New("Argos refused the token or does not know this project")

// argosClient reads one Argos project.
type argosClient struct {
	project argosProject
	token   string
	http    *http.Client
}

// argosAnswerLimit bounds one API answer.
const argosAnswerLimit = 8 << 20

// argosRequestTimeout bounds one API or picture request.
const argosRequestTimeout = 30 * time.Second

// argosPageLimit bounds how many pages of diffs are read.
const argosPageLimit = 50

// argosPictureLimit bounds one picture's bytes.
const argosPictureLimit = 10 << 20

// client is the HTTP client to use: the given one, or a default that does not
// carry the token to another host on a redirect and gives each request its own
// deadline.
func (c *argosClient) client() *http.Client {
	if c.http != nil {
		return c.http
	}
	return &http.Client{Timeout: argosRequestTimeout, CheckRedirect: argosNoCrossHostRedirect}
}

func argosNoCrossHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return http.ErrUseLastResponse
	}
	if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		return http.ErrUseLastResponse
	}
	return nil
}

func (c *argosClient) buildURL(number int, diffs bool) string {
	// Path holds the already-escaped "owner/project" segments parseArgosProject
	// read from the project's page address, so escape them no further.
	u := c.project.API + "/projects/" + c.project.Path + "/builds/" + strconv.Itoa(number)
	if diffs {
		return u + "/diffs"
	}
	return u
}

// get sends one API request with the token and returns the bounded body.
func (c *argosClient) get(ctx context.Context, address string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, argosRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("Argos request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("Argos request failed: %v", argosRedact(err, c.token))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return nil, errArgosRefused
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Argos answered HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, argosAnswerLimit+1))
	if err != nil {
		return nil, fmt.Errorf("Argos answer could not be read: %v", argosRedact(err, c.token))
	}
	if len(raw) > argosAnswerLimit {
		return nil, fmt.Errorf("Argos answer is larger than %d bytes", argosAnswerLimit)
	}
	return raw, nil
}

// argosRedact removes the token from an error message, should a transport
// error carry the request it made.
func argosRedact(err error, token string) string {
	msg := err.Error()
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "[token]")
	}
	return msg
}

// build reads one build's state.
func (c *argosClient) build(ctx context.Context, number int) (argosBuild, error) {
	raw, err := c.get(ctx, c.buildURL(number, false))
	if err != nil {
		return argosBuild{}, err
	}
	var v struct {
		Head *struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base *struct {
			SHA string `json:"sha"`
		} `json:"base"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return argosBuild{}, fmt.Errorf("Argos build answer could not be read: %v", err)
	}
	b := argosBuild{Number: number, Status: v.Status}
	if v.Head != nil {
		b.HeadSHA = v.Head.SHA
	}
	if v.Base != nil {
		b.BaseSHA = v.Base.SHA
	}
	return b, nil
}

// diffs reads every changed and added screen, across all pages.
func (c *argosClient) diffs(ctx context.Context, number int) ([]argosDiff, error) {
	var out []argosDiff
	for page := 1; page <= argosPageLimit; page++ {
		address := c.buildURL(number, true) + "?page=" + strconv.Itoa(page) + "&perPage=100"
		raw, err := c.get(ctx, address)
		if err != nil {
			return nil, err
		}
		items, err := decodeArgosDiffs(raw)
		if err != nil {
			return nil, err
		}
		for _, r := range items {
			diff, keep := argosDiffFromRaw(r)
			if keep {
				out = append(out, diff)
			}
		}
		if len(items) < 100 {
			break
		}
	}
	return out, nil
}

// decodeArgosDiffs reads one page of diffs: Argos answers with them under
// "results", and "diffs", "data" and a bare array are read too. An answer that
// holds none of these is an error, so a changed answer never reads as a build
// in which nothing changed.
func decodeArgosDiffs(raw []byte) ([]json.RawMessage, error) {
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, fmt.Errorf("Argos diffs answer could not be read: %v", err)
		}
		return items, nil
	}
	var envelope struct {
		Results []json.RawMessage `json:"results"`
		Diffs   []json.RawMessage `json:"diffs"`
		Data    []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("Argos diffs answer could not be read: %v", err)
	}
	for _, items := range [][]json.RawMessage{envelope.Results, envelope.Diffs, envelope.Data} {
		if items != nil {
			return items, nil
		}
	}
	return nil, errors.New("Argos diffs answer holds no list of screens")
}

// argosDiffFromRaw turns one Argos diff into the shape the review reads,
// keeping only changed and added screens that have a picture to look at.
func argosDiffFromRaw(raw json.RawMessage) (argosDiff, bool) {
	var v struct {
		Name   string  `json:"name"`
		Status string  `json:"status"`
		Score  float64 `json:"score"`
		Base   *struct {
			URL string `json:"url"`
		} `json:"base"`
		Head *struct {
			URL      string `json:"url"`
			Metadata struct {
				Story struct {
					ID string `json:"id"`
				} `json:"story"`
			} `json:"metadata"`
		} `json:"head"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return argosDiff{}, false
	}
	if v.Status != "changed" && v.Status != "added" {
		return argosDiff{}, false
	}
	if v.Head == nil || v.Head.URL == "" {
		return argosDiff{}, false
	}
	d := argosDiff{
		Name:   v.Name,
		Status: v.Status,
		Score:  v.Score,
		After:  v.Head.URL,
		Story:  v.Head.Metadata.Story.ID,
	}
	if v.Base != nil {
		d.Before = v.Base.URL
	}
	if strings.TrimSpace(d.Story) == "" {
		d.Story = argosStoryFromName(v.Name)
	}
	return d, true
}

// argosStoryFromName reads a story name from a picture's file name: the name
// without its extension and without its " mode-[…]" part.
func argosStoryFromName(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if ext := filepath.Ext(base); ext != "" && ext != base {
		base = strings.TrimSuffix(base, ext)
	}
	if i := strings.Index(base, " mode-["); i >= 0 {
		base = base[:i]
	}
	return strings.TrimSpace(base)
}

// picture downloads one picture into dir and returns its path. It never sends
// the token, takes PNG, JPEG or WebP of at most 10 MiB, and names the file by
// the SHA-256 of its bytes.
func (c *argosClient) picture(ctx context.Context, address, dir string) (path, sha string, err error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return "", "", fmt.Errorf("Argos picture address is not readable")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && argosLoopback(u.Hostname())) {
		return "", "", fmt.Errorf("Argos picture address must be https")
	}
	ctx, cancel := context.WithTimeout(ctx, argosRequestTimeout)
	defer cancel()
	// The picture request carries no Authorization header: the picture address
	// is a storage host, not the API, and must never see the project token.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", fmt.Errorf("Argos picture request: %v", err)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return "", "", fmt.Errorf("Argos picture request failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("Argos picture answered HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, argosPictureLimit+1))
	if err != nil {
		return "", "", fmt.Errorf("Argos picture could not be read: %v", err)
	}
	if len(data) > argosPictureLimit {
		return "", "", fmt.Errorf("Argos picture is larger than %d bytes", argosPictureLimit)
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/webp":
	default:
		return "", "", fmt.Errorf("Argos picture is not PNG, JPEG or WebP")
	}
	sum := sha256.Sum256(data)
	sha = hex.EncodeToString(sum[:])
	path = filepath.Join(dir, sha)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", "", fmt.Errorf("Argos picture could not be saved: %v", err)
	}
	return path, sha, nil
}

func argosLoopback(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return false
}
