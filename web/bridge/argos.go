package bridge

import (
	"fmt"
	"net/url"
	"strings"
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
	site := "https://" + u.Host
	api := site + "/v2"
	if strings.EqualFold(u.Hostname(), "app.argos-ci.com") {
		api = "https://api.argos-ci.com/v2"
	}
	return argosProject{Site: site, API: api, Path: segments[0] + "/" + segments[1]}, nil
}
