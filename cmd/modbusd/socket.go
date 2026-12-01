package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// defaultSocket returns where modbusd listens unless told otherwise, and where modbus connects: $MODBUS_SOCKET, or
// modbus.sock in $XDG_RUNTIME_DIR, or else in the temporary directory, named for the user.
func defaultSocket() string {
	if path := os.Getenv("MODBUS_SOCKET"); path != "" {
		return path
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "modbus.sock")
	}

	return filepath.Join(os.TempDir(), fmt.Sprintf("modbus-%d.sock", os.Getuid()))
}

// maxSocketPath is the longest path of a unix socket on Linux: sun_path's 108 bytes, less the NUL ending it.
const maxSocketPath = 107

// checkSocket returns a *usageError for a path no unix socket takes, which the kernel would refuse as an invalid
// argument.
func checkSocket(path string) error {
	switch {
	case path == "":
		return usagef("empty socket path")
	case len(path) > maxSocketPath:
		return usagef("socket path too long, %d bytes: want %d at most", len(path), maxSocketPath)
	default:
		return nil
	}
}
