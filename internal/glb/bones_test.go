package glb

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// saved is a skeleton that the engine made in the hand test or the seed test,
// with the joint of each body part under its Mixamo name.
type saved struct {
	Name      string         `json:"name"`
	Parents   []int          `json:"parents"`
	Positions []vector       `json:"positions"`
	Mixamo    map[string]int `json:"mixamo"`
}

func savedSkeletons(t testing.TB) []saved {
	t.Helper()
	b, err := os.ReadFile("testdata/hand-test-skeletons.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []saved
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 28 {
		t.Fatalf("%d skeletons, want 28", len(out))
	}
	return out
}

func skeleton(parents []int, positions []vector) *Rig {
	r := &Rig{}
	for i, p := range parents {
		r.Joints = append(r.Joints, Joint{Parent: p, Position: positions[i]})
	}
	return r
}

// mixamo has the joint of each body part that was found, as in the test data.
func mixamo(r *Rig) map[string]int {
	parts, ok := Humanoid(r)
	if !ok {
		return nil
	}
	out := map[string]int{}
	for i, part := range parts {
		out[strings.TrimPrefix(partNames[Mixamo][part], "mixamorig:")] = i
	}
	return out
}

func TestHumanoid(t *testing.T) {
	for _, s := range savedSkeletons(t) {
		if len(s.Mixamo) != 22 {
			t.Errorf("%s: the test data has %d parts", s.Name, len(s.Mixamo))
		}
		turned := slices.Clone(s.Positions)
		for _, degrees := range []int{0, 90, 180, 270} {
			if got := mixamo(skeleton(s.Parents, turned)); !maps.Equal(got, s.Mixamo) {
				t.Errorf("%s, turned by %d degrees: %v, want %v", s.Name, degrees, got, s.Mixamo)
			}
			for i, p := range turned {
				turned[i] = vector{p[2], p[1], -p[0]}
			}
		}
		// Hands that hold something can be on the other side of the body.
		crossed := slices.Clone(s.Positions)
		left, right := s.Mixamo["LeftHand"], s.Mixamo["RightHand"]
		crossed[left], crossed[right] = crossed[right], crossed[left]
		if got := mixamo(skeleton(s.Parents, crossed)); !maps.Equal(got, s.Mixamo) {
			t.Errorf("%s, with crossed hands: %v, want %v", s.Name, got, s.Mixamo)
		}
		for name, joint := range s.Mixamo {
			if name == "Neck" || name == "Head" || strings.HasSuffix(name, "ToeBase") {
				continue
			}
			at := s.Positions[joint]
			at[1] -= 0.01
			more := skeleton(append(slices.Clone(s.Parents), joint), append(slices.Clone(s.Positions), at))
			if got := mixamo(more); !maps.Equal(got, s.Mixamo) {
				t.Errorf("%s, with an extra joint at %s: %v, want %v", s.Name, name, got, s.Mixamo)
			}
		}
	}
}

// without removes joints. Their children go to their parents.
func (s saved) without(names ...string) *Rig {
	r, to := &Rig{}, map[int]int{-1: -1} // the new index of a joint, or of its parent
	for i, p := range s.Parents {
		if slices.ContainsFunc(names, func(name string) bool { return s.Mixamo[name] == i }) {
			to[i] = to[p]
			continue
		}
		to[i] = len(r.Joints)
		r.Joints = append(r.Joints, Joint{Parent: to[p], Position: s.Positions[i]})
	}
	return r
}

// dog stands on four legs. It has a neck and a tail, and its back lies flat.
func dog() *Rig {
	r := skeleton([]int{-1, 0, 1, 2, 3, 0, 5, 6}, []vector{
		{0, 0.5, -0.4}, {0, 0.52, -0.1}, {0, 0.52, 0.2}, {0, 0.7, 0.35}, {0, 0.8, 0.5},
		{0, 0.5, -0.6}, {0, 0.5, -0.8}, {0, 0.5, -0.9},
	})
	for _, x := range []float64{0.1, -0.1} {
		for from, z := range map[int]float64{2: 0.2, 0: -0.4} {
			parent := from
			for i, y := range []float64{0.45, 0.3, 0.15, 0.02} {
				r.Joints = append(r.Joints, Joint{Parent: parent, Position: vector{x, y, z + 0.02*float64(i)}})
				parent = len(r.Joints) - 1
			}
		}
	}
	return r
}

func TestHumanoidRefuses(t *testing.T) {
	golem := savedSkeletons(t)[2]
	if golem.Name != "golem-b4" {
		t.Fatalf("the third skeleton is %s", golem.Name)
	}
	if len(mixamo(golem.without())) != 22 {
		t.Error("the whole golem is not human-like")
	}
	if got := mixamo(golem.without("LeftToeBase", "RightToeBase", "Neck")); len(got) != 19 {
		t.Errorf("without toes and neck: %v", got)
	}
	short := golem.without("Spine1")
	if got := mixamo(short); len(got) != 21 || got["Spine2"] != 0 || got["Spine1"] != 2 {
		t.Errorf("with a trunk of two joints: %v", got)
	}
	chain := &Rig{}
	for i := range 8 {
		chain.Joints = append(chain.Joints, Joint{Parent: i - 1, Position: vector{0, float64(i) / 10, 0}})
	}
	roots := golem.without()
	roots.Joints[5].Parent = -1
	for name, r := range map[string]*Rig{
		"four legs":            dog(),
		"a single chain":       chain,
		"no shoulders":         golem.without("LeftShoulder", "RightShoulder"), // the fingers are no hands
		"one leg":              golem.without("LeftUpLeg", "LeftLeg", "LeftFoot", "LeftToeBase"),
		"no head":              golem.without("Neck", "Head"),
		"two roots":            roots,
		"a joint":              {Joints: []Joint{{Parent: -1}}},
		"nothing":              {},
		"a child first":        {Joints: []Joint{{Parent: -1}, {Parent: 2}, {Parent: 1}}},
		"a joint without root": {Joints: []Joint{{Parent: 0}}},
	} {
		if parts, ok := Humanoid(r); ok || parts != nil {
			t.Errorf("%s: %v", name, parts)
		}
		for i, got := range Names(r, Mixamo) {
			if !strings.HasPrefix(got, "bone_") {
				t.Errorf("%s: joint %d is named %s", name, i, got)
			}
		}
	}
}

func TestNames(t *testing.T) {
	golem := savedSkeletons(t)[2]
	r := golem.without()
	for scheme, want := range map[Scheme]string{
		Mixamo: "mixamorig:Hips mixamorig:Spine mixamorig:Spine1 mixamorig:Spine2 mixamorig:Neck mixamorig:Head " +
			"mixamorig:LeftShoulder mixamorig:LeftArm mixamorig:LeftForeArm mixamorig:LeftHand bone_10 bone_11 bone_12 bone_13 bone_14 bone_15 " +
			"mixamorig:RightShoulder mixamorig:RightArm mixamorig:RightForeArm mixamorig:RightHand bone_20 bone_21 bone_22 bone_23 bone_24 bone_25 " +
			"mixamorig:LeftUpLeg mixamorig:LeftLeg mixamorig:LeftFoot mixamorig:LeftToeBase " +
			"mixamorig:RightUpLeg mixamorig:RightLeg mixamorig:RightFoot mixamorig:RightToeBase",
		Godot: "Hips Spine Chest UpperChest Neck Head " +
			"LeftShoulder LeftUpperArm LeftLowerArm LeftHand bone_10 bone_11 bone_12 bone_13 bone_14 bone_15 " +
			"RightShoulder RightUpperArm RightLowerArm RightHand bone_20 bone_21 bone_22 bone_23 bone_24 bone_25 " +
			"LeftUpperLeg LeftLowerLeg LeftFoot LeftToes RightUpperLeg RightLowerLeg RightFoot RightToes",
	} {
		if got := strings.Join(Names(r, scheme), " "); got != want {
			t.Errorf("%s:\n%s, want\n%s", scheme, got, want)
		}
	}
	for _, scheme := range []Scheme{NoNames, "other"} {
		if got := Names(r, scheme); got[0] != "bone_0" || got[33] != "bone_33" {
			t.Errorf("%s: %v", scheme, got)
		}
	}
	short := Names(golem.without("Spine1"), Godot)
	if !slices.Equal(short[:4], []string{"Hips", "Spine", "Chest", "Neck"}) {
		t.Errorf("with a trunk of two joints: %v", short[:4])
	}
}

func TestRename(t *testing.T) {
	m := mustParse(t, partsFile())
	for _, s := range savedSkeletons(t) {
		rig := mustRig(t, answer(m, s.Parents, s.Positions))
		files := map[Scheme][]byte{}
		for _, scheme := range []Scheme{Mixamo, Godot, NoNames} {
			b, err := m.WithRig(rig, Names(rig, scheme))
			if err != nil {
				t.Fatal(err)
			}
			files[scheme] = b
		}
		if bytes.Equal(files[Mixamo], files[Godot]) || !bytes.Contains(files[Godot], []byte(`"LeftLowerArm"`)) {
			t.Errorf("%s: the names are not in the files", s.Name)
		}
		for from, b := range files {
			for to, want := range files {
				if got, err := Rename(b, to); err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s: from %s to %s is another file, %v", s.Name, from, to, err)
				}
			}
		}
	}
	good, _ := m.WithRig(mustRig(t, bend(m)), []string{"a", "b", "c"})
	if _, err := Rename(good, "other"); err == nil || !strings.Contains(err.Error(), `"other"`) {
		t.Errorf("unknown names: %v", err)
	}
	if _, err := Rename(partsFile(), Godot); err == nil || !strings.Contains(err.Error(), "no skeleton") {
		t.Errorf("a file without a skeleton: %v", err)
	}
	if _, err := Rename([]byte("text"), Godot); err == nil {
		t.Error("a text file was accepted")
	}
}
