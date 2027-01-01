//go:build !unix

package trust

// CheckOwner does nothing where files have no owning user ID.
func CheckOwner(string) error { return nil }
