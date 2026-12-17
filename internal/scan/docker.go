package scan

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// dockerDF mirrors `docker system df -v --format '{{json .}}'`.
type dockerDF struct {
	Images []struct {
		ID           string
		Repository   string
		Tag          string
		Containers   string
		Size         string
		UniqueSize   string
		CreatedSince string
	}
	Containers []struct {
		ID         string
		Image      string
		Names      string
		State      string
		Status     string
		Size       string
		RunningFor string
	}
	Volumes []struct {
		Name   string
		Links  string
		Size   string
		Labels string
	}
	BuildCache []struct {
		InUse string
		Size  string
	}
}

func scanDocker(ctx context.Context, _ Options) ([]Item, error) {
	if !have("docker") {
		return nil, skipped("docker not installed")
	}
	if _, err := run(ctx, 8*time.Second, "docker", "info", "--format", "{{.ServerVersion}}"); err != nil {
		return nil, skipped("docker daemon not reachable")
	}

	out, err := run(ctx, 2*time.Minute, "docker", "system", "df", "-v", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	var df dockerDF
	if err := json.Unmarshal([]byte(out), &df); err != nil {
		return nil, errors.New("docker: unexpected `system df` output: " + err.Error())
	}

	docker := func(args ...string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			_, err := run(ctx, 2*time.Minute, "docker", args...)
			return err
		}
	}

	var items []Item

	// Images with no containers. An image ID can carry several tags; group
	// them so it is removed once.
	type img struct {
		names   []string
		size    int64
		created string
	}
	byID := map[string]*img{}
	var order []string
	for _, im := range df.Images {
		if im.Containers != "0" {
			continue
		}
		e, ok := byID[im.ID]
		if !ok {
			size := parseHumanSize(im.UniqueSize) // space actually freed
			if size < 0 {
				size = parseHumanSize(im.Size)
			}
			e = &img{size: size, created: im.CreatedSince}
			byID[im.ID] = e
			order = append(order, im.ID)
		}
		name := im.Repository + ":" + im.Tag
		if im.Repository == "<none>" || im.Repository == "" {
			name = "<untagged> " + shortID(im.ID)
		}
		e.names = append(e.names, name)
	}
	for _, id := range order {
		e := byID[id]
		items = append(items, Item{
			Category: CatDockerImages,
			Label:    strings.Join(e.names, ", "),
			Detail:   "created " + e.created,
			Size:     e.size,
			remove:   docker("image", "rm", "--force", id),
		})
	}

	for _, c := range df.Containers {
		name := strings.TrimPrefix(c.Names, "/")
		if name == "" {
			name = shortID(c.ID)
		}
		it := Item{
			Label:  name + " (" + shortID(c.Image) + ")",
			Detail: c.Status,
			Size:   parseHumanSize(c.Size),
		}
		switch c.State {
		case "running", "restarting", "paused":
			it.Category = CatDockerRunning
			it.Warning = "running container " + name + " will be stopped"
			it.remove = docker("rm", "--force", c.ID)
		default:
			it.Category = CatDockerStopped
			it.remove = docker("rm", c.ID)
		}
		items = append(items, it)
	}

	for _, v := range df.Volumes {
		if v.Links != "0" {
			continue
		}
		detail := "named"
		if strings.Contains(v.Labels, "com.docker.volume.anonymous") {
			detail = "anonymous"
		}
		items = append(items, Item{
			Category: CatDockerVolumes,
			Label:    shortID(v.Name),
			Detail:   detail,
			Size:     parseHumanSize(v.Size),
			Warning:  "volume " + shortID(v.Name) + " data will be lost",
			remove:   docker("volume", "rm", v.Name),
		})
	}

	var cache int64
	for _, b := range df.BuildCache {
		if b.InUse != "true" {
			if n := parseHumanSize(b.Size); n > 0 {
				cache += n
			}
		}
	}
	if cache > 0 {
		items = append(items, Item{
			Category: CatDockerBuildCch,
			Label:    "BuildKit cache",
			Detail:   itoa(len(df.BuildCache)) + " entries",
			Size:     cache,
			remove:   docker("builder", "prune", "--all", "--force"),
		})
	}
	return items, nil
}

// shortID shortens long hex IDs (sha256:..., volume hashes) for display.
func shortID(id string) string {
	s := strings.TrimPrefix(id, "sha256:")
	if len(s) == 64 && strings.Trim(s, "0123456789abcdef") == "" {
		return s[:12]
	}
	return id
}
