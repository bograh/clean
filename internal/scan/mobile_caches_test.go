package scan

import (
	"context"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func labels(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Label)
	}
	sort.Strings(out)
	return out
}

func TestXcodeItems(t *testing.T) {
	home := t.TempDir()
	dev := filepath.Join(home, "Library/Developer")
	write(t, filepath.Join(dev, "Xcode/DerivedData/MyApp-abcdefgh/Build/x"), 10)
	write(t, filepath.Join(dev, "Xcode/DerivedData/Other-App-zzzz/x"), 10)
	write(t, filepath.Join(dev, "Xcode/DerivedData/ModuleCache.noindex/x"), 10)
	for _, v := range []string{"16.4 (20E247)", "17.2 (21C62)", "9.3 (13E230)"} {
		write(t, filepath.Join(dev, "Xcode/iOS DeviceSupport", v, "Symbols/x"), 10)
	}
	write(t, filepath.Join(dev, "Xcode/watchOS DeviceSupport/10.0/x"), 10) // only one: kept
	write(t, filepath.Join(dev, "CoreSimulator/Caches/dyld/x"), 10)

	got := labels(xcodeItems(context.Background(), home))
	want := []string{
		"DerivedData: MyApp", "DerivedData: Other-App",
		"Simulator caches", "Xcode module cache",
		"iOS device support 16.4 (20E247)", "iOS device support 9.3 (13E230)", // 17.2 is newest: kept
	}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestAndroidItems(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ANDROID_USER_HOME", "")
	t.Setenv("ANDROID_AVD_HOME", "")
	avd := filepath.Join(home, ".android/avd")
	write(t, filepath.Join(avd, "Pixel_7.avd/userdata.img"), 10)
	write(t, filepath.Join(avd, "Pixel_7.ini"), 1)
	write(t, filepath.Join(home, ".android/cache/x"), 10)

	items := androidItems(home)
	if got, want := labels(items), []string{"Android emulator Pixel_7", "Android tools cache"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, it := range items {
		if it.Label == "Android emulator Pixel_7" {
			if it.Warning == "" {
				t.Error("emulator should carry a data-loss warning")
			}
			if err := it.Remove(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if exists(filepath.Join(avd, "Pixel_7.avd")) || exists(filepath.Join(avd, "Pixel_7.ini")) {
		t.Error("emulator folder and its .ini should both be removed")
	}
}

func TestNewPackageCaches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("NUGET_PACKAGES", "")
	t.Setenv("PUB_CACHE", "")
	t.Setenv("PATH", "") // no conda/brew/npm...: use default locations
	write(t, filepath.Join(home, ".nuget/packages/newtonsoft.json/x"), 10)
	write(t, filepath.Join(home, ".pub-cache/hosted/x"), 10)
	write(t, filepath.Join(home, "miniforge3/pkgs/numpy/x"), 10)
	write(t, filepath.Join(home, ".cabal/packages/x"), 10)
	write(t, filepath.Join(home, ".cache/composer/x"), 2<<20) // named: must not also be an "other" cache
	write(t, filepath.Join(home, ".cache/someapp/x"), 2<<20)

	items, err := scanCaches(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	byLabel := map[string]Category{}
	for _, it := range items {
		byLabel[it.Label] = it.Category
	}
	for label, cat := range map[string]Category{
		"NuGet packages": CatPkgCache, "Dart/Flutter pub cache": CatPkgCache, "Conda package cache": CatPkgCache,
		"Cabal packages": CatPkgCache, "Composer cache": CatPkgCache, "someapp": CatUserCache,
	} {
		if byLabel[label] != cat {
			t.Errorf("%s: category %q, want %q", label, byLabel[label], cat)
		}
	}
	if _, dup := byLabel["composer"]; dup {
		t.Error("composer reported twice (named and other caches)")
	}
}
