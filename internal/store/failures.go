package store

import (
	"errors"
	"io/fs"
	"os"

	"github.com/Hout/dayledger/internal/errs"
)

func asExpected(err error, target **errs.Error) bool { return errors.As(err, target) }

func isFileError(err error) bool {
	var path *fs.PathError
	var link *os.LinkError
	return errors.As(err, &path) || errors.As(err, &link)
}
