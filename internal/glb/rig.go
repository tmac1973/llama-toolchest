package glb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
)

// maxJoints is far above the 28 to 67 joints that the engine gave in tests.
const maxJoints = 1024

// Rig is a skeleton, and how much each vertex of a mesh follows each joint.
type Rig struct {
	Joints []Joint

	inverse []matrix // from the scene to each joint, in the rest pose
	// The four joints of each vertex and their weights, in the order of the
	// mesh's vertices.
	joints  [][4]uint16
	weights [][4]float32
}

// Joint is a joint in the rest pose. It has no rotation of its own.
type Joint struct {
	Parent   int // the index of the parent, which is lower than the joint's own; -1 for the root
	Position vector
	offset   vector // from the parent, as it is in the file, so that nothing is rounded
}

// skeleton reads the joints of the first skin, and the nodes that they are. It
// accepts only what WithRig writes: one tree of joints that have nothing but a
// position, with its root at the top of the scene.
func (f *container) skeleton() (nodes []int, joints []Joint, err error) {
	skin, err := f.item("skins", 0)
	if err != nil {
		return nil, nil, errors.New("the GLB file has no skeleton")
	}
	nodes = f.integers(skin, "joints")
	if len(nodes) == 0 || len(nodes) > maxJoints {
		return nil, nil, fmt.Errorf("the skeleton has %d joints; 1 to %d are possible", len(nodes), maxJoints)
	}
	number := map[int]int{}
	for i, n := range nodes {
		if _, ok := number[n]; ok {
			return nil, nil, fmt.Errorf("the skeleton lists joint %d twice", i)
		}
		number[n] = i
	}
	joints = make([]Joint, len(nodes))
	for i := range joints {
		joints[i].Parent = -1
	}
	for i, n := range nodes {
		o, err := f.item("nodes", n)
		if err != nil {
			return nil, nil, err
		}
		for _, key := range []string{"matrix", "rotation", "scale"} {
			if o[key] != nil {
				return nil, nil, fmt.Errorf("joint %d has a %s; only a position is possible", i, key)
			}
		}
		if t := f.numbers(o, "translation", 3); t != nil {
			joints[i].offset = vector(t)
		}
		for _, c := range f.integers(o, "children") {
			child, ok := number[c]
			if !ok {
				continue
			}
			if child <= i {
				return nil, nil, fmt.Errorf("joint %d comes before its parent, joint %d", child, i)
			}
			if joints[child].Parent >= 0 {
				return nil, nil, fmt.Errorf("joint %d has two parents", child)
			}
			joints[child].Parent = i
		}
	}
	for i := range joints {
		j := &joints[i]
		j.Position = j.offset
		if j.Parent >= 0 {
			for k, x := range joints[j.Parent].Position {
				j.Position[k] += x
			}
		} else if i > 0 { // the first joint has no parent, as parents come first
			return nil, nil, fmt.Errorf("the skeleton has two roots, the joints 0 and %d", i)
		}
		if !finite(j.Position[:]...) {
			return nil, nil, fmt.Errorf("joint %d has no usable position", i)
		}
	}
	scene, err := f.item("scenes", f.integer(f.doc, "scene", 0))
	if err != nil {
		return nil, nil, err
	}
	top := false
	for _, n := range f.integers(scene, "nodes") {
		top = top || n == nodes[0]
	}
	if !top {
		return nil, nil, errors.New("the root of the skeleton is not at the top of the scene")
	}
	return nodes, joints, f.err
}

// ReadRig takes the skeleton and the weights from the engine's answer to m's
// EngineFile. It fails when the engine did not give back the same vertices and
// triangles, because the weights would then belong to other vertices.
func ReadRig(b []byte, m *Mesh) (*Rig, error) {
	f, err := open(b, maxJSON)
	if err != nil {
		return nil, err
	}
	_, joints, err := f.skeleton()
	if err != nil {
		return nil, err
	}
	r := &Rig{Joints: joints}
	if err := f.readInverse(r); err != nil {
		return nil, err
	}
	meshes := f.objects(f.doc, "meshes")
	if len(meshes) != 1 {
		return nil, fmt.Errorf("the engine gave back %d meshes instead of one", len(meshes))
	}
	primitives := f.objects(meshes[0], "primitives")
	if len(primitives) != 1 || f.integer(primitives[0], "mode", modeTriangles) != modeTriangles {
		return nil, errors.New("the engine did not give back one list of triangles")
	}
	attributes := f.object(primitives[0], "attributes")
	if err := f.compare(m, f.integer(attributes, "POSITION", none), f.integer(primitives[0], "indices", none)); err != nil {
		return nil, err
	}
	if err := f.readWeights(r, len(m.positions), f.integer(attributes, "JOINTS_0", none), f.integer(attributes, "WEIGHTS_0", none)); err != nil {
		return nil, err
	}
	return r, f.err
}

func (f *container) readInverse(r *Rig) error {
	skin, err := f.item("skins", 0)
	if err != nil {
		return err
	}
	inverse, err := f.values(f.integer(skin, "inverseBindMatrices", none), "MAT4", typeFloat)
	if err != nil {
		return err
	}
	if inverse.count != len(r.Joints) {
		return fmt.Errorf("the skeleton has %d joints, but %d inverse bind matrices", len(r.Joints), inverse.count)
	}
	r.inverse = make([]matrix, inverse.count)
	for i := range r.inverse {
		m := &r.inverse[i]
		for k := range m {
			m[k] = float64(float(inverse.at(i)[4*k:]))
		}
		if !finite(m[:]...) || m[3] != 0 || m[7] != 0 || m[11] != 0 || m[15] != 1 {
			return fmt.Errorf("the inverse bind matrix of joint %d is not a transform", i)
		}
	}
	return nil
}

// compare makes sure that the file has the vertices and triangles of m, in the
// same order. It compares numbers and not bytes, as the engine turns -0 into 0.
func (f *container) compare(m *Mesh, position, index int) error {
	positions, err := f.values(position, "VEC3", typeFloat)
	if err != nil {
		return err
	}
	corners, err := f.values(index, "SCALAR", typeInt, typeShort, typeByte)
	if err != nil {
		return err
	}
	if positions.count != len(m.positions) || corners.count != len(m.corners) {
		return fmt.Errorf("the engine changed the mesh: it has %d vertices and %d triangles instead of %d and %d",
			positions.count, corners.count/3, len(m.positions), len(m.corners)/3)
	}
	for i, want := range m.positions {
		if floats3(positions.at(i)) != want {
			return fmt.Errorf("the engine changed the mesh: vertex %d is at another place", i)
		}
	}
	for i, want := range m.corners {
		if unsigned(corners.at(i)) != want {
			return fmt.Errorf("the engine changed the mesh: triangle %d is another one", i/3)
		}
	}
	return nil
}

func (f *container) readWeights(r *Rig, vertices, joint, weight int) error {
	joints, err := f.values(joint, "VEC4", typeShort)
	if err != nil {
		return err
	}
	weights, err := f.values(weight, "VEC4", typeFloat)
	if err != nil {
		return err
	}
	if joints.count != vertices || weights.count != vertices {
		return fmt.Errorf("the skeleton has weights for %d vertices, but the mesh has %d", min(joints.count, weights.count), vertices)
	}
	r.joints, r.weights = make([][4]uint16, vertices), make([][4]float32, vertices)
	for i := range vertices {
		sum := 0.0
		for k := range 4 {
			j, w := binary.LittleEndian.Uint16(joints.at(i)[2*k:]), float(weights.at(i)[4*k:])
			if int(j) >= len(r.Joints) {
				return fmt.Errorf("vertex %d follows joint %d, which does not exist", i, j)
			}
			if !finite(float64(w)) || w < 0 {
				return fmt.Errorf("vertex %d has the weight %v", i, w)
			}
			if w == 0 {
				j = 0 // glTF asks for this
			}
			r.joints[i][k], r.weights[i][k] = j, w
			sum += float64(w)
		}
		if sum < 0.99 || sum > 1.01 {
			return fmt.Errorf("the weights of vertex %d add up to %.3f instead of 1", i, sum)
		}
	}
	return nil
}

// WithRig is the file that m was read from, with the skeleton and the weights
// added. Everything else stays as it was: textures, materials, geometry, and
// also what this package does not know. names has a name for each joint.
func (m *Mesh) WithRig(r *Rig, names []string) ([]byte, error) {
	if len(names) != len(r.Joints) {
		return nil, fmt.Errorf("%d names for %d joints", len(names), len(r.Joints))
	}
	if len(r.joints) != len(m.positions) || len(r.weights) != len(m.positions) || len(r.inverse) != len(r.Joints) {
		return nil, errors.New("the skeleton belongs to another mesh")
	}
	f, err := open(m.source, maxJSON)
	if err != nil {
		return nil, err
	}
	nodes := f.objects(f.doc, "nodes")
	meshes := f.objects(f.doc, "meshes")
	scene, err := f.item("scenes", m.scene)
	if err != nil {
		return nil, err
	}

	jointNodes := make([]int, len(r.Joints))
	entries := make([]object, len(r.Joints))
	for i, j := range r.Joints {
		entries[i] = object{"name": names[i], "translation": j.offset}
		jointNodes[i] = f.append("nodes", entries[i])
		if j.Parent >= 0 {
			children, _ := entries[j.Parent]["children"].([]int)
			entries[j.Parent]["children"] = append(children, jointNodes[i])
		}
	}
	tops := append(f.list(scene, "nodes"), jointNodes[0])

	joints, weights := make([]byte, 0, 8*len(r.joints)), make([]byte, 0, 16*len(r.weights))
	for i := range r.joints {
		for k := range 4 {
			joints = binary.LittleEndian.AppendUint16(joints, r.joints[i][k])
			weights = appendFloat(weights, float64(r.weights[i][k]))
		}
	}
	// glTF ignores the transform of a node that has a skin, so it goes into the
	// matrices.
	inverse := make([]byte, 0, 64*len(r.Joints)*len(m.shown))
	for _, s := range m.shown {
		for i, j := range r.inverse {
			both := j.times(s.world)
			if !finite(both[:]...) {
				return nil, fmt.Errorf("the size of node %d is too large for joint %d", s.node, i)
			}
			for _, x := range both {
				inverse = appendFloat(inverse, x)
			}
		}
	}
	// Accessors for vertices that share a view need a stride.
	jointView := f.add(joints, object{"byteStride": 8, "target": targetData})
	weightView := f.add(weights, object{"byteStride": 16, "target": targetData})
	inverseView := f.add(inverse, object{})

	users := map[int]int{} // the nodes that show each mesh, in any scene
	for _, n := range nodes {
		users[f.integer(n, "mesh", none)]++
	}
	for i, s := range m.shown {
		mesh, entry := s.mesh, meshes[s.mesh]
		if users[mesh] > 1 { // the last one keeps the mesh itself
			users[mesh]--
			entry = maps.Clone(entry)
			mesh = f.append("meshes", entry)
		}
		// Parts of a copy are copied one by one. The rest is shared, as it does
		// not change.
		primitives := append([]any(nil), f.list(entry, "primitives")...)
		for _, p := range s.parts {
			primitive := maps.Clone(primitives[p.primitive].(object))
			attributes := maps.Clone(f.object(primitive, "attributes"))
			attributes["JOINTS_0"] = f.append("accessors", object{
				"bufferView": jointView, "byteOffset": 8 * p.first,
				"componentType": typeShort, "count": p.count, "type": "VEC4",
			})
			attributes["WEIGHTS_0"] = f.append("accessors", object{
				"bufferView": weightView, "byteOffset": 16 * p.first,
				"componentType": typeFloat, "count": p.count, "type": "VEC4",
			})
			primitive["attributes"] = attributes
			primitives[p.primitive] = primitive
		}
		entry["primitives"] = primitives

		skin := f.append("skins", object{
			"joints": jointNodes, "skeleton": jointNodes[0],
			"inverseBindMatrices": f.append("accessors", object{
				"bufferView": inverseView, "byteOffset": 64 * len(r.Joints) * i,
				"componentType": typeFloat, "count": len(r.Joints), "type": "MAT4",
			}),
		})
		node := nodes[s.node]
		if s.top != s.node || node["matrix"] != nil || node["translation"] != nil || node["rotation"] != nil || node["scale"] != nil {
			// A node with a skin belongs to the top of the scene, and without a
			// transform. The old one stays for its children.
			moved := object{}
			for _, key := range []string{"name", "weights"} {
				if node[key] != nil {
					moved[key] = node[key]
				}
			}
			delete(node, "mesh")
			delete(node, "weights") // of the morph targets, so they belong to the mesh
			node = moved
			tops = append(tops, f.append("nodes", node))
		}
		node["mesh"], node["skin"] = mesh, skin
	}
	scene["nodes"] = tops
	if f.err != nil {
		return nil, f.err
	}
	return f.bytes()
}
