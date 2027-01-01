package glb

import (
	"math"
	"slices"
	"strings"
	"testing"
)

// turns reads the animation of a file: for each joint its rotations as
// quaternions.
func turns(t *testing.T, b []byte) map[int][][4]float64 {
	t.Helper()
	f, err := open(b, 0)
	if err != nil {
		t.Fatal(err)
	}
	nodes, _, err := f.skeleton()
	if err != nil {
		t.Fatal(err)
	}
	animations := f.objects(f.doc, "animations")
	if len(animations) != 1 || animations[0]["name"] != "Test motion" {
		t.Fatalf("animations: %v", animations)
	}
	samplers := f.objects(animations[0], "samplers")
	out := map[int][][4]float64{}
	for _, channel := range f.objects(animations[0], "channels") {
		sampler := samplers[f.integer(channel, "sampler", none)]
		times, err := f.values(f.integer(sampler, "input", none), "SCALAR", typeFloat)
		if err != nil {
			t.Fatal(err)
		}
		if first, last := float(times.at(0)), float(times.at(times.count-1)); first != 0 || last != 4 {
			t.Errorf("the motion goes from %v to %v seconds", first, last)
		}
		rotations, err := f.values(f.integer(sampler, "output", none), "VEC4", typeFloat)
		if err != nil || rotations.count != times.count {
			t.Fatal(err, rotations.count, times.count)
		}
		target := f.object(channel, "target")
		joint := slices.Index(nodes, f.integer(target, "node", none))
		if joint < 0 || target["path"] != "rotation" || out[joint] != nil {
			t.Fatalf("a channel has the target %v", target)
		}
		for k := range rotations.count {
			var q [4]float64
			for i := range q {
				q[i] = float64(float(rotations.at(k)[4*i:]))
			}
			if length := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3]); math.Abs(length-1) > 1e-6 {
				t.Errorf("joint %d, key %d: a rotation of length %v", joint, k, length)
			}
			out[joint] = append(out[joint], q)
		}
		for _, k := range []int{0, rotations.count - 1} {
			if out[joint][k] != [4]float64{0, 0, 0, 1} {
				t.Errorf("joint %d: key %d is %v and not the rest pose", joint, k, out[joint][k])
			}
		}
	}
	if f.err != nil {
		t.Fatal(f.err)
	}
	return out
}

// largest is the largest angle of a joint, in degrees.
func largest(rotations [][4]float64) float64 {
	angle := 0.0
	for _, q := range rotations {
		angle = max(angle, 2*math.Acos(min(1, math.Abs(q[3])))*180/math.Pi)
	}
	return angle
}

// place is where a joint is at a key of the motion.
func place(r *Rig, moves map[int][][4]float64, joint, key int) vector {
	at := vector{}
	for i := joint; i >= 0; i = r.Joints[i].Parent {
		if rotations := moves[i]; rotations != nil {
			// The same as v + 2w(q x v) + 2(q x (q x v)).
			q := vector(rotations[key][:3])
			a := cross(q, at)
			b := cross(q, a)
			for k := range at {
				at[k] += 2*rotations[key][3]*a[k] + 2*b[k]
			}
		}
		for k, x := range r.Joints[i].offset {
			at[k] += x
		}
	}
	return at
}

func withMotion(t *testing.T, parents []int, positions []vector) (*Rig, map[int][][4]float64) {
	t.Helper()
	m := mustParse(t, partsFile())
	rig := mustRig(t, answer(m, parents, positions))
	still, err := m.WithRig(rig, Names(rig, Mixamo))
	if err != nil {
		t.Fatal(err)
	}
	b, err := WithTestMotion(still)
	if err != nil {
		t.Fatal(err)
	}
	old, oldBin := decode(t, still)
	doc, bin := decode(t, b)
	for _, d := range differences("", old, doc) {
		if !strings.HasPrefix(d, "+accessors.") && !strings.HasPrefix(d, "+bufferViews.") && d != "+animations" && !strings.HasPrefix(d, "buffers.0.byteLength") {
			t.Errorf("the motion changed the file: %s", d)
		}
	}
	if string(bin[:len(oldBin)]) != string(oldBin) {
		t.Error("the motion changed the old data")
	}
	samePlaces(t, pose(t, b, nil), m.positions)
	return rig, turns(t, b)
}

func TestWithTestMotion(t *testing.T) {
	for _, s := range savedSkeletons(t) {
		// The same movements in every direction that the figure looks.
		positions := slices.Clone(s.Positions)
		for range 4 {
			rig, moves := withMotion(t, s.Parents, positions)
			_, front, _ := findParts(rig.Joints)
			for name, want := range map[string]float64{
				"LeftArm": 40, "RightArm": 40, "LeftForeArm": 50, "RightForeArm": 50,
				"LeftUpLeg": 40, "RightUpLeg": 40, "LeftLeg": 60, "RightLeg": 60, "Spine1": 15, "Neck": 25,
			} {
				if got := largest(moves[s.Mixamo[name]]); math.Abs(got-want) > 0.01 {
					t.Errorf("%s: %s turns by %v degrees, want %v", s.Name, name, got, want)
				}
			}
			if len(moves) != 10 {
				t.Errorf("%s: %d joints move, want 10", s.Name, len(moves))
			}
			ahead := func(name string, key int) float64 {
				d := minus(place(rig, moves, s.Mixamo[name], key), positions[s.Mixamo[name]])
				return d[0]*front[0] + d[2]*front[2]
			}
			for _, side := range []string{"Left", "Right"} {
				// The knight's upper arms hang down, so their way is first to
				// the side and only a little up.
				elbow := s.Mixamo[side+"ForeArm"]
				if d := minus(place(rig, moves, elbow, 8), positions[elbow]); d[1] < 0.01 {
					t.Errorf("%s: the %s elbow does not go up, but by %v", s.Name, side, d)
				}
			}
			if left, right := ahead("LeftLeg", 24), ahead("RightLeg", 24); left < 0.05 || math.Abs(right) > 1e-6 {
				t.Errorf("%s: after 1.5 s the knees are %v and %v in front", s.Name, left, right)
			}
			if left, right := ahead("LeftLeg", 40), ahead("RightLeg", 40); right < 0.05 || math.Abs(left) > 1e-6 {
				t.Errorf("%s: after 2.5 s the knees are %v and %v in front", s.Name, left, right)
			}
			if foot, knee := ahead("LeftFoot", 24), ahead("LeftLeg", 24); foot > knee {
				t.Errorf("%s: the lower leg does not bend back: foot %v, knee %v", s.Name, foot, knee)
			}
			for i, p := range positions {
				positions[i] = vector{p[2], p[1], -p[0]}
			}
		}
	}
}

func TestWithTestMotionOtherSkeletons(t *testing.T) {
	d := dog()
	var parents []int
	var positions []vector
	for _, j := range d.Joints {
		parents, positions = append(parents, j.Parent), append(positions, j.Position)
	}
	_, moves := withMotion(t, parents, positions)
	if len(moves) != len(parents)-1 || moves[0] != nil {
		t.Errorf("%d of %d joints move", len(moves), len(parents))
	}
	// The first key that is not the rest pose.
	start := func(joint int) int {
		return slices.IndexFunc(moves[joint], func(q [4]float64) bool { return q[3] != 1 })
	}
	for joint, rotations := range moves {
		if got := largest(rotations); math.Abs(got-12) > 0.2 {
			t.Errorf("joint %d swings by %v degrees, want 12", joint, got)
		}
		if p := parents[joint]; p > 0 && start(joint) <= start(p) {
			t.Errorf("joint %d does not start later than its parent", joint)
		}
	}

	// A long tail, where little time is left for each joint, and one joint.
	parents, positions = nil, nil
	for i := range 200 {
		parents, positions = append(parents, i-1), append(positions, vector{0, float64(i), 0})
	}
	if _, moves = withMotion(t, parents, positions); len(moves) != 199 {
		t.Errorf("%d of 200 joints move", len(moves))
	}
	if _, moves = withMotion(t, parents[:1], positions[:1]); len(moves) != 1 {
		t.Errorf("%d of 1 joint moves", len(moves))
	}
	if _, err := WithTestMotion(partsFile()); err == nil || !strings.Contains(err.Error(), "no skeleton") {
		t.Errorf("a file without a skeleton: %v", err)
	}
}
