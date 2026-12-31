//go:build darwin || linux

package internal

import "syscall"

func syncDiskCapacity(directory string) SyncCapacity {
	var stat syscall.Statfs_t
	if syscall.Statfs(directory, &stat) != nil || stat.Bsize <= 0 {
		return SyncCapacity{}
	}
	return SyncCapacity{
		Known: true,
		Total: int64(stat.Blocks) * int64(stat.Bsize),
		Free:  int64(stat.Bavail) * int64(stat.Bsize),
	}
}
