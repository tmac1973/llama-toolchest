package syncmap

import (
	"testing"
	"time"
)

func TestTTL(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	var c TTL[string, int]
	c.now = func() time.Time { return now }
	if _, ok := c.Get("a", time.Minute); ok {
		t.Fatal("zero TTL has a value")
	}
	c.Set("a", 1)
	now = now.Add(30 * time.Second)
	if v, ok := c.Get("a", time.Minute); !ok || v != 1 {
		t.Errorf("young value: %d %v", v, ok)
	}
	if _, age, ok := c.Lookup("a"); !ok || age != 30*time.Second {
		t.Errorf("lookup age = %v %v", age, ok)
	}
	// The caller picks the age limit: the same entry is too old for a
	// shorter one.
	if _, ok := c.Get("a", 30*time.Second); ok {
		t.Error("value at exactly maxAge returned")
	}
	now = now.Add(time.Minute)
	if _, ok := c.Get("a", time.Minute); ok {
		t.Error("old value returned")
	}
	// A new Set makes it young again.
	c.Set("a", 2)
	if v, ok := c.Get("a", time.Minute); !ok || v != 2 {
		t.Errorf("after Set: %d %v", v, ok)
	}
}
