package builder

import (
	"context"
	_ "embed"
	"fmt"
	"os"
)

// Some projects need a small change of toolchest's own before they build
// or run as toolchest needs them. Such a patch is part of this program,
// and the project is built only at the commit the patch was made for
// (Project.pinnedRef). The llama.cpp patch sets are another thing: they
// come from release repositories (patchset.go).

// skinTokensCommit is the skin-tokens.cpp commit toolchest builds. A newer
// one needs a check of the patch. A var, like the patch, so tests can use a
// local fixture repository.
var skinTokensCommit = "43aac7b0fe45f5cd802365e6964c13bfc5e5fb52"

// skinTokensPatch adds --seed to skintokens-cli, makes it print whether it
// runs on the GPU, and downloads nlohmann/json when cmake does not find it.
//
//go:embed patches/skin-tokens.patch
var skinTokensPatch string

// applyProjectPatch applies the project's own patch to the checkout. The
// next build's forced checkout takes it away again.
func (b *Builder) applyProjectPatch(ctx context.Context, proj Project, srcDir string, logCh chan string) error {
	sendLog(logCh, "==> Applying toolchest's patch")
	f, err := os.CreateTemp("", "toolchest-*.patch")
	if err != nil {
		return fmt.Errorf("toolchest's patch for %s: %w", proj.ID, err)
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(proj.patch)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("toolchest's patch for %s: %w", proj.ID, err)
	}
	if err := b.runCmd(ctx, srcDir, logCh, "", nil, "git", "apply", "--whitespace=nowarn", f.Name()); err != nil {
		return fmt.Errorf("toolchest's patch for %s does not apply: %w", proj.ID, err)
	}
	return nil
}

// CheckoutBusyError is returned when a project that is built one at a time
// is being built already.
type CheckoutBusyError struct {
	Project string
}

func (e *CheckoutBusyError) Error() string {
	return e.Project + " is being built; wait for that build to end"
}

// claimCheckout reserves the checkout of a project with a patch for one
// build. All builds of a project share the checkout, and the forced
// checkout of a second one would take the patch away while the first may
// still compile. The caller calls release when its build has ended or did
// not start. A project without a patch is not limited.
func (b *Builder) claimCheckout(proj Project) (release func(), err error) {
	if proj.patch == "" {
		return func() {}, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.patched[proj.ID] {
		return nil, &CheckoutBusyError{Project: proj.ID}
	}
	b.patched[proj.ID] = true
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.patched, proj.ID)
	}, nil
}
