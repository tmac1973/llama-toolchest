package strata

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// ImageRepo is Strata's own image. Its tags are "<version>-<flavor>". There
// are "latest" tags too, but each instance pins a version.
const ImageRepo = "ghcr.io/niko1221/strata"

// TestedVersion is the version of a new instance: the one that this
// toolchest was tested with.
const TestedVersion = "0.2.44"

// The flavors of the image. Each is a build for some GPUs.
const (
	FlavorCUDA = "cuda13"
	// FlavorRDNA4 is for the Radeon RX 9000 series, FlavorRDNA3 for the
	// RX 7000 series.
	FlavorRDNA4 = "rocm-gfx120x"
	FlavorRDNA3 = "rocm-gfx110x"
)

// minNVIDIADriver is the oldest driver branch that has CUDA 13.
const minNVIDIADriver = 580

var flavors = map[string]string{
	"sm_75": FlavorCUDA, "sm_86": FlavorCUDA, "sm_89": FlavorCUDA, "sm_120": FlavorCUDA,
	"gfx1200": FlavorRDNA4, "gfx1201": FlavorRDNA4,
	"gfx1100": FlavorRDNA3, "gfx1101": FlavorRDNA3, "gfx1102": FlavorRDNA3,
}

// FlavorFor returns the flavor of the image for a GPU, or an error that says
// why there is none.
func FlavorFor(gpu monitor.GPUInfo) (string, error) {
	if gpu.IsIGPU {
		return "", errors.New("Strata does not run on a GPU that is part of the CPU.")
	}
	flavor := flavors[gpu.Arch]
	if flavor == "" {
		return "", fmt.Errorf("Strata does not support this GPU (%s).", gpuKind(gpu))
	}
	if flavor == FlavorCUDA {
		// A version that is not known is accepted: the start then shows the
		// engine's own message.
		major, _, _ := strings.Cut(gpu.Driver, ".")
		if n, err := strconv.Atoi(major); err == nil && n < minNVIDIADriver {
			return "", fmt.Errorf("Strata needs NVIDIA driver %d or newer. This machine has %s.", minNVIDIADriver, gpu.Driver)
		}
	}
	return flavor, nil
}

// Supported returns nil when Strata runs on at least one of the GPUs. An
// instance names its GPUs, so others next to them do not matter. Else the error is
// the reason for the GPU that comes closest: one that only needs a newer
// driver, then one that is not part of the CPU.
func Supported(gpus []monitor.GPUInfo) error {
	reason, closest := errors.New("Strata needs a GPU, and llama-toolchest sees none on this machine."), 0
	for _, gpu := range gpus {
		_, err := FlavorFor(gpu)
		if err == nil {
			return nil
		}
		near := 1
		if !gpu.IsIGPU {
			near = 2
			if flavors[gpu.Arch] != "" {
				near = 3
			}
		}
		if near > closest {
			reason, closest = err, near
		}
	}
	return reason
}

func gpuKind(gpu monitor.GPUInfo) string {
	if gpu.Arch == "" {
		return "its architecture is not known"
	}
	return gpu.Arch
}

// Releases are the releases of the image in one flavor.
func Releases(flavor string) managed.Releases {
	return managed.Releases{Repo: ImageRepo, Suffix: "-" + flavor}
}

// Image is the image of a version in one flavor.
func Image(version, flavor string) string {
	return ImageRepo + ":" + version + "-" + flavor
}

// flavorGPUs names the GPUs of each flavor for people.
var flavorGPUs = map[string]string{
	FlavorCUDA:  "NVIDIA GPUs",
	FlavorRDNA4: "the Radeon RX 9000 series",
	FlavorRDNA3: "the Radeon RX 7000 series",
}

// ImageFlavor is the flavor of an image of ImageRepo, "" for any other image
// and for a tag that does not say it.
func ImageFlavor(image string) string {
	ref, _, _ := strings.Cut(image, "@")
	tag, ok := strings.CutPrefix(ref, ImageRepo+":")
	if !ok {
		return ""
	}
	for flavor := range flavorGPUs {
		if strings.HasSuffix(tag, "-"+flavor) {
			return flavor
		}
	}
	return ""
}

// CheckImage refuses GPUs that need different images, and an image of
// ImageRepo that is a build for other GPUs than these. It cannot tell for any
// other image.
func CheckImage(image string, gpus []monitor.GPUInfo) error {
	var needs string // of the first GPU
	for i, gpu := range gpus {
		flavor, err := FlavorFor(gpu)
		if err != nil {
			return err
		}
		if i == 0 {
			needs = flavor
		}
		if flavor != needs {
			return fmt.Errorf("One instance cannot use GPU %d and GPU %d. GPU %d needs an image for %s, and GPU %d one for %s.",
				gpus[0].Index, gpu.Index, gpus[0].Index, flavorGPUs[needs], gpu.Index, flavorGPUs[flavor])
		}
	}
	if has := ImageFlavor(image); has != "" && needs != "" && has != needs {
		return fmt.Errorf("The image %s is for %s. GPU %d needs an image for %s, whose name ends in -%s.", image, flavorGPUs[has], gpus[0].Index, flavorGPUs[needs], needs)
	}
	return nil
}

// ImageLister lists the images that are on the machine.
type ImageLister interface {
	ListImages(ctx context.Context, repo string) ([]containerapi.LocalImage, error)
}

// InstalledImage is the image that scans the library: the newest installed
// version, in the flavor of the first GPU that has one. It is "" when there
// is none.
func InstalledImage(ctx context.Context, eng ImageLister, gpus []monitor.GPUInfo) (string, error) {
	var tags []string
	for i, gpu := range gpus {
		if i == 0 {
			images, err := eng.ListImages(ctx, ImageRepo)
			if err != nil {
				return "", err
			}
			for _, img := range images {
				tags = append(tags, img.Tags...)
			}
		}
		flavor, err := FlavorFor(gpu)
		if err != nil {
			continue
		}
		if versions := Releases(flavor).Versions(tags); len(versions) > 0 {
			return Releases(flavor).Image(versions[0]), nil
		}
	}
	return "", nil
}

// ImageLooker lists the images that are on the machine, and looks one up.
type ImageLooker interface {
	ImageLister
	InspectImage(ctx context.Context, ref string) (containerapi.ImageInspect, error)
}

// OldImages are the images of ImageRepo on the machine that no instance uses:
// not as its image, and not as the one that Roll back returns to. An
// instance can name an image in another way, such as by its digest, so the
// IDs decide.
func OldImages(ctx context.Context, eng ImageLooker, insts []Instance) ([]containerapi.LocalImage, error) {
	images, err := eng.ListImages(ctx, ImageRepo)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, inst := range insts {
		used[inst.Image], used[inst.PrevImage] = true, true
	}
	delete(used, "")
	images = slices.DeleteFunc(images, func(img containerapi.LocalImage) bool {
		return slices.ContainsFunc(img.Tags, func(tag string) bool { return used[ImageRepo+":"+tag] })
	})
	for ref := range used {
		if len(images) == 0 {
			break
		}
		info, err := eng.InspectImage(ctx, ref)
		if containerapi.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		images = slices.DeleteFunc(images, func(img containerapi.LocalImage) bool { return img.ID == info.ID })
	}
	return images, nil
}
