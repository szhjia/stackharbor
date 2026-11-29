//go:build darwin

package process

import (
	"strings"

	"golang.org/x/sys/unix"
)

// BootID identifies the OS boot independently of the engine process lifetime.
func BootID() string {
	id, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(id))
}
