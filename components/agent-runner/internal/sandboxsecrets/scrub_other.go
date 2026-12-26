//go:build !linux

package sandboxsecrets

func ScrubAndLoad() error {
	return nil
}
