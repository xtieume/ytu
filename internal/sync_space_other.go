//go:build !darwin && !linux

package internal

func syncDiskCapacity(directory string) SyncCapacity {
	return SyncCapacity{}
}
