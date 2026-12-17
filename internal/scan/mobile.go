package scan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// scanMobile finds Xcode and Android leftovers: DerivedData, device support
// files for old OS versions, simulator caches and unavailable simulators,
// and Android emulator images.
func scanMobile(ctx context.Context, _ Options) ([]Item, error) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil, skipped("no home directory")
	}
	var items []Item
	if runtime.GOOS == "darwin" {
		items = append(items, xcodeItems(ctx, home)...)
	}
	items = append(items, androidItems(home)...)

	var wg sync.WaitGroup
	for i := range items {
		if items[i].Size == 0 { // not measured yet
			wg.Go(func() { items[i].Size = dirSize(ctx, items[i].sizePath()) })
		}
	}
	wg.Wait()
	var out []Item
	for _, it := range items {
		if it.Size != 0 { // keep unknown (-1) sizes, drop empty folders
			if it.ModTime.IsZero() {
				if info, err := os.Stat(it.sizePath()); err == nil {
					it.ModTime = info.ModTime()
				}
			}
			out = append(out, it)
		}
	}
	return out, ctx.Err()
}

// sizePath is the folder measured for an item: its Detail, which mobile
// items set to the path they remove.
func (i Item) sizePath() string { return i.Detail }

func mobileItem(label, path string) Item {
	return Item{
		Category: CatMobile,
		Label:    label,
		Detail:   path,
		remove:   func(context.Context) error { return forceRemove(path) },
	}
}

func xcodeItems(ctx context.Context, home string) []Item {
	dev := filepath.Join(home, "Library", "Developer")
	var items []Item

	// DerivedData: one folder per project, named "<Project>-<hash>".
	dd := filepath.Join(dev, "Xcode", "DerivedData")
	for _, name := range subdirs(dd) {
		if name == "ModuleCache.noindex" {
			items = append(items, mobileItem("Xcode module cache", filepath.Join(dd, name)))
			continue
		}
		project := name
		if i := strings.LastIndex(name, "-"); i > 0 {
			project = name[:i]
		}
		items = append(items, mobileItem("DerivedData: "+project, filepath.Join(dd, name)))
	}

	// Debug symbols for OS versions of devices once plugged in; keep the newest.
	for _, platform := range []string{"iOS", "watchOS", "tvOS", "visionOS"} {
		dir := filepath.Join(dev, "Xcode", platform+" DeviceSupport")
		versions := subdirs(dir)
		if len(versions) < 2 {
			continue
		}
		sortVersions(versions)
		for _, v := range versions[:len(versions)-1] {
			items = append(items, mobileItem(platform+" device support "+v, filepath.Join(dir, v)))
		}
	}

	if p := filepath.Join(dev, "CoreSimulator", "Caches"); isDir(p) {
		items = append(items, mobileItem("Simulator caches", p))
	}

	// Simulators whose runtime is no longer installed.
	if have("xcrun") {
		if out, err := run(ctx, 30*time.Second, "xcrun", "simctl", "list", "devices", "unavailable", "--json"); err == nil {
			var list struct {
				Devices map[string][]struct {
					UDID     string `json:"udid"`
					Name     string `json:"name"`
					DataPath string `json:"dataPath"`
				} `json:"devices"`
			}
			if json.Unmarshal([]byte(out), &list) == nil {
				for runtimeID, devices := range list.Devices {
					rt := runtimeID[strings.LastIndex(runtimeID, ".")+1:] // "...SimRuntime.iOS-16-4" -> "iOS-16-4"
					for _, d := range devices {
						udid := d.UDID
						it := mobileItem("Unavailable simulator: "+d.Name+" ("+rt+")", filepath.Dir(d.DataPath))
						it.remove = func(ctx context.Context) error {
							_, err := run(ctx, time.Minute, "xcrun", "simctl", "delete", udid)
							return err
						}
						items = append(items, it)
					}
				}
			}
		}
	}
	return items
}

func androidItems(home string) []Item {
	androidHome := os.Getenv("ANDROID_USER_HOME")
	if androidHome == "" {
		androidHome = filepath.Join(home, ".android")
	}
	avdHome := os.Getenv("ANDROID_AVD_HOME")
	if avdHome == "" {
		avdHome = filepath.Join(androidHome, "avd")
	}
	var items []Item

	// Emulator images hold the emulated phone's data, so they get a warning.
	names := subdirs(avdHome)
	sort.Strings(names)
	for _, name := range names {
		if !strings.HasSuffix(name, ".avd") {
			continue
		}
		dir := filepath.Join(avdHome, name)
		ini := filepath.Join(avdHome, strings.TrimSuffix(name, ".avd")+".ini")
		it := mobileItem("Android emulator "+strings.TrimSuffix(name, ".avd"), dir)
		it.Warning = "emulator " + strings.TrimSuffix(name, ".avd") + " and the data on it will be deleted"
		it.remove = func(context.Context) error {
			if err := forceRemove(dir); err != nil {
				return err
			}
			if err := os.Remove(ini); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		items = append(items, it)
	}

	if p := filepath.Join(androidHome, "cache"); isDir(p) {
		items = append(items, mobileItem("Android tools cache", p))
	}
	return items
}
