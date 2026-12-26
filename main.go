// Command clean finds and removes reclaimable developer artifacts:
// node_modules, Rust target dirs, Go and package-manager caches, unused
// Docker images, containers and volumes.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"text/tabwriter"

	tea "charm.land/bubbletea/v2"

	"github.com/bograh/clean/internal/disk"
	"github.com/bograh/clean/internal/scan"
	"github.com/bograh/clean/internal/sysinfo"
	"github.com/bograh/clean/internal/ui"
	"github.com/bograh/clean/internal/update"
	"github.com/bograh/clean/internal/wsl"
)

// version is set at release build time via -ldflags "-X main.version=...".
var version = ""

// buildVersion reports the release version, falling back to the module
// version recorded by `go install module@version`.
func buildVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

type rootsFlag []string

func (r *rootsFlag) String() string { return strings.Join(*r, ",") }
func (r *rootsFlag) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			*r = append(*r, p)
		}
	}
	return nil
}

func main() {
	var roots rootsFlag
	flag.Var(&roots, "root", "directory to search for project artifacts (repeatable or comma-separated; default: home directory)")
	depth := flag.Int("depth", 12, "maximum directory depth to search below each root (0 = unlimited)")
	dryRun := flag.Bool("dry-run", false, "go through the motions without deleting anything")
	list := flag.Bool("list", false, "print what would be cleaned and exit (no TUI)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	doUpdate := flag.Bool("update", false, "update clean to the latest release and exit")
	noUpdateCheck := flag.Bool("no-update-check", false, "don't check GitHub for a newer release (or set CLEAN_NO_UPDATE_CHECK=1)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: clean [flags] [root ...]\n\nFind and remove developer junk: node_modules, build output, caches and unused Docker resources.\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("clean", buildVersion())
		return
	}
	update.Cleanup()
	if *doUpdate {
		selfUpdate()
		return
	}
	roots = append(roots, flag.Args()...)

	sys := sysinfo.Detect()
	if len(roots) == 0 {
		if sys.Home == "" {
			fatal("cannot determine home directory; pass -root")
		}
		roots = rootsFlag{sys.Home}
	}
	for i, r := range roots {
		abs, err := filepath.Abs(r)
		if err != nil {
			fatal(err.Error())
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			fatal(r + " is not a directory")
		}
		roots[i] = abs
	}

	opts := scan.Options{Roots: roots, MaxDepth: *depth}

	if *list {
		printList(sys, opts)
		return
	}

	m := ui.New(ui.Config{
		Sys: sys, Opts: opts, DryRun: *dryRun,
		Version:      buildVersion(),
		CheckUpdates: !*noUpdateCheck && !update.Disabled(),
	})
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fatal(err.Error())
	}
}

func printList(sys sysinfo.Info, opts scan.Options) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	fmt.Printf("System: %s\nRoots:  %s\n\n", sys, strings.Join(opts.Roots, ", "))

	var items []scan.Item
	for _, s := range scan.Scanners() {
		got, err := s.Run(ctx, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", s.Name, err)
		}
		items = append(items, got...)
	}

	order := map[scan.Category]int{}
	for i, c := range scan.Categories {
		order[c.ID] = i
	}
	sort.SliceStable(items, func(a, b int) bool {
		if items[a].Category != items[b].Category {
			return order[items[a].Category] < order[items[b].Category]
		}
		return items[a].Size > items[b].Size
	})

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	var total int64
	var last scan.Category
	for _, it := range items {
		if it.Category != last {
			fmt.Fprintf(tw, "\n%s\t\t\t\n", it.Category.Info().Title)
			last = it.Category
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", it.Label, it.Detail, scan.HumanAge(it.ModTime), scan.HumanSize(it.Size))
		total += max(0, it.Size)
	}
	tw.Flush()
	fmt.Printf("\nTotal reclaimable: %s in %d items\n", scan.HumanSize(total), len(items))

	if sp, err := disk.SpaceOf(sys.Home); err == nil {
		fmt.Printf("Free space:        %s of %s\n", scan.HumanSize(int64(sp.Free)), scan.HumanSize(int64(sp.Total)))
	}
	if wsl.Available() {
		if d, err := wsl.Inspect(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "wsl: %v\n", err)
		} else {
			sparse := "off"
			if d.Sparse {
				sparse = "on"
			}
			fmt.Printf("WSL disk file:     %s on Windows, %s used by Linux, %s reclaimable (sparse %s)\n",
				scan.HumanSize(d.FileSize), scan.HumanSize(d.LinuxUsed), scan.HumanSize(d.Reclaimable()), sparse)
			if d.Reclaimable() >= 1e9 {
				fmt.Println("  To give it back to Windows, run in PowerShell (shuts WSL down):")
				for _, c := range wsl.ReclaimCommands(d) {
					fmt.Println("    " + c)
				}
			}
		}
	}
}

func selfUpdate() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	current := buildVersion()
	latest, err := update.Latest(ctx)
	if err != nil {
		fatal("checking for updates: " + err.Error())
	}
	if update.IsRelease(current) && !update.Newer(latest, current) {
		fmt.Printf("clean %s is the latest version.\n", current)
		return
	}
	fmt.Printf("Updating clean %s to %s...\n", current, latest)
	if err := update.Apply(ctx, latest); err != nil {
		fatal("update failed: " + err.Error())
	}
	fmt.Println("Updated to", latest)
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "clean:", msg)
	os.Exit(1)
}
