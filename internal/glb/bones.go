package glb

import (
	"cmp"
	"fmt"
	"slices"
)

// Part is a body part that a joint moves.
type Part int

// The 22 parts. Spine, Chest and UpperChest are the trunk from the hips up; a
// short trunk has no UpperChest.
const (
	Hips Part = iota + 1
	Spine
	Chest
	UpperChest
	Neck
	Head
	LeftShoulder
	LeftUpperArm
	LeftLowerArm
	LeftHand
	RightShoulder
	RightUpperArm
	RightLowerArm
	RightHand
	LeftUpperLeg
	LeftLowerLeg
	LeftFoot
	LeftToes
	RightUpperLeg
	RightLowerLeg
	RightFoot
	RightToes
)

// Scheme says how joints with a body part are named.
type Scheme string

const (
	Mixamo  Scheme = "mixamo"
	Godot   Scheme = "godot" // the names of Godot's SkeletonProfileHumanoid
	NoNames Scheme = "none"
)

// Schemes are all of them, the usual one first.
var Schemes = []Scheme{Mixamo, Godot, NoNames}

var partNames = map[Scheme]map[Part]string{
	Mixamo: {
		Hips: "mixamorig:Hips", Spine: "mixamorig:Spine", Chest: "mixamorig:Spine1", UpperChest: "mixamorig:Spine2",
		Neck: "mixamorig:Neck", Head: "mixamorig:Head",
		LeftShoulder: "mixamorig:LeftShoulder", LeftUpperArm: "mixamorig:LeftArm",
		LeftLowerArm: "mixamorig:LeftForeArm", LeftHand: "mixamorig:LeftHand",
		RightShoulder: "mixamorig:RightShoulder", RightUpperArm: "mixamorig:RightArm",
		RightLowerArm: "mixamorig:RightForeArm", RightHand: "mixamorig:RightHand",
		LeftUpperLeg: "mixamorig:LeftUpLeg", LeftLowerLeg: "mixamorig:LeftLeg",
		LeftFoot: "mixamorig:LeftFoot", LeftToes: "mixamorig:LeftToeBase",
		RightUpperLeg: "mixamorig:RightUpLeg", RightLowerLeg: "mixamorig:RightLeg",
		RightFoot: "mixamorig:RightFoot", RightToes: "mixamorig:RightToeBase",
	},
	Godot: {
		Hips: "Hips", Spine: "Spine", Chest: "Chest", UpperChest: "UpperChest", Neck: "Neck", Head: "Head",
		LeftShoulder: "LeftShoulder", LeftUpperArm: "LeftUpperArm", LeftLowerArm: "LeftLowerArm", LeftHand: "LeftHand",
		RightShoulder: "RightShoulder", RightUpperArm: "RightUpperArm", RightLowerArm: "RightLowerArm", RightHand: "RightHand",
		LeftUpperLeg: "LeftUpperLeg", LeftLowerLeg: "LeftLowerLeg", LeftFoot: "LeftFoot", LeftToes: "LeftToes",
		RightUpperLeg: "RightUpperLeg", RightLowerLeg: "RightLowerLeg", RightFoot: "RightFoot", RightToes: "RightToes",
	},
	NoNames: {},
}

// The parts of a limb from the body outwards, left and right.
var (
	armParts = [2][4]Part{{LeftShoulder, LeftUpperArm, LeftLowerArm, LeftHand}, {RightShoulder, RightUpperArm, RightLowerArm, RightHand}}
	legParts = [2][4]Part{{LeftUpperLeg, LeftLowerLeg, LeftFoot, LeftToes}, {RightUpperLeg, RightLowerLeg, RightFoot, RightToes}}
)

// Humanoid finds the joints of the body parts from the shape of the skeleton.
// It answers false when the skeleton is not the one of a human-like figure.
func Humanoid(r *Rig) (map[int]Part, bool) {
	parts, _, ok := findParts(r.Joints)
	return parts, ok
}

// Names gives each joint a name: the one of its body part, or "bone_N" when it
// has none. An unknown scheme gives the same names as NoNames.
func Names(r *Rig, scheme Scheme) []string {
	return jointNames(r.Joints, scheme)
}

func jointNames(joints []Joint, scheme Scheme) []string {
	parts, _, _ := findParts(joints)
	names := make([]string, len(joints))
	for i := range names {
		if names[i] = partNames[scheme][parts[i]]; names[i] == "" {
			names[i] = fmt.Sprintf("bone_%d", i)
		}
	}
	return names
}

// Rename changes the names of the joints of a file that WithRig wrote.
func Rename(b []byte, scheme Scheme) ([]byte, error) {
	if _, ok := partNames[scheme]; !ok {
		return nil, fmt.Errorf("unknown bone names %q", scheme)
	}
	f, err := open(b, 0) // a file of our own, which can be a little over the limit
	if err != nil {
		return nil, err
	}
	nodes, joints, err := f.skeleton()
	if err != nil {
		return nil, err
	}
	for i, name := range jointNames(joints, scheme) {
		node, err := f.item("nodes", nodes[i])
		if err != nil {
			return nil, err
		}
		node["name"] = name
	}
	return f.bytes()
}

// findParts finds the body parts, and the direction in which the figure looks:
// +Z when it has no toes or is not human-like.
//
// The rule is made from the 28 skeletons in testdata, and finds all 22 parts in
// each of them. The engine gives no names, and a different number of joints for
// each model and seed.
func findParts(joints []Joint) (parts map[int]Part, front vector, ok bool) {
	front = vector{0, 0, 1}
	children := make([][]int, len(joints))
	for i, j := range joints {
		if (j.Parent < 0) != (i == 0) || j.Parent >= i {
			return nil, front, false // not one tree with the parents first
		}
		if i > 0 {
			children[j.Parent] = append(children[j.Parent], i)
		}
	}
	if len(joints) == 0 {
		return nil, front, false
	}
	// chain goes from a joint to its child, and on to the end. Where a joint has
	// several children, it follows the only one that has children of its own:
	// the others are extra joints, such as one next to an elbow. It ends at a
	// hand with several fingers.
	chain := func(i int) []int {
		out := []int{i}
		for {
			next := children[i]
			if len(next) > 1 {
				next = slices.DeleteFunc(slices.Clone(next), func(c int) bool { return len(children[c]) == 0 })
			}
			if len(next) != 1 {
				return out
			}
			i = next[0]
			out = append(out, i)
		}
	}
	chains := func(from int) (out [][]int) {
		for _, c := range children[from] {
			out = append(out, chain(c))
		}
		return out
	}
	height := func(i int) float64 { return joints[i].Position[1] }
	between := func(from, to int) vector { return minus(joints[to].Position, joints[from].Position) }
	last := func(c []int) int { return c[len(c)-1] }
	const hips = 0 // the one root

	var trunk []int
	var legs [][]int
	for _, c := range chains(hips) {
		up := between(hips, last(c))
		switch {
		case len(children[last(c)]) >= 3 && len(c) >= 2 && len(c) <= 5 && up[1] >= sideways(up):
			if trunk != nil {
				return nil, front, false
			}
			trunk = c
		case len(c) >= 3 && height(c[2]) < height(hips):
			legs = append(legs, c)
		}
	}
	if trunk == nil || len(legs) < 2 {
		return nil, front, false
	}
	slices.SortStableFunc(legs, func(a, b []int) int { return cmp.Compare(height(a[2]), height(b[2])) })
	legs = legs[:2] // others are capes and tails

	var arms [][]int
	var neck []int
	chest := last(trunk)
	for _, c := range chains(chest) {
		if len(c) >= 4 {
			arms = append(arms, c)
		} else if neck == nil || height(last(c)) > height(last(neck)) {
			neck = c
		}
	}
	if len(arms) != 2 || neck == nil {
		return nil, front, false
	}

	var ahead vector
	for i, c := range legs {
		foot := c[2]
		if len(c) == 3 && len(children[foot]) > 0 {
			// Toes and a heel, both without children. The toes are farther away.
			toes := children[foot][0]
			for _, t := range children[foot] {
				if sideways(between(foot, t)) > sideways(between(foot, toes)) {
					toes = t
				}
			}
			c = append(c, toes)
			legs[i] = c
		}
		if len(c) > 3 {
			d := between(foot, c[3])
			ahead[0] += d[0]
			ahead[2] += d[2]
		}
	}
	if n := sideways(ahead); n > 1e-6*(height(chest)-height(hips)) {
		front = vector{ahead[0] / n, 0, ahead[2] / n}
	}

	parts = map[int]Part{hips: Hips, trunk[0]: Spine, last(neck): Head}
	if len(trunk) > 2 {
		parts[trunk[(len(trunk)-1)/2]], parts[chest] = Chest, UpperChest
	} else {
		parts[chest] = Chest
	}
	if len(neck) > 1 {
		parts[neck[0]] = Neck
	}
	// The second joint tells left from right, and not the last one: hands that
	// hold a sword can cross.
	left := cross(vector{0, 1, 0}, front)
	side := func(c []int, k int) float64 {
		at := joints[c[k]].Position
		return at[0]*left[0] + at[2]*left[2]
	}
	limbs := func(pair [][]int, k int, names [2][4]Part) {
		if side(pair[0], k) < side(pair[1], k) {
			pair[0], pair[1] = pair[1], pair[0]
		}
		for i, c := range pair {
			for n, j := range c[:min(4, len(c))] {
				parts[j] = names[i][n]
			}
		}
	}
	limbs(arms, 1, armParts)
	limbs(legs, 0, legParts) // the first joint is the upper leg
	return parts, front, true
}
