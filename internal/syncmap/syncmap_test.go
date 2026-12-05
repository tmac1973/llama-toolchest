package syncmap

import (
	"sync"
	"testing"
)

func TestGetOrSet(t *testing.T) {
	var m Map[string, int]
	calls := 0
	mk := func() int { calls++; return 7 }
	if v := m.GetOrSet("a", mk); v != 7 {
		t.Errorf("first GetOrSet = %d", v)
	}
	if v := m.GetOrSet("a", func() int { calls++; return 8 }); v != 7 || calls != 1 {
		t.Errorf("second GetOrSet = %d, %d calls; want the stored 7 and no new value", v, calls)
	}
}

func TestMap(t *testing.T) {
	var m Map[string, int]
	if _, ok := m.Get("a"); ok {
		t.Fatal("zero Map has a value")
	}
	m.Delete("a") // no panic on the nil map
	m.Set("a", 1)
	if prev, ok := m.Swap("a", 2); !ok || prev != 1 {
		t.Errorf("Swap = %d, %v; want 1, true", prev, ok)
	}
	if v, ok := m.Get("a"); !ok || v != 2 {
		t.Errorf("Get = %d, %v; want 2, true", v, ok)
	}
	m.Set("b", 3)
	if got := m.Values(); len(got) != 2 {
		t.Errorf("Values = %v, want 2 values", got)
	}
	m.DeleteFunc(func(_ string, v int) bool { return v > 2 })
	if _, ok := m.Get("b"); ok {
		t.Error("DeleteFunc kept b")
	}
	m.Delete("a")
	if _, ok := m.Get("a"); ok {
		t.Error("Delete kept a")
	}
}

// Under -race: several goroutines use one zero Map.
func TestMapConcurrent(t *testing.T) {
	var m Map[int, int]
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.Set(i, i)
			m.Get(i)
		}()
	}
	wg.Wait()
	for i := range 8 {
		if v, ok := m.Get(i); !ok || v != i {
			t.Errorf("Get(%d) = %d, %v", i, v, ok)
		}
	}
}
