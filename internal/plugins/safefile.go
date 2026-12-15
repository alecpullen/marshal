package plugins

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// maxPluginFileBytes bounds one plugin file read. Plugin content is markdown
// and TOML — kilobytes in practice — so 4 MiB is generous while keeping a
// corrupt or hostile store from exhausting memory.
const maxPluginFileBytes = 4 << 20

// readPluginFile reads one file relative to a plugin directory, refusing a
// path that leaves that directory and refusing a symlink. A missing file
// reports fs.ErrNotExist so callers can treat it as optional.
//
// os.OpenRoot does the confinement: the kernel-level open cannot climb out of
// the plugin directory, so a store entry that is itself a symlink, or an
// intermediate component that is, is refused rather than followed. The extra
// Lstat makes the rule explicit for a link that stays inside the directory:
// the loader reads the content the author shipped, never something it points
// at (HashDir refuses links for the same reason).
func readPluginFile(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink, which a plugin may not contain", filepath.Join(dir, name))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Join(dir, name))
	}

	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxPluginFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPluginFileBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", filepath.Join(dir, name), maxPluginFileBytes)
	}
	return data, nil
}

// readPluginDir lists one directory relative to a plugin directory, sorted by
// name. The listing goes through os.OpenRoot for the same confinement
// readPluginFile has, so a symlinked skills/ or commands/ directory cannot
// pull entries from outside the plugin.
func readPluginDir(dir, name string) ([]os.DirEntry, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink, which a plugin may not contain", filepath.Join(dir, name))
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", filepath.Join(dir, name))
	}

	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}
