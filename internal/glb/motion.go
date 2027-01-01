package glb

import "math"

// The test motion has a key every 1/16 second, so that the largest angle of
// each movement falls on a key.
const (
	motionSeconds = 4
	motionKeys    = motionSeconds*16 + 1
)

// swing turns a joint away from its rest pose and back again.
type swing struct {
	joint    int
	axis     vector
	degrees  float64
	from, to float64 // seconds
	// bothWays turns it to the other side too, and by the same angle.
	bothWays bool
}

// at is the angle in radians at a time. It is 0 before, after, and at both ends.
func (s swing) at(seconds float64) float64 {
	u := (seconds - s.from) / (s.to - s.from)
	if u <= 0 || u >= 1 {
		return 0
	}
	curve := math.Sin(2 * math.Pi * u)
	if !s.bothWays {
		curve = math.Sin(math.Pi * u)
		curve *= curve
	}
	return s.degrees * math.Pi / 180 * curve
}

// WithTestMotion adds an animation to a file that WithRig wrote, so that a
// viewer can show how the skin follows the joints. It starts and ends in the
// rest pose.
func WithTestMotion(b []byte) ([]byte, error) {
	f, err := open(b, 0) // a file of our own, as in Rename
	if err != nil {
		return nil, err
	}
	nodes, joints, err := f.skeleton()
	if err != nil {
		return nil, err
	}

	times := make([]byte, 0, 4*motionKeys)
	for k := range motionKeys {
		times = appendFloat(times, float64(k)/16)
	}
	input := f.append("accessors", object{
		"bufferView": f.add(times, object{}), "componentType": typeFloat, "count": motionKeys,
		"type": "SCALAR", "min": []int{0}, "max": []int{motionSeconds},
	})
	var channels, samplers []any
	for _, s := range testMotion(joints) {
		// The joints have no rotation of their own, so an axis of the scene is
		// also an axis of the joint.
		rotations := make([]byte, 0, 16*motionKeys)
		for k := range motionKeys {
			sin, cos := math.Sincos(s.at(float64(k)/16) / 2)
			for _, x := range s.axis {
				rotations = appendFloat(rotations, x*sin)
			}
			rotations = appendFloat(rotations, cos)
		}
		output := f.append("accessors", object{
			"bufferView": f.add(rotations, object{}), "componentType": typeFloat, "count": motionKeys, "type": "VEC4",
		})
		channels = append(channels, object{
			"sampler": len(samplers), "target": object{"node": nodes[s.joint], "path": "rotation"},
		})
		samplers = append(samplers, object{"input": input, "output": output, "interpolation": "LINEAR"})
	}
	f.append("animations", object{"name": "Test motion", "channels": channels, "samplers": samplers})
	return f.bytes()
}

// testMotion says how the joints move: the arms, the legs and the trunk of a
// human-like skeleton one after the other, and every joint of another one.
func testMotion(joints []Joint) []swing {
	parts, front, ok := findParts(joints)
	if !ok {
		return wave(joints, front)
	}
	up := vector{0, 1, 0}
	left := cross(up, front)
	joint := map[Part]int{}
	for i, part := range parts {
		joint[part] = i
	}
	// A positive angle around the front axis lifts the left arm, and around the
	// left axis it swings a leg back.
	out := []swing{
		{joint[LeftUpperArm], front, 40, 0, 1, false},
		{joint[LeftLowerArm], front, 50, 0, 1, false},
		{joint[RightUpperArm], front, -40, 0, 1, false},
		{joint[RightLowerArm], front, -50, 0, 1, false},
		{joint[LeftUpperLeg], left, -40, 1, 2, false},
		{joint[LeftLowerLeg], left, 60, 1, 2, false},
		{joint[RightUpperLeg], left, -40, 2, 3, false},
		{joint[RightLowerLeg], left, 60, 2, 3, false},
		{joint[Chest], front, 15, 3, 4, true},
	}
	if neck, ok := joint[Neck]; ok {
		out = append(out, swing{neck, up, 25, 3, 4, true})
	}
	return out
}

// wave swings every joint but the root to both sides, or the root when it is
// alone. A joint starts a little later than its parent, and all of them within
// the first second.
func wave(joints []Joint, front vector) []swing {
	if len(joints) == 1 {
		return []swing{{0, front, 12, 0, motionSeconds, true}}
	}
	depth, deepest := make([]int, len(joints)), 1
	for i, j := range joints {
		if j.Parent >= 0 {
			depth[i] = depth[j.Parent] + 1
			deepest = max(deepest, depth[i])
		}
	}
	later := min(0.15, 1/float64(deepest))
	var out []swing
	for i, j := range joints {
		if j.Parent >= 0 {
			from := later * float64(depth[i]-1)
			out = append(out, swing{i, front, 12, from, from + motionSeconds - 1, true})
		}
	}
	return out
}
