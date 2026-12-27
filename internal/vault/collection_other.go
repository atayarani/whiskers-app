//go:build !darwin && !linux

package vault

import (
	"errors"
	"os"
)

func renameCollectionExclusive(*os.File, string, string) error {
	return errors.New("exclusive directory rename is not supported on this platform")
}
