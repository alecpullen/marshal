//go:build !linux && !darwin

package bridge

import "os"

// workerTmpRootOwner cannot read a file's owner here, so openWorkerTmpRoot
// refuses the folder and the old place under the state directory is used.
func workerTmpRootOwner(os.FileInfo) (int, bool) { return 0, false }
