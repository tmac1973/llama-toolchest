package glb

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// reply is what the engine answers, before it is written to a file.
type reply struct {
	mesh      *Mesh
	parents   []int
	positions []vector
	joints    [][4]uint16
	weights   [][4]float32
}

// answer is a good answer for a mesh. Each vertex follows three joints, and the
// weights of two vertices beside each other are not the same.
func answer(m *Mesh, parents []int, positions []vector) *reply {
	r := &reply{mesh: m, parents: parents, positions: positions}
	n := len(parents)
	for v := range m.positions {
		r.joints = append(r.joints, [4]uint16{uint16(v % n), uint16((v + 1) % n), uint16((v + 2) % n), 0})
		w := float32(v%8) / 16
		r.weights = append(r.weights, [4]float32{0.5, 0.5 - w, w, 0})
	}
	return r
}

// bytes is the answer as the engine writes it: the joints first, then the node
// with the mesh.
func (r *reply) bytes() []byte {
	f, err := open(r.mesh.EngineFile(), maxJSON)
	if err != nil {
		panic(err)
	}
	var nodes []any
	var inverse []byte
	var joints []int
	for i, at := range r.positions {
		offset := at
		if p := r.parents[i]; p >= 0 {
			offset = minus(at, r.positions[p])
			parent := nodes[p].(object)
			children, _ := parent["children"].([]int)
			parent["children"] = append(children, i)
		}
		nodes = append(nodes, object{"name": fmt.Sprintf("bone_%d", i), "translation": offset})
		joints = append(joints, i)
		to := identity
		to[12], to[13], to[14] = -at[0], -at[1], -at[2]
		for _, x := range to {
			inverse = appendFloat(inverse, x)
		}
	}
	f.doc["nodes"] = append(nodes, object{"mesh": 0, "skin": 0})
	f.doc["scenes"] = []any{object{"nodes": []int{0, len(nodes)}}}
	primitive := f.objects(f.objects(f.doc, "meshes")[0], "primitives")[0]
	attributes := f.object(primitive, "attributes")
	attributes["JOINTS_0"] = f.append("accessors", object{"bufferView": f.add(little(r.joints), object{}), "componentType": typeShort, "count": len(r.joints), "type": "VEC4"})
	attributes["WEIGHTS_0"] = f.append("accessors", object{"bufferView": f.add(little(r.weights), object{}), "componentType": typeFloat, "count": len(r.weights), "type": "VEC4"})
	f.append("skins", object{"joints": joints, "skeleton": 0, "inverseBindMatrices": f.append("accessors", object{
		"bufferView": f.add(inverse, object{}), "componentType": typeFloat, "count": len(joints), "type": "MAT4",
	})})
	b, err := f.bytes()
	if err != nil {
		panic(err)
	}
	return b
}

// bend is a small skeleton of three joints.
func bend(m *Mesh) *reply {
	return answer(m, []int{-1, 0, 1}, []vector{{0.1, 0.2, 0.3}, {0.1, 1.5, 0.3}, {2, 1.5, -1}})
}

func mustParse(t testing.TB, b []byte) *Mesh {
	t.Helper()
	m, err := ParseMesh(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func mustRig(t testing.TB, r *reply) *Rig {
	t.Helper()
	rig, err := ReadRig(r.bytes(), r.mesh)
	if err != nil {
		t.Fatal(err)
	}
	return rig
}

func decode(t testing.TB, b []byte) (object, []byte) {
	t.Helper()
	f, err := open(b, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f.doc, f.bin
}

// pose is where a viewer draws the vertices of a file, skin after skin: each
// one is moved by its joints, and a node's own transform is ignored. turned has
// the rotations of the joints, if they have any.
func pose(t testing.TB, b []byte, turned map[int]matrix) []vector {
	t.Helper()
	f, err := open(b, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []vector
	meshes, nodes := f.objects(f.doc, "meshes"), f.objects(f.doc, "nodes")
	for i, skin := range f.objects(f.doc, "skins") {
		numbers, joints, err := f.skeleton()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(f.integers(skin, "joints"), numbers) {
			t.Errorf("skin %d has other joints", i)
		}
		inverse, err := f.values(f.integer(skin, "inverseBindMatrices", none), "MAT4", typeFloat)
		if err != nil {
			t.Fatal(err)
		}
		world := make([]matrix, len(joints))
		for j, joint := range joints {
			world[j] = identity
			if turn, ok := turned[j]; ok {
				world[j] = turn
			}
			copy(world[j][12:], joint.offset[:])
			if joint.Parent >= 0 {
				world[j] = world[joint.Parent].times(world[j])
			}
		}
		for j := range world {
			var m matrix
			for k := range m {
				m[k] = float64(float(inverse.at(j)[4*k:]))
			}
			world[j] = world[j].times(m)
		}
		n := slices.IndexFunc(nodes, func(o object) bool { return f.integer(o, "skin", none) == i })
		if n < 0 {
			t.Fatalf("no node has skin %d", i)
		}
		for _, p := range f.objects(meshes[f.integer(nodes[n], "mesh", none)], "primitives") {
			attributes := f.object(p, "attributes")
			if attributes["POSITION"] == nil {
				continue
			}
			positions, err1 := f.values(f.integer(attributes, "POSITION", none), "VEC3", typeFloat)
			js, err2 := f.values(f.integer(attributes, "JOINTS_0", none), "VEC4", typeShort)
			ws, err3 := f.values(f.integer(attributes, "WEIGHTS_0", none), "VEC4", typeFloat)
			if err1 != nil || err2 != nil || err3 != nil || js.count != positions.count || ws.count != positions.count {
				t.Fatal(err1, err2, err3, positions.count, js.count, ws.count)
			}
			for v := range positions.count {
				p := floats3(positions.at(v))
				var sum vector
				for k := range 4 {
					at := world[binary.LittleEndian.Uint16(js.at(v)[2*k:])].apply(vector{float64(p[0]), float64(p[1]), float64(p[2])})
					for x := range sum {
						sum[x] += float64(float(ws.at(v)[4*k:])) * at[x]
					}
				}
				out = append(out, sum)
			}
		}
	}
	return out
}

func samePlaces(t *testing.T, got []vector, want [][3]float32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d vertices, want %d", len(got), len(want))
	}
	for i := range got {
		for k := range got[i] {
			if math.Abs(got[i][k]-float64(want[i][k])) > 1e-4 {
				t.Fatalf("vertex %d is at %v, want %v", i, got[i], want[i])
			}
		}
	}
}

// differences are the paths where b has not the same as a. Lists and objects of
// b may have more in them, which is listed with a +.
func differences(path string, a, b any) (out []string) {
	switch a := a.(type) {
	case object:
		b, _ := b.(object)
		for key := range a {
			if b[key] == nil && a[key] != nil {
				out = append(out, path+key+" is gone")
				continue
			}
			out = append(out, differences(path+key+".", a[key], b[key])...)
		}
		for key := range b {
			if _, ok := a[key]; !ok {
				out = append(out, "+"+path+key)
			}
		}
	case []any:
		b, _ := b.([]any)
		if len(b) < len(a) {
			return []string{path + " is shorter"}
		}
		for i := range a {
			out = append(out, differences(fmt.Sprintf("%s%d.", path, i), a[i], b[i])...)
		}
		if n := len(b) - len(a); n > 0 {
			out = append(out, fmt.Sprintf("+%s%d more", path, n))
		}
	default:
		if !reflect.DeepEqual(a, b) {
			out = append(out, fmt.Sprintf("%s %v -> %v", path, a, b))
		}
	}
	sort.Strings(out)
	return out
}

func TestWithRig(t *testing.T) {
	source := partsFile()
	before := bytes.Clone(source)
	m := mustParse(t, source)
	rig := mustRig(t, bend(m))
	names := []string{"Hips", "a <b> & é", "Head"}
	b, err := m.WithRig(rig, names)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, before) {
		t.Error("the input was changed")
	}
	samePlaces(t, pose(t, b, nil), m.positions)
	// With a turned joint, every vertex must move as its own weights say.
	turn := matrix{0, 1, 0, 0, -1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1} // 90 degrees around z
	moved := make([][3]float32, len(m.positions))
	for v, p := range m.positions {
		var to [3]matrix // from the rest pose to the pose, for each joint
		to[0] = identity
		for j := 1; j < 3; j++ { // the second joint turns, and the third one follows it
			at, back := rig.Joints[1].Position, identity
			back[12], back[13], back[14] = -at[0], -at[1], -at[2]
			there := turn
			copy(there[12:], at[:])
			to[j] = there.times(back)
		}
		for k, j := range rig.joints[v] {
			at := to[j].apply(vector{float64(p[0]), float64(p[1]), float64(p[2])})
			for x := range at {
				moved[v][x] += rig.weights[v][k] * float32(at[x])
			}
		}
	}
	samePlaces(t, pose(t, b, map[int]matrix{1: turn}), moved)

	old, oldBin := decode(t, source)
	doc, bin := decode(t, b)
	if !bytes.HasPrefix(bin, oldBin) {
		t.Error("the old binary part is not the start of the new one")
	}
	if !bytes.HasSuffix(b, source[len(source)-12:]) {
		t.Error("the unknown chunk is gone")
	}
	want := []string{
		"+accessors.13 more", // 2 for each of the 5 parts, and 1 for each of the 3 skins
		"+bufferViews.3 more",
		"+meshes.1.primitives.0.attributes.JOINTS_0",
		"+meshes.1.primitives.0.attributes.WEIGHTS_0",
		"+meshes.2 more", // the hidden node keeps the shared one
		"+nodes.2.skin",
		"+nodes.5 more", // 3 joints, and new places for "small" and "lever"
		"+scenes.1.nodes.3 more",
		"+skins",
		fmt.Sprintf("buffers.0.byteLength. 157 -> %d", len(bin)),
		"nodes.1.mesh is gone",
		"nodes.1.weights is gone",
		"nodes.2.mesh. 0 -> 3",
		"nodes.3.mesh is gone",
	}
	if got := differences("", old, doc); !slices.Equal(got, want) {
		t.Errorf("differences\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !bytes.Contains(b, []byte(`"exact":0.500788331,"one":1.0`)) || !bytes.Contains(b, []byte(`"power":1e3,"text":"<b> & é"`)) {
		t.Error("numbers or texts were written in another way")
	}

	nodes := doc["nodes"].([]any)
	for i, want := range map[int]string{
		7:  `{"children":[8],"name":"Hips","translation":[0.1,0.2,0.3]}`,
		8:  `{"children":[9],"name":"a <b> & é","translation":[0,1.3,0]}`,
		9:  `{"name":"Head","translation":[1.9,0,-1.3]}`,
		10: `{"mesh":2,"name":"small","skin":0,"weights":[0.5]}`,
		11: `{"mesh":1,"name":"lever","skin":2}`,
	} {
		if got, _ := encode(nodes[i]); string(got) != want {
			t.Errorf("node %d is %s, want %s", i, got, want)
		}
	}
	scene, _ := json.Marshal(doc["scenes"].([]any)[1])
	if string(scene) != `{"name":"main","nodes":[0,2,3,5,7,10,11]}` {
		t.Errorf("the scene is %s", scene)
	}
	// A copy has the morph targets, materials and extensions of its mesh.
	shared, copied := doc["meshes"].([]any)[0], doc["meshes"].([]any)[2]
	if got := differences("", shared, copied); len(got) != 4 || !strings.HasPrefix(got[0], "+primitives.0.attributes.JOINTS_0") {
		t.Errorf("the copy of the mesh differs in %v", got)
	}

	// The same mesh can be used again, as WithRig changes nothing in it.
	again, err := m.WithRig(rig, names)
	if err != nil || !bytes.Equal(again, b) {
		t.Errorf("the second file is another one, %v", err)
	}
	if _, err := m.WithRig(rig, names[:2]); err == nil {
		t.Error("two names for three joints were accepted")
	}
	if _, err := mustParse(t, pack(triangle, triangleData())).WithRig(rig, names); err == nil {
		t.Error("the skeleton of another mesh was accepted")
	}
	if _, err := ParseMesh(b); err == nil || err.(*Refusal).Code != alreadyRigged {
		t.Errorf("the rigged file as an input: %v", err)
	}
}

// A file as TRELLIS.2 makes it: the result is the input plus one skin.
func TestWithRigOneNode(t *testing.T) {
	source := pack(triangle, triangleData())
	m := mustParse(t, source)
	b, err := m.WithRig(mustRig(t, bend(m)), []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	samePlaces(t, pose(t, b, nil), m.positions)
	old, _ := decode(t, source)
	doc, _ := decode(t, b)
	want := []string{
		"+accessors.3 more", "+bufferViews.3 more",
		"+meshes.0.primitives.0.attributes.JOINTS_0", "+meshes.0.primitives.0.attributes.WEIGHTS_0",
		"+nodes.0.skin", "+nodes.3 more", "+scenes.0.nodes.1 more", "+skins",
		"buffers.0.byteLength. 42 -> 308",
	}
	if got := differences("", old, doc); !slices.Equal(got, want) {
		t.Errorf("differences\n%s", strings.Join(got, "\n"))
	}
}

func TestReadRig(t *testing.T) {
	m := mustParse(t, partsFile())
	r := bend(m)
	r.weights[2] = [4]float32{1, 0, 0, 0} // the joints of the zeros become 0
	// The engine turns -0 into 0. Here the mesh has the -0.
	m.positions[7][1] = float32(math.Copysign(0, -1))
	file := r.bytes()
	m.positions[7][1] = 0
	rig, err := ReadRig(file, m)
	if err != nil {
		t.Fatal(err)
	}
	if rig.joints[2] != [4]uint16{2, 0, 0, 0} || rig.joints[3] != [4]uint16{0, 1, 2, 0} || rig.weights[3] != [4]float32{0.5, 0.3125, 0.1875, 0} {
		t.Errorf("joints %v, weights %v", rig.joints[2:4], rig.weights[2:4])
	}
	if j := rig.Joints[2]; j.Parent != 1 || sideways(minus(j.Position, vector{2, 0, -1})) > 1e-9 || math.Abs(j.Position[1]-1.5) > 1e-9 {
		t.Errorf("the last joint is %+v", j)
	}
}

func TestReadRigRefuses(t *testing.T) {
	m := mustParse(t, partsFile())
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	change := func(path, value string) func(*reply) []byte {
		return func(r *reply) []byte {
			f, err := open(r.bytes(), maxJSON)
			if err != nil {
				t.Fatal(err)
			}
			text, _ := encode(f.doc)
			return pack(with(t, string(text), map[string]string{path: value}), f.bin)
		}
	}
	other := func(edit func(*Mesh)) func(*reply) []byte {
		return func(r *reply) []byte {
			changed := *r.mesh
			changed.positions, changed.corners = slices.Clone(r.mesh.positions), slices.Clone(r.mesh.corners)
			edit(&changed)
			r.mesh = &changed
			return r.bytes()
		}
	}
	weights := func(w ...float32) func(*reply) []byte {
		return func(r *reply) []byte { r.weights[5] = [4]float32(w); return r.bytes() }
	}
	for name, c := range map[string]struct {
		file func(*reply) []byte
		want string
	}{
		"not a GLB file":       {func(*reply) []byte { return []byte("error") }, "not a GLB file"},
		"a moved vertex":       {other(func(m *Mesh) { m.positions[3][1] += 1e-6 }), "changed the mesh: vertex 3"},
		"a changed triangle":   {other(func(m *Mesh) { m.corners[7], m.corners[8] = m.corners[8], m.corners[7] }), "changed the mesh: triangle 2"},
		"a missing triangle":   {other(func(m *Mesh) { m.corners = m.corners[3:] }), "changed the mesh: it has 17 vertices and 6 triangles instead of 17 and 7"},
		"no skeleton":          {func(r *reply) []byte { return r.mesh.EngineFile() }, "no skeleton"},
		"two roots":            {func(r *reply) []byte { r.parents[2] = -1; return r.bytes() }, "two roots, the joints 0 and 2"},
		"no joints":            {change("skins.0.joints", "[]"), "0 joints"},
		"a joint listed twice": {change("skins.0.joints", "[0,1,1]"), "twice"},
		"no such joint":        {change("skins.0.joints", "[0,1,9]"), `"nodes"`},
		"a child first":        {change("skins.0.joints", "[0,2,1]"), "joint 1 comes before its parent, joint 2"},
		"a parent of itself":   {change("nodes.2.children", "[2]"), "joint 2 comes before its parent"},
		"two parents":          {change("nodes.0.children", "[1,2]"), "joint 2 has two parents"},
		"a turned joint":       {change("nodes.1.rotation", "[0,0,0,1]"), "joint 1 has a rotation"},
		"a far joint":          {change("nodes.1.translation", "[0,1e300,0]"), "joint 1 has no usable position"},
		"a root not on top":    {change("scenes.0.nodes", "[3]"), "not at the top of the scene"},
		"one matrix too few":   {change("skins.0.inverseBindMatrices", "0"), "wrong type"},
		"no matrices":          {change("skins.0.inverseBindMatrices", ""), `"accessors"`},
		"fewer matrices":       {change("accessors.4.count", "2"), "3 joints, but 2 inverse bind matrices"},
		"two meshes":           {change("meshes", "[{},{}]"), "2 meshes"},
		"no primitive":         {change("meshes.0.primitives", "[]"), "one list of triangles"},
		"no joint indices":     {change("meshes.0.primitives.0.attributes.JOINTS_0", ""), `"accessors"`},
		"no weights":           {change("meshes.0.primitives.0.attributes.WEIGHTS_0", ""), `"accessors"`},
		"too few weights":      {change("accessors.3.count", "16"), "weights for 16 vertices, but the mesh has 17"},
		"a wrong joint":        {func(r *reply) []byte { r.joints[5][1] = 3; return r.bytes() }, "vertex 5 follows joint 3"},
		"a negative weight":    {weights(1.5, -0.5, 0, 0), "vertex 5 has the weight -0.5"},
		"no number":            {weights(1, nan, 0, 0), "vertex 5 has the weight NaN"},
		"an endless weight":    {weights(inf, 0, 0, 0), "vertex 5 has the weight +Inf"},
		"weights too small":    {weights(0.5, 0.48, 0, 0), "add up to 0.980"},
		"weights too large":    {weights(0.5, 0.5, 0.02, 0), "add up to 1.020"},
		"no weight at all":     {weights(0, 0, 0, 0), "add up to 0.000"},
	} {
		if rig, err := ReadRig(c.file(bend(m)), m); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, %v, want %q", name, rig != nil, err, c.want)
		}
	}
	// An inverse matrix that is no transform.
	b := bend(m).bytes()
	f, err := open(b, maxJSON)
	if err != nil {
		t.Fatal(err)
	}
	inverse, err := f.values(4, "MAT4", typeFloat)
	if err != nil {
		t.Fatal(err)
	}
	copy(inverse.at(1), little(nan)) // f.bin is a part of b
	if _, err := ReadRig(b, m); err == nil || !strings.Contains(err.Error(), "inverse bind matrix of joint 1") {
		t.Errorf("a broken matrix: %v", err)
	}
}
