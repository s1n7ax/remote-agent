//go:build !linux

package sysstat

import "errors"

// diskUsage is only implemented on Linux; elsewhere the disk shows "–".
func diskUsage(string) (used, total uint64, err error) {
	return 0, 0, errors.New("disk usage is only read on Linux")
}
