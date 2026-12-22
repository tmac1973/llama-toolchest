package hwtest

import "testing"

func TestThreeCardsIsANewValueEachCall(t *testing.T) {
	a := ThreeCards()
	a.GPUs[0].ReservedMiB = 1
	b := ThreeCards()
	if len(b.GPUs) != 3 || b.GPUs[0].ReservedMiB != 0 {
		t.Errorf("a change to one fixture shows in the next: %+v", b.GPUs)
	}
	for i, g := range b.GPUs {
		if g.Index != i || g.VRAMTotalMiB != A4000MiB || g.IsIGPU {
			t.Errorf("card %d = %+v", i, g)
		}
	}
}
