// Package managed has what the engines share that toolchest runs in
// containers of the same kind (Basalt, and Strata from #1046): where a
// container runs and what limits it, the folder of an instance, and the
// versions of an image. What an instance is made of is the engine's own.
//
// Radiance does not use it: its containers need more rights, and their
// folders have another form.
package managed

import (
	"fmt"
	"os"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

const (
	// imageID is the user and the group of a container when toolchest can
	// give files to another user. It is not root, and no user of the host
	// needs to have it.
	imageID = 1000
	// pidsLimit counts threads too: an engine can start several per CPU
	// core. It is the limit that Basalt's documentation has.
	pidsLimit = 2048
)

// Place is where an engine's containers run: the placement that Radiance
// uses too, and the user of the container.
type Place struct {
	radiance.Placement
	// User is the container's user, "uid:gid".
	User string
	// OwnerUID and OwnerGID own the instance folder, as WriteFolder takes
	// them; -1 leaves the owner as it is.
	OwnerUID, OwnerGID int
}

// NewPlace returns the place of an engine's containers in a placement.
func NewPlace(p radiance.Placement) Place {
	out := Place{Placement: p}
	out.User, out.OwnerUID, out.OwnerGID = ContainerUser(p.Rootless, p.Mode == radiance.PlaceHost, os.Getuid(), os.Getgid())
	return out
}

// ContainerUser returns the user a container runs as, and the owner that
// makes the instance folder writable for it. uid and gid are toolchest's
// own.
//
// A toolchest that is root, as in its own container, gives the folder to
// the user imageID. One that is not root cannot do that, so the container
// runs as toolchest's user instead: on a rootless engine, that is the
// container's root.
func ContainerUser(rootless, hostInstall bool, uid, gid int) (user string, ownerUID, ownerGID int) {
	switch {
	case !hostInstall || uid == 0:
		return fmt.Sprintf("%d:%d", imageID, imageID), imageID, imageID
	case rootless:
		return "0:0", -1, -1
	}
	return fmt.Sprintf("%d:%d", uid, gid), -1, -1
}

// LimitedSpec is a container of image as the place's user, with no rights
// that such an engine does not need. The engine can write only to its
// mounts and /tmp.
func (p Place) LimitedSpec(name, image string) containerapi.CreateSpec {
	return containerapi.CreateSpec{
		Name: name, Image: image, User: p.User, Init: true,
		ReadOnlyRootfs: true,
		Tmpfs:          map[string]string{"/tmp": ""},
		CapDrop:        []string{"ALL"},
		PidsLimit:      pidsLimit,
		SecurityOpt:    []string{"no-new-privileges"},
	}
}
