package containerapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// ImageInspect holds the identifying fields returned by GET /images/{ref}/json.
type ImageInspect struct {
	ID          string   `json:"Id"`
	RepoDigests []string `json:"RepoDigests"`
	Config      struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

// InspectImage returns metadata for a locally present image ref.
func (c *Client) InspectImage(ctx context.Context, ref string) (ImageInspect, error) {
	var out ImageInspect
	if err := c.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil, nil, &out); err != nil {
		return ImageInspect{}, err
	}
	return out, nil
}

// ImageExists reports whether the engine has the image ref locally.
func (c *Client) ImageExists(ctx context.Context, ref string) (bool, error) {
	err := c.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json", nil, nil, nil)
	switch {
	case err == nil:
		return true, nil
	case IsNotFound(err):
		return false, nil
	}
	return false, err
}

// LocalImage is an image the engine has.
type LocalImage struct {
	ID string
	// Tags are the image's tags in the repository that was asked for,
	// such as "0.2.44-cuda13".
	Tags []string
	// Size is what the engine says the image takes on the disk, in bytes.
	Size int64
}

// ListImages returns the images of a repository, such as
// "ghcr.io/niko1221/strata", that the engine has. An image without a tag
// there is left out. It compares the names itself: Docker leaves out
// docker.io in a tag, also in what its own filter compares, and Podman
// does not.
func (c *Client) ListImages(ctx context.Context, repo string) ([]LocalImage, error) {
	all, err := c.taggedImages(ctx)
	if err != nil {
		return nil, err
	}
	return imagesOf(all, repo), nil
}

// taggedImage is an image in the engine's list, with its full names.
type taggedImage struct {
	ID       string   `json:"Id"`
	RepoTags []string `json:"RepoTags"`
	Size     int64    `json:"Size"`
}

// taggedImages reads GET /images/json.
func (c *Client) taggedImages(ctx context.Context) (all []taggedImage, err error) {
	err = c.doJSON(ctx, http.MethodGet, "/images/json", nil, nil, &all)
	return all, err
}

// imagesOf returns the images of a repository, in a list of its own.
func imagesOf(all []taggedImage, repo string) []LocalImage {
	var out []LocalImage
	for _, raw := range all {
		img := LocalImage{ID: raw.ID, Size: raw.Size}
		for _, ref := range raw.RepoTags {
			if name, tag := SplitRef(ref); QualifyRef(name) == QualifyRef(repo) {
				img.Tags = append(img.Tags, tag)
			}
		}
		if len(img.Tags) > 0 {
			out = append(out, img)
		}
	}
	return out
}

// RemoveImage deletes the image with a name. When the image has other names
// too, only this one goes. The engine refuses it while a container uses the
// image, also a stopped one. An image that is not there is no error.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	err := c.doJSON(ctx, http.MethodDelete, "/images/"+url.PathEscape(ref), nil, nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// PullProgress is one progress line of an image pull.
type PullProgress struct {
	// ID is the layer, "" for lines about the whole image.
	ID     string
	Status string
	// Current and Total are bytes of this layer; 0 when not sent.
	Current, Total int64
}

// PullImage pulls ref, calling progress (when not nil) for every line the
// engine sends. A ref without a registry gets docker.io, since Podman
// refuses short names it cannot resolve without asking.
func (c *Client) PullImage(ctx context.Context, ref string, progress func(PullProgress)) error {
	name, tag := SplitRef(QualifyRef(ref))
	q := url.Values{"fromImage": {name}}
	if tag != "" {
		q.Set("tag", tag)
	}
	resp, err := c.do(ctx, http.MethodPost, "/images/create", q, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return readPullStream(resp.Body, progress)
}

// readPullStream reads the JSON lines of an image pull. A line with an
// error field ends the pull with that error.
func readPullStream(r io.Reader, progress func(PullProgress)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg struct {
			ID             string `json:"id"`
			Status         string `json:"status"`
			Error          string `json:"error"`
			ProgressDetail struct {
				Current int64 `json:"current"`
				Total   int64 `json:"total"`
			} `json:"progressDetail"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if msg.Error != "" {
			return fmt.Errorf("pulling the image: %s", msg.Error)
		}
		if progress != nil {
			progress(PullProgress{ID: msg.ID, Status: msg.Status, Current: msg.ProgressDetail.Current, Total: msg.ProgressDetail.Total})
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("pulling the image: %w", err)
	}
	return nil
}

// QualifyRef puts docker.io/ in front of a ref that names no registry
// ("stilldeadcode/radiance:2.4.1" → "docker.io/stilldeadcode/radiance:2.4.1").
// A first part with a dot or a port, or "localhost", is a registry.
func QualifyRef(ref string) string {
	first, _, hasSlash := strings.Cut(ref, "/")
	if hasSlash && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return ref
	}
	if !hasSlash {
		return "docker.io/library/" + ref
	}
	return "docker.io/" + ref
}

// SplitRef splits an image's name from its tag or digest: "name:tag" at the
// tag's colon, which comes after the last slash (a registry port's colon does
// not), and "name@sha256:..." at the @. With both, the digest wins: it says
// exactly which image, and Podman takes only one of them.
func SplitRef(ref string) (name, tag string) {
	name, digest, _ := strings.Cut(ref, "@")
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, tag = name[:i], name[i+1:]
	}
	if digest != "" {
		tag = digest
	}
	return name, tag
}

// ImagePuller is the part of the engine API EnsureImage uses.
type ImagePuller interface {
	ImageExists(ctx context.Context, ref string) (bool, error)
	PullImage(ctx context.Context, ref string, progress func(PullProgress)) error
}

// EnsureImage pulls ref unless the engine has it. logf (when not nil)
// gets progress lines: the pull's own messages, and each layer at every
// 10 % step.
func EnsureImage(ctx context.Context, eng ImagePuller, ref string, logf func(string)) error {
	ok, err := eng.ImageExists(ctx, ref)
	if err != nil {
		return fmt.Errorf("look for image %s: %w", ref, err)
	}
	if ok {
		return nil
	}
	if logf == nil {
		logf = func(string) {}
	}
	logf("Pulling image " + ref)
	// A layer is downloaded, and then unpacked. Each has its own progress.
	type stage struct{ id, status string }
	steps := map[stage]int64{}
	err = eng.PullImage(ctx, ref, func(p PullProgress) {
		if p.ID == "" {
			logf(p.Status)
			return
		}
		at := stage{p.ID, p.Status}
		last, seen := steps[at]
		if p.Total <= 0 {
			// Docker 29 gives only the seconds that it unpacks a layer.
			if p.Status == "Extracting" && !seen {
				steps[at] = 0
				logf("Extracting: layer " + p.ID)
			}
			return
		}
		step := p.Current * 10 / p.Total
		if seen && step <= last {
			return
		}
		steps[at] = step
		logf(fmt.Sprintf("%s: layer %s %d%%", p.Status, p.ID, step*10))
	})
	if err != nil {
		return fmt.Errorf("pull image %s: %w", ref, err)
	}
	logf("Pulled image " + ref)
	return nil
}
