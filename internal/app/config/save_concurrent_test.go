package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestSaveUserConfigValueAndProvidersConcurrent: the user config is one file
// that every writer rebuilds whole, so a single-key save and a section save
// running at the same time must not lose one another's update. Without the
// shared write lock one read-modify-write lands on a file the other has
// already replaced, and one of the two edits vanishes.
func TestSaveUserConfigValueAndProvidersConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	const rounds = 12
	var wg sync.WaitGroup
	errs := make(chan error, rounds*2)
	for i := 0; i < rounds; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := SaveUserConfigValue(path, "tools.shell.allow_network", true); err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			err := SaveUserConfigProviders(path, map[string]ProviderConfig{
				"local": {Type: "openai_compatible", BaseURL: "https://example.invalid/v1"},
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent save: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read user config: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "allow_network = true") {
		t.Errorf("the single-key save was lost:\n%s", got)
	}
	if !strings.Contains(got, "[providers.local]") {
		t.Errorf("the section save was lost:\n%s", got)
	}
}
