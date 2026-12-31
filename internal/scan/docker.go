package scan

import (
	"context"
	"strconv"
	"strings"
	"time"

	"ximium/internal/catalog"
	"ximium/internal/docker"
	"ximium/internal/sys"
)

// scanDocker lists containers and images. When Docker is not running the
// list is simply empty.
func scanDocker(ctx context.Context, _ *sys.System) ([]Item, error) {
	if !docker.Up(ctx) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cs, err := docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	var out []Item
	for i := range cs {
		c := &cs[i]
		it := Item{ID: "container:" + c.ID[:min(12, len(c.ID))], Kind: catalog.Service, Name: c.Name(), Source: "container", When: c.Created, Brand: "docker", Tags: "docker container " + c.Image}
		if t := catalog.Image(c.Image); t != nil {
			it.use(t)
			it.Kind = catalog.Service
		}
		if j := strings.LastIndexByte(c.Image, ':'); j > strings.LastIndexByte(c.Image, '/') {
			it.Version = c.Image[j+1:]
		}
		it.fact("Image", c.Image)
		it.fact("Status", c.Status)
		if p := c.Labels["com.docker.compose.project"]; p != "" {
			it.fact("Compose project", p)
			it.Tags += " " + p
		}
		t, port := catalog.Get(it.Tool), 0
		for _, p := range c.Ports { // in no particular order
			if p.PublicPort == 0 || p.Type != "tcp" {
				continue
			}
			if t != nil && t.Run != nil && p.PrivatePort == t.Run.Port {
				port = p.PublicPort
				break
			}
			if port == 0 || p.PublicPort < port {
				port = p.PublicPort
			}
		}
		if port > 0 {
			it.x("port", strconv.Itoa(port))
		}
		it.x("container", c.ID)
		it.x("state", c.State)
		out = append(out, it)
	}
	imgs, err := docker.Images(ctx)
	if err != nil {
		return out, err
	}
	for _, m := range imgs {
		if len(m.RepoTags) == 0 || m.RepoTags[0] == "<none>:<none>" {
			continue
		}
		name, tag := m.RepoTags[0], ""
		if j := strings.LastIndexByte(name, ':'); j > strings.LastIndexByte(name, '/') {
			name, tag = name[:j], name[j+1:]
		}
		it := Item{ID: "image:" + m.RepoTags[0], Kind: catalog.Package, Name: name, Version: tag, Source: "image", Size: m.Size, When: m.Created, Brand: "docker", Tags: "docker image", Blurb: "Docker image"}
		if t := catalog.Image(name); t != nil && t.Brand != "" {
			it.Brand = t.Brand
		}
		it.x("image", m.RepoTags[0])
		out = append(out, it)
	}
	return out, nil
}
