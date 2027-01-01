package glb

import (
	"bytes"
	"math"
	"testing"
)

// maxMemory is what reading a file may take: the JSON part and its copies, and
// a fixed amount for a mesh that many nodes show. Without the checks, a file of
// 1 KB could ask for 100 GB.
func maxMemory(file int) uint64 { return uint64(256<<20 + 200*file) }

// FuzzParseMesh reads its first argument as a whole file, and then both as the
// two parts of a file, so that the lengths in the headers are correct and the
// fuzzer gets to the checks behind them.
func FuzzParseMesh(f *testing.F) {
	f.Add(partsFile(), []byte{})
	f.Add(pack(triangle, triangleData()), []byte{})
	_, bin := decode(f, partsFile())
	f.Add([]byte(parts), bin)
	f.Add([]byte(triangle), triangleData())
	f.Fuzz(func(t *testing.T, first, second []byte) {
		for _, b := range [][]byte{first, pack(string(first), second)} {
			if used := allocated(func() { rigAnything(t, b) }); used > maxMemory(len(b)+len(second)) {
				t.Errorf("%d bytes of memory for a file of %d", used, len(b))
			}
		}
	})
}

// rigAnything takes a file through all steps, if it is accepted.
func rigAnything(t *testing.T, b []byte) {
	m, err := ParseMesh(b)
	if err != nil {
		if _, ok := err.(*Refusal); !ok {
			t.Errorf("an error without a code: %v", err)
		}
		return
	}
	if len(m.positions) > maxVertices || len(m.corners) > 3*maxTriangles || len(m.corners) < 3 {
		t.Errorf("%d vertices and %d corners", len(m.positions), len(m.corners))
	}
	for _, v := range m.corners {
		if int(v) >= len(m.positions) {
			t.Fatalf("corner %d of %d vertices", v, len(m.positions))
		}
	}
	if len(m.positions) > 10000 {
		return // enough was tested, and the rest takes long
	}
	rig, err := ReadRig(bend(m).bytes(), m)
	if err != nil {
		t.Fatal(err)
	}
	named, err := m.WithRig(rig, Names(rig, Mixamo))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Read(named); err != nil {
		if _, before := Read(b); before == nil {
			t.Errorf("the rigged file cannot be read: %v", err)
		}
	}
	size := 0.0
	for _, at := range m.positions {
		for _, x := range at {
			size = max(size, math.Abs(float64(x)))
		}
	}
	for i, at := range pose(t, named, nil) {
		for k, x := range at {
			if d := math.Abs(x - float64(m.positions[i][k])); d > 1e-4*max(1, size) {
				t.Fatalf("vertex %d is %v away from its place", i, d)
			}
		}
	}
	if _, err := WithTestMotion(named); err != nil {
		t.Error(err)
	}
}

func FuzzReadRig(f *testing.F) {
	m := mustParse(f, partsFile())
	good := bend(m).bytes()
	doc, bin := decode(f, good)
	text, _ := encode(doc)
	f.Add(good, []byte{})
	f.Add(text, bin)
	golem := savedSkeletons(f)[2]
	doc, bin = decode(f, answer(m, golem.Parents, golem.Positions).bytes())
	text, _ = encode(doc)
	f.Add(text, bin)
	f.Fuzz(func(t *testing.T, first, second []byte) {
		for _, b := range [][]byte{first, pack(string(first), second)} {
			if used := allocated(func() { addAnything(t, b, m) }); used > maxMemory(len(b)+len(second)) {
				t.Errorf("%d bytes of memory for a file of %d", used, len(b))
			}
		}
	})
}

// addAnything adds the rig of a file to a mesh, if it is accepted, and uses
// every function for the result.
func addAnything(t *testing.T, b []byte, m *Mesh) {
	// These two read files of our own, but must not panic on others either.
	_, _ = Rename(b, Godot)
	_, _ = WithTestMotion(b)
	rig, err := ReadRig(b, m)
	if err != nil {
		return
	}
	names := map[Scheme][]byte{}
	for scheme := range partNames {
		if names[scheme], err = m.WithRig(rig, Names(rig, scheme)); err != nil {
			return // the matrices can be too large for the model
		}
	}
	got, err := Rename(names[Mixamo], Godot)
	if err != nil || !bytes.Equal(got, names[Godot]) {
		t.Errorf("another file after a change of the names, %v", err)
	}
	if _, err := WithTestMotion(names[NoNames]); err != nil {
		t.Error(err)
	}
}
