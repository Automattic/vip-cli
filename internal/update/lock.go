package update

import (
	"path/filepath"

	"github.com/Automattic/vip/internal/filelock"
)

func AcquireLock(cli string) (func() error, error) {
	return filelock.Acquire(filepath.Join(filepath.Dir(cli), "."+filepath.Base(cli)+".update.lock"))
}
