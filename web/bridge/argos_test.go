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
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseArgosProject(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    argosProject
		wantErr bool
	}{
		{
			name: "hosted",
			in:   "https://app.argos-ci.com/team/site",
			want: argosProject{Site: "https://app.argos-ci.com", API: "https://api.argos-ci.com/v2", Path: "team/site"},
		},
		{
			name: "self-hosted",
			in:   "https://argos.example.com/team/site",
			want: argosProject{Site: "https://argos.example.com", API: "https://argos.example.com/v2", Path: "team/site"},
		},
		{
			name: "trailing slash",
			in:   "https://app.argos-ci.com/team/site/",
			want: argosProject{Site: "https://app.argos-ci.com", API: "https://api.argos-ci.com/v2", Path: "team/site"},
		},
		{name: "http", in: "http://app.argos-ci.com/team/site", wantErr: true},
		{name: "build address", in: "https://app.argos-ci.com/team/site/builds/12", wantErr: true},
		{name: "one segment", in: "https://app.argos-ci.com/team", wantErr: true},
		{name: "user", in: "https://me@app.argos-ci.com/team/site", wantErr: true},
		{name: "query", in: "https://app.argos-ci.com/team/site?x=1", wantErr: true},
		{name: "fragment", in: "https://app.argos-ci.com/team/site#x", wantErr: true},
		{name: "empty", in: "", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArgosProject(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseArgosProject(%q) = %+v, want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseArgosProject(%q) = %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("parseArgosProject(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func testArgosClient(t *testing.T, handler http.HandlerFunc) *argosClient {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return &argosClient{
		project: argosProject{Site: "https://app.argos-ci.com", API: s.URL + "/v2", Path: "team/site"},
		token:   "secret-token",
		http:    s.Client(),
	}
}

func TestArgosBuild(t *testing.T) {
	var status string
	var base any
	c := testArgosClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/projects/team/site/builds/12" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		fmt.Fprintf(w, `{"head":{"sha":"abc"},"base":%s,"status":%q}`, argosJSON(base), status)
	})

	status, base = "finished", map[string]string{"sha": "base1"}
	b, err := c.build(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if b.Number != 12 || b.HeadSHA != "abc" || b.BaseSHA != "base1" || b.Status != "finished" || !b.finished() || b.broken() {
		t.Fatalf("build = %+v", b)
	}

	status, base = "progress", nil
	b, err = c.build(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if b.finished() || b.BaseSHA != "" {
		t.Fatalf("build = %+v, want in progress with no base", b)
	}
	if b.broken() {
		t.Fatal("progress build reported broken")
	}
	for _, s := range []string{"error", "aborted", "expired"} {
		if !(argosBuild{Status: s}).broken() {
			t.Errorf("status %q is not broken", s)
		}
	}
}

func argosJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestArgosDiffsReadsEveryPage(t *testing.T) {
	all := make([]map[string]any, 0, 105)
	for i := 0; i < 105; i++ {
		all = append(all, map[string]any{
			"name":   fmt.Sprintf("story-%03d mode-[hd].png", i),
			"status": "changed",
			"head":   map[string]any{"url": fmt.Sprintf("http://127.0.0.1/p/%d.png", i)},
		})
	}
	c := testArgosClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/projects/team/site/builds/7/diffs" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("perPage") != "100" {
			t.Errorf("perPage = %q", r.URL.Query().Get("perPage"))
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		start := (page - 1) * 100
		end := start + 100
		if start > len(all) {
			start = len(all)
		}
		if end > len(all) {
			end = len(all)
		}
		raw, _ := json.Marshal(map[string]any{
			"results":  all[start:end],
			"pageInfo": map[string]any{"total": len(all), "page": page, "perPage": 100},
		})
		_, _ = w.Write(raw)
	})
	got, err := c.diffs(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 105 {
		t.Fatalf("diffs = %d, want 105", len(got))
	}
	if got[0].Story != "story-000" || got[104].Story != "story-104" {
		t.Fatalf("stories = %q .. %q", got[0].Story, got[104].Story)
	}
}

func TestArgosDiffsKeepsChangedAndAdded(t *testing.T) {
	c := testArgosTestRaw(t, `{"results":[
		{"name":"home--day mode-[md].png","status":"changed","score":0.7,"base":{"url":"https://b/1.png"},"head":{"url":"https://b/2.png","metadata":{"story":{"id":"story-1"}}}},
		{"name":"home--night mode-[md].png","status":"added","base":null,"head":{"url":"https://b/3.png"}},
		{"name":"home--gone.png","status":"removed","base":{"url":"https://b/4.png"},"head":{"url":"https://b/5.png"}},
		{"name":"unchanged.png","status":"unchanged","head":{"url":"https://b/6.png"}},
		{"name":"nourl.png","status":"changed","head":{}}
	]}`)
	got, err := c.diffs(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("diffs = %+v, want 2", got)
	}
	if got[0].Story != "story-1" || got[0].Status != "changed" || got[0].Score != 0.7 || got[0].Before != "https://b/1.png" || got[0].After != "https://b/2.png" {
		t.Fatalf("changed diff = %+v", got[0])
	}
	if got[1].Story != "home--night" || got[1].Status != "added" || got[1].Before != "" || got[1].After != "https://b/3.png" {
		t.Fatalf("added diff = %+v", got[1])
	}
}

// TestArgosDiffsReadsEveryKnownList: Argos answers with "results"; the other
// shapes are read as they always were, and an empty list is a build in which
// nothing changed.
func TestArgosDiffsReadsEveryKnownList(t *testing.T) {
	const one = `[{"name":"home.png","status":"changed","head":{"url":"https://b/1.png"}}]`
	for body, want := range map[string]int{
		`{"results":` + one + `,"pageInfo":{"total":1,"page":1,"perPage":100}}`: 1,
		`{"diffs":` + one + `}`: 1,
		`{"data":` + one + `}`:  1,
		one:                     1,
		`{"results":[],"pageInfo":{"total":0,"page":1,"perPage":100}}`: 0,
	} {
		got, err := testArgosTestRaw(t, body).diffs(context.Background(), 3)
		if err != nil || len(got) != want {
			t.Errorf("%s: diffs = %+v, %v, want %d", body, got, err, want)
		}
	}
}

// TestArgosDiffsRefusesAnAnswerWithoutAList: an answer in a shape Marshal does
// not know is an error, never a build in which nothing changed.
func TestArgosDiffsRefusesAnAnswerWithoutAList(t *testing.T) {
	for _, body := range []string{`{}`, `{"screens":[{"status":"changed"}]}`, `{"results":null}`} {
		if got, err := testArgosTestRaw(t, body).diffs(context.Background(), 3); err == nil {
			t.Errorf("%s: diffs = %+v, want an error", body, got)
		}
	}
}

func testArgosTestRaw(t *testing.T, body string) *argosClient {
	t.Helper()
	return testArgosClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	})
}

func TestArgosStoryFromName(t *testing.T) {
	cases := map[string]string{
		"home--day mode-[hd].png":   "home--day",
		"home--day.png":             "home--day",
		"pages/cards mode-[md].jpg": "cards",
		"plain":                     "plain",
	}
	for in, want := range cases {
		if got := argosStoryFromName(in); got != want {
			t.Errorf("argosStoryFromName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestArgosRefusedToken(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		c := testArgosClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		})
		_, err := c.build(context.Background(), 1)
		if !errors.Is(err, errArgosRefused) {
			t.Errorf("status %d: err = %v, want errArgosRefused", code, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-token") {
			t.Errorf("error carries the token: %v", err)
		}
	}
}

func TestArgosPictureSendsNoToken(t *testing.T) {
	var gotAuth string
	png := append([]byte("\x89PNG\r\n\x1a\n"), []byte("picture-bytes")...)
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write(png)
	}))
	defer imageServer.Close()
	c := testArgosClient(t, func(w http.ResponseWriter, r *http.Request) {})
	dir := t.TempDir()
	path, sha, err := c.picture(context.Background(), imageServer.URL+"/p.png", dir)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "" {
		t.Fatalf("picture request carried authorization %q", gotAuth)
	}
	sum := sha256.Sum256(png)
	wantSum := hex.EncodeToString(sum[:])
	if sha != wantSum {
		t.Fatalf("sha = %s, want %s", sha, wantSum)
	}
	if path != dir+"/"+wantSum {
		t.Fatalf("path = %s", path)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(png) {
		t.Fatalf("saved picture = %q, %v", got, err)
	}
	// A non-loopback http address is refused.
	if _, _, err := c.picture(context.Background(), "http://example.com/p.png", dir); err == nil {
		t.Fatal("http non-loopback address was accepted")
	}
}

func TestArgosPictureLimits(t *testing.T) {
	pngHeader := []byte("\x89PNG\r\n\x1a\n")
	big := append(append([]byte{}, pngHeader...), make([]byte, argosPictureLimit)...)
	var body []byte
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer s.Close()
	c := &argosClient{project: argosProject{Path: "team/site"}, http: s.Client()}

	body = big
	if _, _, err := c.picture(context.Background(), s.URL+"/big.png", t.TempDir()); err == nil {
		t.Fatal("oversize picture was accepted")
	}

	body = []byte("not an image")
	if _, _, err := c.picture(context.Background(), s.URL+"/x.png", t.TempDir()); err == nil {
		t.Fatal("non-picture bytes were accepted")
	}
}

func TestArgosBuildNumberFromCheckLink(t *testing.T) {
	p, err := parseArgosProject("https://app.argos-ci.com/team/site")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		link string
		want int
		ok   bool
	}{
		{"https://app.argos-ci.com/team/site/builds/42", 42, true},
		{"https://app.argos-ci.com/other/site/builds/42", 0, false},
		{"https://argos.example.com/team/site/builds/42", 0, false},
		{"https://app.argos-ci.com/team/site/builds/", 0, false},
		{"https://app.argos-ci.com/team/site/builds/abc", 0, false},
		{"https://app.argos-ci.com/team/site", 0, false},
	}
	for _, tc := range cases {
		got, ok := p.buildNumber(tc.link)
		if ok != tc.ok || got != tc.want {
			t.Errorf("buildNumber(%q) = (%d, %v), want (%d, %v)", tc.link, got, ok, tc.want, tc.ok)
		}
	}
}

func TestArgosRequestTimesOut(t *testing.T) {
	// A server that never answers must not hang the review forever: the
	// request carries its own deadline.
	c := testArgosClient(t, func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.build(ctx, 1); err == nil {
		t.Fatal("a hanging Argos answered without error")
	}
}
