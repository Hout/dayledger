//go:build unix

package trust

import (
	"io/fs"
	"os"
	"syscall"

	"github.com/Hout/dayledger/internal/errs"
)

func ownedByUser(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid()
}

// CheckOwner refuses a journal, or a link to one, that another user put there.
func CheckOwner(dataDir string) error {
	link, err := os.Lstat(dataDir)
	var target fs.FileInfo
	if err == nil {
		target, err = os.Stat(dataDir)
	}
	if err != nil {
		return errs.Invalid("Cannot inspect journal " + dataDir + ": " + err.Error())
	}
	if !ownedByUser(link) || !ownedByUser(target) {
		return errs.Invalid("Journal at " + dataDir + " belongs to another user; use --dir if you mean to use it.")
	}
	return nil
}
