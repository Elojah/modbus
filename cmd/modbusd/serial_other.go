//go:build !linux

package main

import (
	"errors"
	"os"
)

// errSerial is returned for a serial port off Linux, whose termios this command does not set.
var errSerial = errors.New("serial ports need Linux")

// validBaud reports whether the serial port can run at baud: openSerial fails anyway.
func validBaud(int) bool {
	return true
}

// openSerial fails: see errSerial.
func openSerial(path string, _ serialConfig) (*os.File, error) {
	return nil, &os.PathError{Op: "open", Path: path, Err: errSerial}
}
