// Package hwtest holds hardware fixtures that tests in several packages
// share. Only test files import it.
//
// It imports internal/models, so a test in package models that uses it
// must be in the external test package (package models_test), or the
// imports form a cycle.
package hwtest

import "github.com/tmac1973/llama-toolchest/internal/models"

// A4000MiB is the VRAM an RTX A4000 reports, in MiB.
const A4000MiB = 16376

// ThreeCards returns three RTX A4000 cards, indexes 0 to 2, the way
// compute2 has them, on a machine with 16 logical cores and 64 GiB of
// RAM. Each call returns a new value, so a test can change it.
func ThreeCards() models.Hardware {
	hw := models.Hardware{LogicalCores: 16, RAMTotalMiB: 64 * 1024}
	for i := range 3 {
		hw.GPUs = append(hw.GPUs, models.GPUSpec{Index: i, Name: "RTX A4000", VRAMTotalMiB: A4000MiB})
	}
	return hw
}
