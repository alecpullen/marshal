package bridge

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The disk floor (multi-host factory design H8): a host starts no new factory
// worker while the filesystem holding its state directory has less free space
// than the floor. The default is the larger of a tenth of that filesystem and
// five gibibytes, so a small host keeps a working margin in proportion to what
// it has and a large one keeps it in absolute terms.
//
// The floor is the one control that is the *host's* rather than the factory's:
// the same setting means different things on a 40 GB laptop and a 4 TB build
// box, and a person who knows the machine is the one who can say.
const (
	factoryDefaultDiskFloorShare = 10
	factoryDefaultDiskFloorMin   = 5 << 30
	// factoryDefaultCheckoutGrace is how long a closed or discarded item keeps
	// its workers' checkouts when the host sets no grace: a day, so a person
	// can still open the tree and see what a finished item left behind.
	factoryDefaultCheckoutGrace = 24 * time.Hour
	// factoryRetireRetry is how long a retirement that failed waits before it
	// is attempted again. A checkout that cannot be removed is a rare, usually
	// transient condition (a file still open, a permissions race with a stopped
	// child), and retrying it every pass would fill the journal with failures.
	factoryRetireRetry = 10 * time.Minute
)

// factoryDiskFloorSpec is a host's stored floor, before it is resolved against
// the filesystem it describes: a share of that filesystem, an absolute size, or
// neither — which is the default.
type factoryDiskFloorSpec struct {
	percent int
	bytes   int64
}

// factoryParseDiskFloor reads the stored form: "<n>%" for a share of the
// filesystem, or a byte count. An empty value is the default, and it is what a
// host that never set a floor holds.
func factoryParseDiskFloor(spec string) (factoryDiskFloorSpec, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return factoryDiskFloorSpec{}, nil
	}
	if share, ok := strings.CutSuffix(spec, "%"); ok {
		n, err := strconv.Atoi(strings.TrimSpace(share))
		if err != nil || n < 1 || n > 100 {
			return factoryDiskFloorSpec{}, fmt.Errorf("a share of the filesystem is a whole number from 1 to 100")
		}
		return factoryDiskFloorSpec{percent: n}, nil
	}
	n, err := strconv.ParseInt(spec, 10, 64)
	if err != nil || n < 0 {
		return factoryDiskFloorSpec{}, fmt.Errorf("write a byte count or a share such as 10%%")
	}
	return factoryDiskFloorSpec{bytes: n}, nil
}

// floor is the free space this spec holds a filesystem of totalBytes to. A host
// that set one gets what it set; a host that set none gets the default, which
// is the larger of a tenth of the filesystem and the absolute minimum.
func (s factoryDiskFloorSpec) floor(totalBytes int64) int64 {
	switch {
	case s.bytes > 0:
		return s.bytes
	case s.percent > 0:
		return totalBytes * int64(s.percent) / 100
	}
	def := totalBytes / factoryDefaultDiskFloorShare
	if def < factoryDefaultDiskFloorMin {
		return factoryDefaultDiskFloorMin
	}
	return def
}

// factoryDiskRoom is what the disk floor and the report are both read from: the
// free and total bytes of the filesystem holding the host's state directory.
// The second result is false on a host that cannot measure its own room, and
// then the floor holds nothing back — refusing every worker because a platform
// cannot answer a question is worse than starting one on a host whose operator
// can see its free space by other means.
type factoryDiskRoom struct {
	Free  int64
	Total int64
	Known bool
}

// factoryDiskRoom measures the host's room. The factory store lives inside the
// state directory, so the filesystem it is on is the one the floor describes.
func (c *FactoryController) factoryDiskRoom() factoryDiskRoom {
	if c == nil || c.store == nil {
		return factoryDiskRoom{}
	}
	free, total, ok := c.diskSpace(c.store.dir)
	if !ok {
		return factoryDiskRoom{}
	}
	return factoryDiskRoom{Free: free, Total: total, Known: true}
}

// factoryDiskFloor answers the floor this host holds its factory to, resolved
// against the filesystem the state directory lives on.
func (c *FactoryController) factoryDiskFloor() factoryDiskFloorSpec {
	settings := factoryDefaultHostSettings
	if c != nil && c.store != nil {
		if stored, _, err := c.store.HostSettings(); err == nil {
			settings = stored
		}
	}
	// The store validates this on the way in and on the way out, so a value that
	// does not parse here was written by a build that did not check it, and the
	// default is the safe reading of it.
	spec, err := factoryParseDiskFloor(settings.DiskFloor)
	if err != nil {
		return factoryDiskFloorSpec{}
	}
	return spec
}

// factoryDiskAllowsSpawn reports whether the host has room to start another
// worker's checkout. A host that cannot measure its room always does: see
// factoryDiskRoom.
func (c *FactoryController) factoryDiskAllowsSpawn() bool {
	room := c.factoryDiskRoom()
	if !room.Known {
		return true
	}
	return room.Free >= c.factoryDiskFloor().floor(room.Total)
}

// factoryCheckoutGrace answers how long a closed or discarded item keeps its
// workers' checkouts on this host.
func (c *FactoryController) factoryCheckoutGrace() time.Duration {
	settings := factoryDefaultHostSettings
	if c != nil && c.store != nil {
		if stored, _, err := c.store.HostSettings(); err == nil {
			settings = stored
		}
	}
	if settings.CheckoutGrace == nil {
		return factoryDefaultCheckoutGrace
	}
	return time.Duration(*settings.CheckoutGrace) * time.Second
}
