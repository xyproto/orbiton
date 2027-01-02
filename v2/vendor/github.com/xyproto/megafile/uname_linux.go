//go:build linux

package megafile

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// utsnameFieldToString converts a syscall.Utsname field (which may be []int8
// or []uint8 depending on the architecture) to a Go string.
func utsnameFieldToString(p unsafe.Pointer, length int) string {
	b := unsafe.Slice((*byte)(p), length)
	if before, _, ok := bytes.Cut(b, []byte{0}); ok {
		return string(before)
	}
	return string(b)
}

func isX86(arch string) bool {
	return len(arch) == 4 && arch[0] == 'i' && arch[1] >= '3' && arch[1] <= '6' && arch[2:] == "86"
}

func editionArch(machineArch, osRelease string) string {
	if !isX86(machineArch) {
		return machineArch
	}
	for line := range strings.SplitSeq(osRelease, "\n") {
		if value, ok := strings.CutPrefix(line, "VARIANT_ID="); ok {
			if value = strings.Trim(strings.TrimSpace(value), `"'`); isX86(value) {
				return value
			}
		}
	}
	return machineArch
}

func uname() (string, string, string, error) {
	// Retrieve system information using uname()
	var unameData syscall.Utsname
	if err := syscall.Uname(&unameData); err != nil {
		return "", "", "", fmt.Errorf("failed to get system information (uname): %w", err)
	}
	hostname := utsnameFieldToString(unsafe.Pointer(&unameData.Nodename[0]), len(unameData.Nodename))
	if strings.Contains(hostname, ".") {
		fields := strings.SplitN(hostname, ".", 2)
		hostname = fields[0]
	}
	kernelRelease := utsnameFieldToString(unsafe.Pointer(&unameData.Release[0]), len(unameData.Release))
	machineArch := utsnameFieldToString(unsafe.Pointer(&unameData.Machine[0]), len(unameData.Machine))
	if osRelease, err := os.ReadFile("/etc/os-release"); err == nil {
		machineArch = editionArch(machineArch, string(osRelease))
	}
	return hostname, kernelRelease, machineArch, nil
}
