package skills

import (
	"reflect"
	"testing"
)

func TestScanSkillTokens(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []SkillToken
	}{
		{"whole input", ":tdd", []SkillToken{{Name: "tdd", Start: 0, End: 4}}},
		{"after a space", "use :tdd here", []SkillToken{{Name: "tdd", Start: 4, End: 8}}},
		{"after a newline", "\n:tdd", []SkillToken{{Name: "tdd", Start: 1, End: 5}}},
		{"url is not a token", "http://x", nil},
		{"time is not a token", "12:30", nil},
		{"lone colon is not a token", "note: foo", nil},
		{"two tokens in order", "a :tdd b :review c", []SkillToken{
			{Name: "tdd", Start: 2, End: 6},
			{Name: "review", Start: 9, End: 16},
		}},
		{"punctuation ends the name", ":tdd.", []SkillToken{{Name: "tdd", Start: 0, End: 4}}},
		{"backslash escapes the colon", `\:tdd`, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ScanSkillTokens(tc.text)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ScanSkillTokens(%q) = %+v, want %+v", tc.text, got, tc.want)
			}
		})
	}
}

func TestLooksLikeSkillName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"tdd", true},
		{"marshal-writing-plans", true},
		{"a1", true},
		{"D", false},
		{"a", false},
		{"100", false},
		{":", false},
		{")", false},
		{"Tdd", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := LooksLikeSkillName(tc.name); got != tc.want {
				t.Fatalf("LooksLikeSkillName(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestCutSkillTokens(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{"middle", "use :tdd here", "use here"},
		{"leading", ":tdd use", "use"},
		{"trailing", "use :tdd", "use"},
		{"only", ":tdd", ""},
		{"across newlines", "a\n:tdd\nb", "a\n\nb"},
		{"two adjacent", ":tdd :review", ""},
		{"punctuation kept", "use :tdd.", "use."},
		{"single escape", `\:tdd`, ":tdd"},
		{"double escape", `\\:tdd`, `\:tdd`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drop := ScanSkillTokens(tc.text)
			if got := CutSkillTokens(tc.text, drop); got != tc.want {
				t.Fatalf("CutSkillTokens(%q, %+v) = %q, want %q", tc.text, drop, got, tc.want)
			}
		})
	}
	t.Run("no drops unescapes", func(t *testing.T) {
		if got, want := CutSkillTokens(`\:tdd`, nil), ":tdd"; got != want {
			t.Fatalf("CutSkillTokens = %q, want %q", got, want)
		}
	})
}
