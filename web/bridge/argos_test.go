package bridge

import "testing"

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
