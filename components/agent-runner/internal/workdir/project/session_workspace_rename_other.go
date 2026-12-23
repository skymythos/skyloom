//go:build !linux && !darwin

package project

import "errors"

func renameSessionNoReplace(int, string, int, string) error {
	return errors.New("atomic no-replace rename is unavailable")
}
