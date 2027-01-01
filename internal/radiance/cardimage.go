package radiance

import (
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// stockImage is the Radiance image llama-toolchest runs.
const stockImage = "stilldeadcode/radiance"

var (
	// imageName finds what can be the name of a container image with a tag
	// or a digest: [registry/]path[:tag][@digest]. cardImages looks at the
	// characters around it.
	imageName = regexp.MustCompile(`((?:[a-z0-9][a-z0-9.-]*(?::[0-9]+)?/)?[a-z0-9][a-z0-9._-]*(?:/[a-z0-9][a-z0-9._-]*)*)((?::[A-Za-z0-9_][A-Za-z0-9._-]*)?)((?:@sha256:[0-9a-f]{64})?)`)
	// imageLine is a line that gives an image: of a compose file, a list of
	// a card, or a variable of a script.
	imageLine = regexp.MustCompile(`(?i)^(?:[-*>]\s+)?(?:export\s+)?(?:\*\*)?(?:\w*_)?image(?:\*\*)?\s*[:=]`)
	// engineCommand is a command that runs, gets or makes a container.
	engineCommand = regexp.MustCompile(`(?:^|[\s;&|(\x60])(?:docker|podman)(?:\s+container|\s+image)?\s+(?:run|pull|create)\s`)
	// stockName is the stock image in a command or an image: line, also
	// without a tag.
	stockName = regexp.MustCompile(`(?:^|[\s"'\x60=/])` + stockImage + `(?:[\s"'\x60:@]|$)`)
	// otherProgram is a command that starts one of Radiance's tools in the
	// image, such as rad-convert, and serves no model.
	otherProgram = regexp.MustCompile(`--entrypoint[\s=]+["']?\S*rad-`)
	// radianceProgram is a command that runs Radiance, or has a .rad file.
	radianceProgram = regexp.MustCompile(`(?:^|[\s"'=/])(?:radiance|rad-[a-z]+)["']?(?:\s|$)|\.rad(?:\W|$)`)
)

// CardImage finds the container image that a model card runs its model with,
// by its full name, when that is not the stock one; ref is "" when the card
// names none. local says that only the card's author has the image: its name
// has no registry that others can reach.
//
// An image counts only with a tag or a digest. The names that count first
// are those of commands, of image: lines, and of a line with nothing else.
// When these have only the stock image, that is what the card runs, and its
// text can name others to compare with. A name in the text needs its
// registry, because a Git host writes a branch as "owner/radiance:branch".
//
// The image's own name has "radiance" in it, or a command runs Radiance in
// it: a card can also have a command for another engine or a chat page.
func CardImage(card string) (ref string, local bool) {
	var served, tools, text []string
	stock := false
	for _, line := range strings.Split(lineJoin.ReplaceAllString(card, " "), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "FROM ") {
			continue // what an image is built from
		}
		command := engineCommand.MatchString(line)
		uses := command || imageLine.MatchString(line)
		stock = stock || uses && stockName.MatchString(line)
		for _, name := range cardImages(line) {
			switch {
			case isStockImage(name):
			case !uses && line != name:
				text = append(text, name)
			case !ofRadiance(name) && !(command && radianceProgram.MatchString(line)):
			case otherProgram.MatchString(line):
				tools = append(tools, name)
			default:
				served = append(served, name)
			}
		}
	}
	if stock && len(served) == 0 {
		return "", false
	}
	all := served
	for _, name := range text {
		used := func(n string) bool { return imageRepo(n) == imageRepo(name) }
		if hasRegistry(name) && (ofRadiance(name) || slices.ContainsFunc(tools, used)) {
			all = append(all, name)
		}
	}
	all = append(all, tools...)
	for _, want := range []func(string) bool{
		func(n string) bool { return !isLocalImage(n) && ofRadiance(n) },
		func(n string) bool { return !isLocalImage(n) },
		isLocalImage,
	} {
		if i := slices.IndexFunc(all, want); i >= 0 {
			return all[i], isLocalImage(all[i])
		}
	}
	return "", false
}

// cardImages finds the image names in a line of a card. A name without a
// slash counts only when it is one of Radiance: anything with a colon looks
// like it, such as 8000:8000.
func cardImages(line string) []string {
	var out []string
	for _, m := range imageName.FindAllStringSubmatchIndex(line, -1) {
		name, tag, digest := line[m[2]:m[3]], line[m[4]:m[5]], line[m[6]:m[7]]
		if tag == "" && digest == "" || !strings.Contains(name, "/") && !ofRadiance(name) {
			continue
		}
		// Part of a path, a link or another word.
		if m[0] > 0 && strings.ContainsRune("/.-_:@$}", rune(line[m[0]-1])) || m[0] > 0 && isWordByte(line[m[0]-1]) {
			continue
		}
		if m[1] < len(line) && (strings.ContainsRune("/:@", rune(line[m[1]])) || isWordByte(line[m[1]])) {
			continue
		}
		if digest != "" {
			tag = "" // Podman takes only one of them
		}
		out = append(out, name+strings.TrimRight(tag, ".-")+digest)
	}
	return out
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// imageRepo is an image's name without the tag, the digest and Docker Hub's
// registry.
func imageRepo(ref string) string {
	name, _ := containerapi.SplitRef(ref)
	return strings.TrimPrefix(strings.TrimPrefix(name, "index."), "docker.io/")
}

func isStockImage(ref string) bool { return imageRepo(ref) == stockImage }

// ofRadiance reports whether an image's own name has "radiance" in it.
func ofRadiance(ref string) bool {
	repo := imageRepo(ref)
	return strings.Contains(repo[strings.LastIndex(repo, "/")+1:], "radiance")
}

// hasRegistry reports whether an image's name starts with its registry.
func hasRegistry(ref string) bool {
	first, _, ok := strings.Cut(ref, "/")
	return ok && (strings.ContainsAny(first, ".:") || first == "localhost")
}

// isLocalImage reports whether an image is only on the machine of who named
// it: localhost is what Podman calls an image that was built there.
func isLocalImage(ref string) bool {
	first, _, ok := strings.Cut(ref, "/")
	return !ok || first == "localhost" || strings.HasPrefix(first, "localhost:")
}
