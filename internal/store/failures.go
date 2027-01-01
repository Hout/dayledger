package store

import (
	"errors"
	"io/fs"
	"os"
)

func isFileError(err error) bool {
	var path *fs.PathError
	var link *os.LinkError
	return errors.As(err, &path) || errors.As(err, &link)
}
