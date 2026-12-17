package acp

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"marshal/internal/acpwire"
)

// TestConfigCreateProviderIsOneWriteAndSanitized pins the create-only ACP
// method: one user-config write saves the profile, key and headers together;
// the answer exposes header names but neither the key nor header values; a
// second create is a provider_exists conflict that leaves the first intact.
func TestConfigCreateProviderIsOneWriteAndSanitized(t *testing.T) {
	m := newConfigTestManager(t)
	const key = "sk-very-secret-value"
	const headerValue = "slot-secret-value"
	cfgCall(t, m.CreateProvider, `{"name":"opencode","type":"openai_compatible","baseUrl":"https://opencode.ai/zen/v1","apiKey":"`+key+`","toolCalling":true,"headers":{"X-Wait-For-Slot":"`+headerValue+`"}}`)

	// One write on disk, carrying the profile, the key and the headers.
	raw, err := os.ReadFile(m.path())
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	text := string(raw)
	for _, want := range []string{"opencode", "https://opencode.ai/zen/v1", key, "X-Wait-For-Slot", headerValue} {
		if !strings.Contains(text, want) {
			t.Errorf("config file is missing %q:\n%s", want, text)
		}
	}

	res := cfgGet(t, m)
	pv, ok := res.Providers["opencode"]
	if !ok || pv.BaseURL != "https://opencode.ai/zen/v1" || !pv.HasKey || pv.KeySource != "config" {
		t.Fatalf("provider = %+v", pv)
	}
	if len(pv.HeaderNames) != 1 || pv.HeaderNames[0] != "X-Wait-For-Slot" {
		t.Fatalf("header names = %v", pv.HeaderNames)
	}
	view, _ := json.Marshal(res)
	if strings.Contains(string(view), key) || strings.Contains(string(view), headerValue) {
		t.Fatalf("the view leaked a secret: %s", view)
	}
	if strings.Contains(strings.ToLower(string(view)), `"headers"`) {
		t.Fatalf("the view carries header values: %s", view)
	}

	// A duplicate name is a conflict and leaves the existing provider as it
	// was, key and headers included.
	conflictErr := cfgErr(t, m.CreateProvider, `{"name":"opencode","type":"openai_compatible","baseUrl":"https://other.example/v1","apiKey":"sk-other"}`)
	var rpc *jsonRPCError
	if !errors.As(conflictErr, &rpc) {
		t.Fatalf("err = %v", conflictErr)
	}
	if strings.Contains(rpc.Message, "sk-") || strings.Contains(string(rpc.Data), "sk-other") ||
		strings.Contains(string(rpc.Data), key) {
		t.Fatalf("the refusal leaked a secret: %q %s", rpc.Message, rpc.Data)
	}
	var wire acpwire.Error
	if err := json.Unmarshal(rpc.Data, &wire); err != nil || wire.Code != acpwire.CodeProviderExists {
		t.Fatalf("refusal data = %s (%v)", rpc.Data, err)
	}
	pv = cfgGet(t, m).Providers["opencode"]
	if pv.BaseURL != "https://opencode.ai/zen/v1" || !pv.HasKey || len(pv.HeaderNames) != 1 {
		t.Fatalf("the conflict changed the provider: %+v", pv)
	}
}

// TestConfigSetProvidersKeepsHeadersWhenOmitted pins the older-client patch:
// a set_providers entry that does not model headers keeps the stored map.
func TestConfigSetProvidersKeepsHeadersWhenOmitted(t *testing.T) {
	m := newConfigTestManager(t)
	const key = "sk-very-secret-value"
	const headerValue = "slot-secret-value"
	cfgCall(t, m.CreateProvider, `{"name":"opencode","type":"openai_compatible","baseUrl":"https://opencode.ai/zen/v1","apiKey":"`+key+`","headers":{"X-Wait-For-Slot":"`+headerValue+`"}}`)

	// A patch that does not name headers keeps them; the key is untouched
	// by a set_providers entry without one.
	cfgCall(t, m.SetProviders, `{"providers":{"opencode":{"toolCalling":true}}}`)
	pv := cfgGet(t, m).Providers["opencode"]
	if len(pv.HeaderNames) != 1 || pv.HeaderNames[0] != "X-Wait-For-Slot" || !pv.HasKey {
		t.Fatalf("provider = %+v", pv)
	}
	raw, _ := os.ReadFile(m.path())
	if !strings.Contains(string(raw), headerValue) {
		t.Fatalf("the stored header was dropped:\n%s", raw)
	}

	// An explicit empty map clears them.
	cfgCall(t, m.SetProviders, `{"providers":{"opencode":{"headers":{}}}}`)
	if pv := cfgGet(t, m).Providers["opencode"]; len(pv.HeaderNames) != 0 {
		t.Fatalf("headers were not cleared: %+v", pv)
	}
}

func TestConfigCreateProviderValidates(t *testing.T) {
	m := newConfigTestManager(t)
	for _, params := range []string{
		`{}`,
		`{"name":"x","type":"nonsense"}`,
		`{"name":"x","type":"anthropic","baseUrl":"https://api.anthropic.com"}`,
		`{"name":"x","type":"openai_compatible","baseUrl":"https://x/v1","headers":{"Authorization":"Bearer x"}}`,
		`{"name":"x","type":"openai_compatible","baseUrl":"https://x/v1","headers":{"X-Ok":"a\nb"}}`,
		`{"name":"x","type":"openai_compatible","baseUrl":"https://x/v1","headers":{"X-Ok":"a","x-ok":"b"}}`,
		`{"name":"x","type":"openai_compatible","baseUrl":"https://user:pass@x/v1"}`,
	} {
		err := cfgErr(t, m.CreateProvider, params)
		if strings.Contains(err.Error(), "sk-") {
			t.Errorf("the refusal leaked a key: %v", err)
		}
		if strings.Contains(err.Error(), "user:pass") || strings.Contains(err.Error(), "pass@") {
			t.Errorf("the refusal leaked the URL credentials: %v", err)
		}
	}
	if len(cfgGet(t, m).Providers) != 0 {
		t.Fatal("a rejected create persisted a provider")
	}
}
