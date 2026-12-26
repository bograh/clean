// Package dockervm inspects the virtual disk of Docker Desktop's VM.
//
// Docker Desktop keeps images, containers and volumes on a disk image on the
// host: docker_data.vhdx on Windows, Docker.raw on macOS and Linux. Deleting
// Docker resources frees space inside the VM, but the disk file only gives it
// back to the host once the free blocks are trimmed (Docker.raw, which is
// sparse) or the file is compacted (docker_data.vhdx).
package dockervm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bograh/clean/internal/scan"
)

// Disk describes Docker Desktop's VM disk.
type Disk struct {
	Path     string // host path of the disk file
	FileSize int64  // bytes the file takes on the host drive
	Used     int64  // bytes Docker reports for images, containers, volumes and build cache
	Windows  bool   // the file is a .vhdx on Windows (compacted, not trimmed)
}

// Reclaimable is roughly how much the host would gain if the disk file were
// shrunk to what Docker uses. The VM's own files take a little more, so this
// slightly overstates it.
func (d Disk) Reclaimable() int64 { return max(0, d.FileSize-d.Used) }

func inWSL() bool { return os.Getenv("WSL_DISTRO_NAME") != "" }

// Inspect measures the disk when the docker CLI talks to Docker Desktop.
func Inspect(ctx context.Context) (Disk, error) {
	var d Disk
	if _, err := exec.LookPath("docker"); err != nil {
		return d, errors.New("docker not installed")
	}
	osName, err := output(ctx, 10*time.Second, "docker", "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return d, fmt.Errorf("docker info: %w", err)
	}
	if !strings.Contains(osName, "Docker Desktop") {
		return d, errors.New("docker is not Docker Desktop")
	}
	if d.Used, err = used(ctx); err != nil {
		return d, err
	}
	switch {
	case inWSL():
		d.Windows = true
		d.Path, d.FileSize, err = inspectFromWSL(ctx)
	case runtime.GOOS == "windows":
		d.Windows = true
		d.Path, d.FileSize, err = localFile(windowsCandidates(os.Getenv("LOCALAPPDATA")))
	default:
		home, _ := os.UserHomeDir()
		d.Path, d.FileSize, err = localFile(unixCandidates(runtime.GOOS, home))
	}
	return d, err
}

func windowsCandidates(localAppData string) []string {
	if localAppData == "" {
		return nil
	}
	return []string{
		filepath.Join(localAppData, "Docker", "wsl", "disk", "docker_data.vhdx"),
		filepath.Join(localAppData, "Docker", "wsl", "data", "ext4.vhdx"), // before Docker Desktop 4.30
	}
}

func unixCandidates(goos, home string) []string {
	if goos == "darwin" {
		return []string{filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "vms", "0", "data", "Docker.raw")}
	}
	return []string{filepath.Join(home, ".docker", "desktop", "vms", "0", "data", "Docker.raw")}
}

func localFile(paths []string) (string, int64, error) {
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			return p, allocated(fi), nil
		}
	}
	return "", 0, errors.New("Docker Desktop disk file not found")
}

// inspectScript finds Docker Desktop's disk file from WSL.
const inspectScript = `
$ErrorActionPreference = 'Stop'
foreach ($p in @("$env:LOCALAPPDATA\Docker\wsl\disk\docker_data.vhdx", "$env:LOCALAPPDATA\Docker\wsl\data\ext4.vhdx")) {
  if (Test-Path -LiteralPath $p) {
    $f = Get-Item -LiteralPath $p
    [pscustomobject]@{ Path = $f.FullName; Size = $f.Length } | ConvertTo-Json -Compress
    exit 0
  }
}
throw 'Docker Desktop disk file not found'
`

func inspectFromWSL(ctx context.Context) (string, int64, error) {
	out, err := output(ctx, 20*time.Second, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", inspectScript)
	if err != nil {
		return "", 0, fmt.Errorf("find Docker Desktop disk: %w", err)
	}
	var info struct {
		Path string
		Size int64
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return "", 0, fmt.Errorf("find Docker Desktop disk: unexpected output %q", out)
	}
	return info.Path, info.Size, nil
}

// used sums the sizes `docker system df` reports.
func used(ctx context.Context) (int64, error) {
	out, err := output(ctx, time.Minute, "docker", "system", "df", "--format", "{{json .}}")
	if err != nil {
		return 0, fmt.Errorf("docker system df: %w", err)
	}
	return sumDF(out), nil
}

func sumDF(out string) int64 {
	var total int64
	for _, line := range strings.Split(out, "\n") {
		var row struct{ Size string }
		if json.Unmarshal([]byte(line), &row) == nil {
			if n := scan.ParseHumanSize(row.Size); n > 0 {
				total += n
			}
		}
	}
	return total
}

// CompactCommands returns the commands that give the free space back to the
// host, and where they must run.
func CompactCommands(d Disk) (where string, cmds []string) {
	if d.Windows {
		script := strings.Join([]string{
			psQuote(`select vdisk file="` + d.Path + `"`), "'attach vdisk readonly'", "'compact vdisk'", "'detach vdisk'",
		}, ",")
		return "PowerShell on Windows, run as Administrator (this shuts down WSL, closing this terminal)", []string{
			"Stop-Process -Name 'Docker Desktop' -ErrorAction SilentlyContinue",
			"wsl --shutdown",
			script + " | diskpart",
		}
	}
	// Docker.raw is sparse: trimming the VM's filesystem releases free blocks.
	return "a terminal, with Docker Desktop running", []string{
		"docker run --rm --privileged --pid=host alpine nsenter -t 1 -m -- fstrim -av",
	}
}

// CopyToClipboard puts text on the system clipboard.
func CopyToClipboard(ctx context.Context, text string) error {
	var tools [][]string
	switch {
	case inWSL() || runtime.GOOS == "windows":
		tools = [][]string{{"clip.exe"}}
	case runtime.GOOS == "darwin":
		tools = [][]string{{"pbcopy"}}
	default:
		tools = [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}}
	}
	for _, t := range tools {
		if _, err := exec.LookPath(t[0]); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, t[0], t[1:]...)
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
	return errors.New("no clipboard tool found")
}

func output(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", errors.New(firstLine(string(ee.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// psQuote quotes s as a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}
