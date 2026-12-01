package api

import (
	"encoding/hex"
	"testing"
)

func TestRandomHex(t *testing.T) {
	a, b := randomHex(8), randomHex(8)
	if len(a) != 16 || a == b {
		t.Fatalf("randomHex(8) = %q, %q", a, b)
	}
	if _, err := hex.DecodeString(a); err != nil {
		t.Errorf("not hex: %q", a)
	}
}
