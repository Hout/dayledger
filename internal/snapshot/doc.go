// Package snapshot runs commands against the built program and compares what they
// print and store with recorded results. After an intended change, rewrite them
// with: go test ./internal/snapshot -update
package snapshot
