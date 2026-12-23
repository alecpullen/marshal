//go:build !unix

package bridge

// factoryTmpUse is not readable on this platform: OK is false.
func factoryTmpUse() factoryDiskUse {
	return factoryDiskUse{}
}
