//go:build !unix

package fleet

import "errors"

var errVM = errors.New("VMPal is for macOS")

func detach(string, string, string, ...string) error { return errVM }

func locked(string) bool { return false }

func signalGroup(int, bool) error { return errVM }
