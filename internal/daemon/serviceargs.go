package daemon

// The service arguments an installed unit passes webbridge (fast-restart R9).
//
// A restart — by activation through the stable launcher, or by re-executing the
// running build — starts the new process with the arguments the unit holds, not
// the arguments the retiring process was started with. That is what makes a
// flag an operator changed in the unit apply at the next deploy: without it the
// only way to apply one is a service-manager restart, which ends every agent.
//
// The unit is the service manager's own description of what to run, so it is
// read where it can be used and never guessed at: a unit that is absent,
// unreadable, not a managed generation unit, somebody else's, or carrying
// arguments the launcher refuses is an error the caller reports and falls back
// from. A restart never fails because of this.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InstalledServiceArgs answers the service arguments the unit installed for the
// daemon in dir passes webbridge: the webbridge path first, then its flags, as
// the service manager runs them.
//
// dir is the daemon's private directory, which is what names the instance. The
// caller usually knows only that — webbridge knows its socket, and its socket
// names its directory — so the unit is found by the launcher it starts rather
// than by an instance name looked up beside it. A unit that starts another
// daemon's launcher is therefore never used for this one.
//
// An error means the caller keeps the arguments the retiring process was
// started with, and says why. The reasons are Decision 2's: the unit cannot be
// read or parsed, it is not a managed generation unit (its program is not the
// launcher, or its subcommand is not launch-generation), it is for another
// instance, or its arguments fail the launcher's own check.
func InstalledServiceArgs(goos, home, dir string) ([]string, error) {
	launcher := LauncherPath(dir)
	m, err := newManagerInstance(goos, home, DefaultInstance)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(m.UnitDir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", m.UnitDir, err)
	}
	// A unit this package cannot read at all is remembered rather than
	// skipped: if no readable unit turns out to be this daemon's, the file
	// that could not be read is the likeliest reason, and naming it is what
	// makes the fallback actionable.
	var unreadable []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		// Only a file this package could have written is a candidate. That
		// keeps a unit of another program, and a unit named in a shape this
		// layout does not produce, out of the search.
		inst, ok := instanceFromUnitFile(goos, entry.Name())
		if !ok {
			continue
		}
		path := filepath.Join(m.UnitDir, entry.Name())
		argv, err := unitProgramArgs(goos, path)
		if err != nil {
			unreadable = append(unreadable, fmt.Sprintf("%s (%v)", path, err))
			continue
		}
		if len(argv) == 0 || filepath.Clean(argv[0]) != filepath.Clean(launcher) {
			// Another instance's unit, or one that starts webbridge directly.
			continue
		}
		return serviceArgsFromUnit(path, argv, inst, dir)
	}
	if len(unreadable) > 0 {
		return nil, fmt.Errorf("no installed unit starts %s; %s could not be read",
			launcher, strings.Join(unreadable, ", "))
	}
	return nil, fmt.Errorf("no installed unit starts %s; a managed install writes one (%s daemon install)",
		launcher, "marshal")
}

// serviceArgsFromUnit answers the arguments one managed generation unit runs
// webbridge with, and is where every refusal is named.
func serviceArgsFromUnit(path string, argv []string, inst Instance, dir string) ([]string, error) {
	if len(argv) < 3 || argv[1] != "daemon" || argv[2] != LaunchGenerationCommand {
		return nil, fmt.Errorf("%s is not a managed generation unit: its program does not run `daemon %s`", path, LaunchGenerationCommand)
	}
	entry, err := ParseLaunchGeneration(argv[2:])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if filepath.Clean(entry.Dir) != filepath.Clean(dir) {
		return nil, fmt.Errorf("%s starts the daemon in %s, not %s", path, entry.Dir, dir)
	}
	if entry.instance() != inst {
		return nil, fmt.Errorf("%s starts the daemon instance %q, not %q", path, entry.instance(), inst.String())
	}
	if len(entry.Args) == 0 {
		return nil, fmt.Errorf("%s carries no service arguments after --", path)
	}
	return entry.Args, nil
}
