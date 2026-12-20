//go:build !unix

package sessionjournal

import (
	"fmt"
	"os"
)

func lockFile(f *os.File) error {
	return fmt.Errorf("%w: %s", ErrUnsupportedPlatform, f.Name())
}

func unlockFile(*os.File) error {
	return nil
}
