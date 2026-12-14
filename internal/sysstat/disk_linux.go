//go:build linux

package sysstat

import "syscall"

// diskUsage returns the used and total bytes of dir's file system, the way df
// counts them: used is total minus free blocks.
func diskUsage(dir string) (used, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Frsize) // df's block size
	if bs == 0 {
		bs = uint64(st.Bsize)
	}
	total = st.Blocks * bs
	return total - st.Bfree*bs, total, nil
}
