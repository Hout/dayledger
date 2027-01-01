package pathy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPaths(t *testing.T) {
	for path, want := range map[string]string{
		"a//b/./c/": "a/b/c", "a/../b": "a/../b", "./x": "x", "": ".", "/": "/", "//a": "/a",
	} {
		if got := Clean(path); got != want {
			t.Errorf("Clean(%q) = %q, want %q", path, got, want)
		}
	}
	for path, want := range map[string]string{"a/b": "a", "a": ".", "/a": "/"} {
		if got := Parent(path); got != want {
			t.Errorf("Parent(%q) = %q, want %q", path, got, want)
		}
	}
	dir := t.TempDir()
	t.Chdir(dir)
	nested := Join(dir, "p", "q")
	if err := MkdirPrivate(nested); err != nil {
		t.Fatal(err)
	}
	if err := MkdirPrivate(nested); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(nested)
	if err != nil || info.Mode().Perm() != 0o700 || !Exists(nested) || IsRegular(nested) {
		t.Error(info, err)
	}
	if got := Absolute("p"); filepath.Base(got) != "p" || !filepath.IsAbs(got) || Absolute("/x") != "/x" {
		t.Error(got)
	}
	file := Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsRegular(file) || MkdirPrivate(Join(file, "x")) == nil {
		t.Error("a file was treated as a directory")
	}
}

func TestResolveAndExpand(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	for name, target := range map[string]string{"rel": "sub", "abs": Join(dir, "sub"), "loop": "loop"} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{
		"rel/x": "sub/x", "abs/../y": "y", "missing/./z": "missing/z", Join(dir, "rel"): "sub",
	} {
		if got := Resolve(path); got != Join(dir, want) {
			t.Errorf("Resolve(%q) = %q", path, got)
		}
	}
	if Resolve("loop") == "" || ExpandUser("~/a") != Join(dir, "a") || ExpandUser("b~") != "b~" {
		t.Error("loop or home")
	}
}
