//go:build !unix

package cli

func writable(string) bool { return true }
