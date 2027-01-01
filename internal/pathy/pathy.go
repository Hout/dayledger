// Package pathy handles paths as Python's pathlib does: "." and repeated slashes
// vanish, but ".." stays, since it may follow a symlink.
package pathy

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const slash = string(filepath.Separator)

// Clean normalizes a path without resolving "..".
func Clean(path string) string {
	var parts []string
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	joined := strings.Join(parts, slash)
	switch {
	case filepath.IsAbs(path):
		return filepath.VolumeName(path) + slash + strings.TrimPrefix(joined, filepath.VolumeName(path))
	case joined == "":
		return "."
	}
	return joined
}

// Join appends names to a path.
func Join(path string, names ...string) string {
	return Clean(strings.Join(append([]string{path}, names...), slash))
}

// Parent is the path without its last part.
func Parent(path string) string {
	path = Clean(path)
	at := strings.LastIndex(path, slash)
	switch {
	case at < 0:
		return "."
	case at == 0:
		return slash
	}
	return path[:at]
}

// Absolute prefixes the working directory to a relative path.
func Absolute(path string) string {
	if filepath.IsAbs(path) {
		return Clean(path)
	}
	wd, err := os.Getwd()
	if err != nil {
		return Clean(path)
	}
	return Join(wd, path)
}

// MkdirPrivate creates a missing directory readable by the owner only; missing
// parents get the usual mode. Existing directories are not changed.
func MkdirPrivate(path string) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil
	}
	if err := os.MkdirAll(Parent(path), 0o777); err != nil { //nolint:gosec // as usual, the umask applies
		return err
	}
	if err := os.Mkdir(path, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	return nil
}

// Exists reports whether something is at the path, a symlink included.
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// IsRegular reports whether the path leads to a regular file.
func IsRegular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&fs.ModeType == 0
}

// Resolve is the absolute path with symlinks followed, as far as it exists.
func Resolve(path string) string {
	if !filepath.IsAbs(path) {
		if wd, err := os.Getwd(); err == nil {
			path = wd + slash + path
		}
	}
	return resolve(filepath.VolumeName(path)+slash, strings.TrimPrefix(path, filepath.VolumeName(path)), 0)
}

// Links are followed at most this deep, so that a loop ends.
const maxLinks = 40

func resolve(current, rest string, links int) string {
	for _, part := range strings.Split(filepath.ToSlash(rest), "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			current = Parent(current)
			continue
		}
		next := Join(current, part)
		target, err := os.Readlink(next)
		if err != nil || links >= maxLinks {
			current = next
			continue
		}
		links++
		base := current
		if filepath.IsAbs(target) {
			base = filepath.VolumeName(target) + slash
		}
		current = resolve(base, strings.TrimPrefix(target, filepath.VolumeName(target)), links)
	}
	return current
}

// ExpandUser replaces a leading "~" with the home directory.
func ExpandUser(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return Join(home, path[1:])
}
