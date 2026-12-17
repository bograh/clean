package scan

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestPodmanLive needs real podman resources; see the CLEAN_LIVE setup.
func TestPodmanLive(t *testing.T) {
	if os.Getenv("CLEAN_LIVE") == "" || !have("podman") {
		t.Skip("set CLEAN_LIVE=1 with podman installed")
	}
	items, err := scanPodman(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		t.Logf("%s | %s | %s | %d", it.Category, it.Label, it.Detail, it.Size)
	}
	var found []string
	for _, it := range items {
		if strings.Contains(it.Label, "clean-probe") || strings.Contains(it.Label, "busybox") {
			found = append(found, string(it.Category))
		}
	}
	t.Logf("probe categories: %v", found)

	if os.Getenv("CLEAN_LIVE_REMOVE") == "" {
		return
	}
	for _, it := range items { // only ever the probe resources
		if strings.Contains(it.Label, "clean-probe") || strings.Contains(it.Label, "library/busybox:1.37") {
			if err := it.Remove(context.Background()); err != nil {
				t.Errorf("remove %s: %v", it.Label, err)
			} else {
				t.Logf("removed %s", it.Label)
			}
		}
	}
}
