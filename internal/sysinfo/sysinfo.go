// Package sysinfo detects the host operating system and environment.
package sysinfo

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Info describes the machine clean is running on.
type Info struct {
	OS       string // runtime.GOOS: linux, darwin, windows, ...
	Arch     string // runtime.GOARCH
	Pretty   string // human readable OS name, e.g. "Ubuntu 24.04 LTS"
	Hostname string
	Home     string
	WSL      bool // running under Windows Subsystem for Linux
}

// Detect inspects the current environment.
func Detect() Info {
	info := Info{OS: runtime.GOOS, Arch: runtime.GOARCH}
	info.Hostname, _ = os.Hostname()
	info.Home, _ = os.UserHomeDir()

	switch runtime.GOOS {
	case "linux":
		info.Pretty = linuxPretty()
		info.WSL = isWSL()
	case "darwin":
		info.Pretty = "macOS"
		if v := cmdOutput("sw_vers", "-productVersion"); v != "" {
			info.Pretty += " " + v
		}
	case "windows":
		info.Pretty = "Windows"
		if v := cmdOutput("cmd", "/c", "ver"); v != "" {
			info.Pretty = v
		}
	default:
		info.Pretty = runtime.GOOS
	}
	return info
}

// Family returns a short family name: Linux, macOS, Windows, ...
func (i Info) Family() string {
	switch i.OS {
	case "linux":
		return "Linux"
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	default:
		return i.OS
	}
}

// String returns a one-line summary such as "Linux · Ubuntu 24.04 (WSL2) · amd64".
func (i Info) String() string {
	parts := []string{i.Family()}
	pretty := i.Pretty
	if i.WSL {
		pretty += " (WSL)"
	}
	if pretty != "" && pretty != i.Family() {
		parts = append(parts, pretty)
	}
	parts = append(parts, i.Arch)
	return strings.Join(parts, " · ")
}

func linuxPretty() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return "Linux"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return "Linux"
}

func isWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}

func cmdOutput(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
