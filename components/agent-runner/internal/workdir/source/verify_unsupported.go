//go:build !linux

package source

func validateKernelSource(string, string) error { return ErrUnproven }
