package scan

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// scanPodman reports the same kinds of resources as scanDocker for Podman.
// Items share the Docker categories and are labelled "(podman)".
func scanPodman(ctx context.Context, _ Options) ([]Item, error) {
	if !have("podman") {
		return nil, skipped("podman not installed")
	}
	podman := func(args ...string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			_, err := run(ctx, 2*time.Minute, "podman", args...)
			return err
		}
	}
	var items []Item
	var errs []error

	// Images that no container uses.
	if out, err := run(ctx, time.Minute, "podman", "images", "--format", "json"); err != nil {
		errs = append(errs, err)
	} else {
		var images []struct {
			ID         string `json:"Id"`
			Names      []string
			Size       int64
			Containers int
			Created    int64
		}
		if err := json.Unmarshal([]byte(out), &images); err != nil {
			errs = append(errs, errors.New("podman: unexpected `images` output"))
		}
		for _, im := range images {
			if im.Containers != 0 {
				continue
			}
			name := strings.Join(im.Names, ", ")
			if name == "" {
				name = "<untagged> " + shortID(im.ID)
			}
			it := Item{
				Category: CatDockerImages,
				Label:    name + " (podman)",
				Size:     im.Size,
				remove:   podman("image", "rm", "--force", im.ID),
			}
			if im.Created > 0 {
				it.ModTime = time.Unix(im.Created, 0)
				it.Detail = "created " + HumanAge(it.ModTime) + " ago"
			}
			items = append(items, it)
		}
	}

	// Containers, stopped and running.
	if out, err := run(ctx, time.Minute, "podman", "ps", "--all", "--size", "--format", "json"); err != nil {
		errs = append(errs, err)
	} else {
		var containers []struct {
			ID     string `json:"Id"`
			Names  []string
			Image  string
			State  string
			Status string
			Size   *struct {
				RwSize int64 `json:"rwSize"`
			}
		}
		if err := json.Unmarshal([]byte(out), &containers); err != nil {
			errs = append(errs, errors.New("podman: unexpected `ps` output"))
		}
		for _, c := range containers {
			name := shortID(c.ID)
			if len(c.Names) > 0 {
				name = c.Names[0]
			}
			it := Item{
				Label:  name + " (" + shortID(c.Image) + ", podman)",
				Detail: c.Status,
				Size:   -1,
			}
			if c.Size != nil {
				it.Size = c.Size.RwSize
			}
			switch c.State {
			case "running", "paused", "restarting", "stopping":
				it.Category = CatDockerRunning
				it.Warning = "running podman container " + name + " will be stopped"
				it.remove = podman("rm", "--force", c.ID)
			default:
				it.Category = CatDockerStopped
				it.remove = podman("rm", c.ID)
			}
			items = append(items, it)
		}
	}

	// Volumes no container uses.
	if out, err := run(ctx, time.Minute, "podman", "volume", "ls", "--filter", "dangling=true", "--format", "json"); err != nil {
		errs = append(errs, err)
	} else {
		var volumes []struct {
			Name       string
			Mountpoint string
		}
		if err := json.Unmarshal([]byte(out), &volumes); err != nil {
			errs = append(errs, errors.New("podman: unexpected `volume ls` output"))
		}
		for _, v := range volumes {
			size := int64(-1)
			if v.Mountpoint != "" && isDir(v.Mountpoint) { // readable for rootless podman
				size = dirSize(ctx, v.Mountpoint)
			}
			items = append(items, Item{
				Category: CatDockerVolumes,
				Label:    shortID(v.Name) + " (podman)",
				Size:     size,
				Warning:  "podman volume " + shortID(v.Name) + " data will be lost",
				remove:   podman("volume", "rm", v.Name),
			})
		}
	}

	return items, errors.Join(errs...)
}
