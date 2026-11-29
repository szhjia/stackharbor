//go:build !darwin

package process

import (
	"os"
	"runtime"
	"strings"
)

func BootID() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	if proc := os.Getenv("HOST_PROC"); proc != "" && proc != "/proc" {
		return ""
	}
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(id)))
}
