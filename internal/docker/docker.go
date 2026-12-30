// Package docker talks to the Docker engine directly over its local pipe,
// which answers in milliseconds where the docker command takes a second.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var client = &http.Client{Transport: &http.Transport{
	DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
	DisableKeepAlives: true,
}}

// Do makes one request. out may be nil, a pointer to decode JSON into, or a
// func(io.Reader) error for streams.
func Do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		var e struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return errors.New(e.Message)
		}
		return fmt.Errorf("docker answered %s", res.Status)
	}
	switch o := out.(type) {
	case nil:
		return nil
	case func(io.Reader) error:
		return o(res.Body)
	default:
		return json.NewDecoder(res.Body).Decode(o)
	}
}

// Up reports whether the engine answers.
func Up(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	return Do(ctx, "GET", "/_ping", nil, func(io.Reader) error { return nil }) == nil
}

// Container is one entry of the container list.
type Container struct {
	ID      string `json:"Id"`
	Names   []string
	Image   string
	State   string
	Status  string
	Created int64
	Ports   []struct {
		IP          string
		PrivatePort int
		PublicPort  int
		Type        string
	}
	Labels map[string]string
}

// Name is the container's name without the leading slash.
func (c *Container) Name() string {
	if len(c.Names) == 0 {
		return c.ID[:min(12, len(c.ID))]
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

// Image is one entry of the image list.
type Image struct {
	ID         string `json:"Id"`
	RepoTags   []string
	Size       int64
	Created    int64
	Containers int
}

// Containers lists all containers, running or not.
func Containers(ctx context.Context) (out []Container, err error) {
	err = Do(ctx, "GET", "/containers/json?all=1", nil, &out)
	return
}

// Images lists local images.
func Images(ctx context.Context) (out []Image, err error) {
	err = Do(ctx, "GET", "/images/json", nil, &out)
	return
}

// Spec is a container to create.
type Spec struct {
	Name    string
	Image   string
	Ports   map[string]string // host -> container
	Volumes map[string]string // volume -> path
	Env     map[string]string
}

// Pull downloads an image, reporting overall progress from 0 to 1.
func Pull(ctx context.Context, ref string, progress func(frac float64, line string)) error {
	name, tag := ref, "latest"
	if i := strings.LastIndexByte(ref, ':'); i > strings.LastIndexByte(ref, '/') {
		name, tag = ref[:i], ref[i+1:]
	}
	q := url.Values{"fromImage": {name}, "tag": {tag}}
	return Do(ctx, "POST", "/images/create?"+q.Encode(), nil, func(r io.Reader) error {
		dec := json.NewDecoder(r)
		type layer struct{ cur, total int64 }
		layers := map[string]layer{}
		for {
			var m struct {
				ID, Status, Error string
				ProgressDetail    struct{ Current, Total int64 }
			}
			if err := dec.Decode(&m); err == io.EOF {
				return nil
			} else if err != nil {
				return err
			}
			if m.Error != "" {
				return errors.New(m.Error)
			}
			line := ""
			switch {
			case m.Status == "Downloading" && m.ProgressDetail.Total > 0:
				layers[m.ID] = layer{m.ProgressDetail.Current, m.ProgressDetail.Total}
			case m.Status == "Download complete" || m.Status == "Pull complete" || m.Status == "Already exists":
				l := layers[m.ID]
				l.cur = l.total
				layers[m.ID] = l
			case m.Status == "Extracting" || m.Status == "Waiting" || m.Status == "Verifying Checksum" || m.Status == "Pulling fs layer":
			default:
				line = m.Status
			}
			var cur, total int64
			for _, l := range layers {
				cur, total = cur+l.cur, total+l.total
			}
			frac := -1.0
			if total > 0 {
				frac = float64(cur) / float64(total)
			}
			progress(frac, line)
		}
	})
}

// Create makes a container that only listens on this PC and comes back after
// a restart of Docker.
func Create(ctx context.Context, s Spec) (string, error) {
	exposed, binds := map[string]any{}, map[string]any{}
	for h, c := range s.Ports {
		exposed[c+"/tcp"] = struct{}{}
		binds[c+"/tcp"] = []map[string]string{{"HostIp": "127.0.0.1", "HostPort": h}}
	}
	var vols, env []string
	for v, p := range s.Volumes {
		vols = append(vols, v+":"+p)
	}
	for k, v := range s.Env {
		env = append(env, k+"="+v)
	}
	body := map[string]any{
		"Image": s.Image, "ExposedPorts": exposed, "Env": env,
		"HostConfig": map[string]any{"PortBindings": binds, "Binds": vols, "RestartPolicy": map[string]any{"Name": "unless-stopped"}},
	}
	var r struct {
		ID string `json:"Id"`
	}
	err := Do(ctx, "POST", "/containers/create?name="+url.QueryEscape(s.Name), body, &r)
	return r.ID, err
}

// Start, Stop and Remove act on a container.
func Start(ctx context.Context, id string) error {
	return Do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/start", nil, nil)
}
func Stop(ctx context.Context, id string) error {
	return Do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/stop?t=10", nil, nil)
}
func Remove(ctx context.Context, id string) error {
	return Do(ctx, "DELETE", "/containers/"+url.PathEscape(id), nil, nil)
}

// RemoveImage deletes an image that no container uses.
func RemoveImage(ctx context.Context, id string) error {
	return Do(ctx, "DELETE", "/images/"+strings.ReplaceAll(url.PathEscape(id), "%2F", "/"), nil, nil)
}

// Logs returns the end of a container's output.
func Logs(ctx context.Context, id string, lines int) (string, error) {
	var b bytes.Buffer
	err := Do(ctx, "GET", fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&tail=%d", url.PathEscape(id), lines), nil, func(r io.Reader) error {
		return demux(&b, io.LimitReader(r, 4<<20))
	})
	return b.String(), err
}

// demux strips the 8-byte frame headers Docker puts before each chunk, unless
// the container has a terminal, in which case there are none.
func demux(w io.Writer, r io.Reader) error {
	all, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	for p := 0; p < len(all); {
		if p+8 > len(all) || all[p] > 2 || all[p+1] != 0 || all[p+2] != 0 || all[p+3] != 0 {
			_, err := w.Write(all[p:])
			return err
		}
		n := int(all[p+4])<<24 | int(all[p+5])<<16 | int(all[p+6])<<8 | int(all[p+7])
		end := min(p+8+n, len(all))
		if _, err := w.Write(all[p+8 : end]); err != nil {
			return err
		}
		p = end
	}
	return nil
}
