//go:build !windows

package main

// The private directory and 0600 file protect records on Unix.
func protect(data []byte, _ bool) ([]byte, error) { return data, nil }
