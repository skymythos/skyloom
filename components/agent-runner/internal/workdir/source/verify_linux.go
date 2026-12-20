//go:build linux

package source

import (
	"golang.org/x/sys/unix"
	"os"
)

func validateKernelSource(provider, marker string) error {
	if os.Getpid() != 1 {
		return ErrUnproven
	}
	for _, name := range []string{provider, marker} {
		var status unix.Statfs_t
		if err := unix.Statfs(name, &status); err != nil {
			return err
		}
		if status.Flags&unix.ST_RDONLY == 0 {
			return ErrUnproven
		}
	}
	return nil
}
