// Package wsl inspects and reclaims the virtual disk of the WSL distro clean
// is running in.
//
// WSL stores each distro's filesystem in an ext4.vhdx file on the Windows
// drive. The file grows as Linux writes data but does not shrink when Linux
// deletes it, unless the disk is sparse (then trimmed blocks are released to
// Windows) or it is compacted while WSL is shut down.
package wsl

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/bograh/clean/internal/disk"
)

// Disk describes the current distro's virtual disk.
type Disk struct {
	Distro    string // e.g. "Ubuntu"
	VHDXPath  string // Windows path of the .vhdx file
	FileSize  int64  // bytes the .vhdx file takes on the Windows drive
	Sparse    bool   // whether the file is sparse (shrinks automatically)
	LinuxUsed int64  // bytes Linux reports as used on /
}

// Reclaimable is how much the Windows drive would gain if the disk file were
// shrunk to what Linux actually uses.
func (d Disk) Reclaimable() int64 { return max(0, d.FileSize-d.LinuxUsed) }

// Available reports whether we are inside WSL with Windows interop working.
func Available() bool {
	if os.Getenv("WSL_DISTRO_NAME") == "" {
		return false
	}
	_, err := exec.LookPath("powershell.exe")
	return err == nil
}

// inspectScript finds this distro in the Lxss registry key and reports its
// disk file. BasePath can carry a \\?\ prefix, and VhdFileName is only set
// for distros imported with a custom name.
const inspectScript = `
$ErrorActionPreference = 'Stop'
$name = $env:CLEAN_DISTRO
foreach ($k in Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss') {
  $p = Get-ItemProperty $k.PSPath
  if ($p.DistributionName -ne $name -or -not $p.BasePath) { continue }
  $file = if ($p.VhdFileName) { $p.VhdFileName } else { 'ext4.vhdx' }
  $path = Join-Path ($p.BasePath -replace '^\\\\\?\\', '') $file
  $f = Get-Item -LiteralPath $path
  [pscustomobject]@{
    Path   = $f.FullName
    Size   = $f.Length
    Sparse = [bool]($f.Attributes -band [IO.FileAttributes]::SparseFile)
  } | ConvertTo-Json -Compress
  exit 0
}
throw "distro '$name' not found in the WSL registry"
`

// Inspect measures the current distro's disk. Calls into Windows go through
// WSL's interop channel, which can time out when the machine is busy, so a
// failed attempt is retried.
func Inspect(ctx context.Context) (Disk, error) {
	var (
		d   Disk
		err error
	)
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return d, ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		if d, err = inspect(ctx); err == nil {
			return d, nil
		}
	}
	return d, err
}

func inspect(ctx context.Context) (Disk, error) {
	if !Available() {
		return Disk{}, errors.New("not running inside WSL")
	}
	d := Disk{Distro: os.Getenv("WSL_DISTRO_NAME")}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", inspectScript)
	// WSLENV forwards the variable to the Windows process.
	cmd.Env = append(os.Environ(), "CLEAN_DISTRO="+d.Distro, "WSLENV=CLEAN_DISTRO:"+os.Getenv("WSLENV"))
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return d, fmt.Errorf("inspect WSL disk: %s", firstLine(string(ee.Stderr)))
		}
		return d, fmt.Errorf("inspect WSL disk: %w", err)
	}
	var info struct {
		Path   string
		Size   int64
		Sparse bool
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &info); err != nil {
		return d, fmt.Errorf("inspect WSL disk: unexpected output %q", strings.TrimSpace(string(out)))
	}
	d.VHDXPath, d.FileSize, d.Sparse = info.Path, info.Size, info.Sparse

	if sp, err := disk.SpaceOf("/"); err == nil {
		d.LinuxUsed = int64(sp.Used)
	}
	return d, nil
}

// ReclaimCommands returns the PowerShell commands that shrink the disk file.
// They must run on Windows with WSL shut down.
func ReclaimCommands(d Disk) []string {
	cmds := []string{"wsl --shutdown"}
	if !d.Sparse {
		// Sparse disks give space back automatically from now on.
		cmds = append(cmds, fmt.Sprintf("wsl --manage %s --set-sparse true", psQuote(d.Distro)))
	}
	// Compacting releases the space that is free right now.
	cmds = append(cmds, fmt.Sprintf("wsl --manage %s --compact", psQuote(d.Distro)))
	return cmds
}

// reclaimScript is the PowerShell script run in the reclaim window.
func reclaimScript(d Disk) string {
	var b strings.Builder
	b.WriteString("$host.UI.RawUI.WindowTitle = 'clean: reclaim WSL disk'\n")
	b.WriteString("Write-Host 'This will shut down WSL (closing all WSL terminals and stopping running builds and containers),'\n")
	fmt.Fprintf(&b, "Write-Host %s\n", psQuote("then shrink the "+d.Distro+" disk file: "+d.VHDXPath))
	b.WriteString("Write-Host ''\n")
	b.WriteString("Read-Host 'Save your work in WSL, then press Enter to continue (or close this window to cancel)' | Out-Null\n")
	fmt.Fprintf(&b, "$before = (Get-Item -LiteralPath %s).Length\n", psQuote(d.VHDXPath))
	for _, c := range ReclaimCommands(d) {
		fmt.Fprintf(&b, "Write-Host %s; %s; if ($LASTEXITCODE) { Write-Host \"  failed (exit $LASTEXITCODE)\" -ForegroundColor Red }\n",
			psQuote("> "+c), c)
	}
	fmt.Fprintf(&b, "$after = (Get-Item -LiteralPath %s).Length\n", psQuote(d.VHDXPath))
	b.WriteString("Write-Host ('Disk file: {0:N1} GB -> {1:N1} GB (freed {2:N1} GB on Windows)' -f ($before/1GB), ($after/1GB), (($before-$after)/1GB)) -ForegroundColor Green\n")
	b.WriteString("Write-Host 'You can close this window and reopen WSL.'\n")
	return b.String()
}

// OpenReclaimWindow opens a separate Windows PowerShell window that, after
// the user presses Enter in it, shuts WSL down and shrinks the disk. It runs
// as a Windows process, so it survives the WSL shutdown that ends clean.
func OpenReclaimWindow(ctx context.Context, d Disk) error {
	return launchWindow(ctx, reclaimScript(d), true)
}

// launchWindow runs script in a new PowerShell console window, detached from
// the WSL terminal. keepOpen leaves the window open when the script ends.
func launchWindow(ctx context.Context, script string, keepOpen bool) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := "'-NoProfile',"
	if keepOpen {
		args += "'-NoExit',"
	}
	// -EncodedCommand sidesteps every layer of quoting between WSL and the window.
	launch := fmt.Sprintf("Start-Process powershell.exe -ArgumentList %s'-EncodedCommand','%s'", args, encodePS(script))
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", launch).CombinedOutput()
	if err != nil {
		return fmt.Errorf("open PowerShell window: %s", firstLine(strings.TrimSpace(string(out))+" "+err.Error()))
	}
	return nil
}

// CopyToClipboard puts text on the Windows clipboard.
func CopyToClipboard(ctx context.Context, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "clip.exe")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

// psQuote quotes s as a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// encodePS encodes a script for powershell -EncodedCommand (UTF-16LE base64),
// which avoids every layer of quoting between WSL and the new window.
func encodePS(script string) string {
	u := make([]byte, 0, len(script)*2)
	for _, r := range script {
		if r > 0xFFFF {
			r = '?'
		}
		u = append(u, byte(r), byte(r>>8))
	}
	return base64.StdEncoding.EncodeToString(u)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}
