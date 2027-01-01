package radiance

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// Radiance models that a repo has in parts (#1126).
//
// Some publishers cut a large .rad file by bytes, and say
// "cat model.rad.part-* > model.rad" in the model card. On 2027-01-01, 26
// repos did so, with the names "model.rad.part-00" (22), "model.rad.part-000"
// (3) and "model.rad.part0" (1). One of them counts from 1.
//
// Names such as "model-part-00.rad" are not parts of that kind: each is a
// .rad file of its own, with a header, for rad-convert --reuse. Put one after
// the other they make no model.

var radPartName = regexp.MustCompile(`^(.+\.rad)\.part(-?)(\d{1,6})$`)

// radPart is one part of a .rad file.
type radPart struct {
	modelsource.RepoFile
	dash   string
	digits string
	n      int
}

// JoinParts gives a repo's file list with the parts of each .rad file as that
// one file (RepoFile.Parts). The parts themselves are not in the result.
// problems says, by the name of the file, why some parts do not make one: the
// names show that a part is missing, or there are two of it. A missing last
// part does not show in the names; the header tells it (RadFileBytes).
//
// When the repo also has the whole file, the parts are left out.
func JoinParts(files []modelsource.RepoFile) (out []modelsource.RepoFile, problems map[string]string) {
	sets := map[string][]radPart{}
	whole := map[string]bool{}
	var names []string
	for _, f := range files {
		m := radPartName.FindStringSubmatch(f.Path)
		if m == nil {
			out = append(out, f)
			whole[f.Path] = true
			continue
		}
		n, _ := strconv.Atoi(m[3]) // at most six digits
		if sets[m[1]] == nil {
			names = append(names, m[1])
		}
		sets[m[1]] = append(sets[m[1]], radPart{RepoFile: f, dash: m[2], digits: m[3], n: n})
	}
	problems = map[string]string{}
	for _, name := range names {
		if whole[name] {
			continue
		}
		parts := sets[name]
		slices.SortStableFunc(parts, func(a, b radPart) int { return a.n - b.n })
		joined := modelsource.RepoFile{Path: name}
		for _, p := range parts {
			joined.Parts = append(joined.Parts, p.RepoFile)
			joined.Size += p.Size
		}
		if problem := partsProblem(parts); problem != "" {
			problems[name] = problem
		}
		out = append(out, joined)
	}
	return out, problems
}

// partsProblem says why sorted parts do not make a file, "" when their names
// show nothing against it.
func partsProblem(parts []radPart) string {
	first := parts[0]
	label := func(n int) string { return fmt.Sprintf("%0*d", len(first.digits), n) }
	if first.n > 1 {
		return "The repo lacks the parts before " + label(first.n) + "."
	}
	var missing []string
	for i, p := range parts[1:] {
		before := parts[i]
		switch {
		case p.n == before.n:
			return "The repo has part " + label(p.n) + " twice."
		case p.dash != before.dash:
			return "The repo names the parts in two ways."
		}
		for n := before.n + 1; n < p.n; n++ {
			if len(missing) == maxMissingNamed {
				return fmt.Sprintf("The repo lacks the parts %s and more.", strings.Join(missing, ", "))
			}
			missing = append(missing, label(n))
		}
	}
	switch len(missing) {
	case 0:
		return ""
	case 1:
		return "The repo lacks part " + missing[0] + "."
	}
	last := len(missing) - 1
	return fmt.Sprintf("The repo lacks the parts %s and %s.", strings.Join(missing[:last], ", "), missing[last])
}

// maxMissingNamed is how many missing parts a message names.
const maxMissingNamed = 5
