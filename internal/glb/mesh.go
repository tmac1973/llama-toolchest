package glb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

// A model may have at most this much. The engine takes no more vertices.
const (
	MaxVertices  = 4 << 20
	maxTriangles = 8 << 20
	// maxParts bounds the primitives that the scene shows. Each of them gets
	// entries of its own in the rigged file, however few triangles it has.
	maxParts = 4096
)

// The codes of a Refusal.
const (
	badGLB           = "bad_glb"
	unsupportedGLB   = "unsupported_glb"
	alreadyRigged    = "already_rigged"
	hasAnimation     = "has_animation"
	noTriangles      = "no_triangles"
	tooManyVertices  = "too_many_vertices"
	tooManyTriangles = "too_many_triangles"
)

// Refusal is the reason why a file cannot get a skeleton. Message is a text
// for the user.
type Refusal struct {
	Code, Message string
}

func (r *Refusal) Error() string { return r.Message }

func refuse(code, format string, a ...any) error {
	return &Refusal{code, fmt.Sprintf(format, a...)}
}

// Mesh is everything that the scene of a GLB file shows, as one list of
// vertices and one of triangles, with the transforms of the nodes applied.
type Mesh struct {
	source    []byte // the file
	scene     int
	positions [][3]float32
	corners   []uint32 // three for each triangle
	shown     []shown
}

// shown is a node with a mesh.
type shown struct {
	node, mesh int
	top        int    // the node at the top of the scene that it is under, or itself
	world      matrix // from the mesh to the scene
	parts      []part
}

// part is a primitive of a shown mesh. Its vertices start at first.
type part struct {
	primitive, first, count int
}

// ParseMesh reads what the default scene of a GLB file shows. It keeps b, which
// must not be changed afterwards. Every error is a *Refusal.
//
// The file can come from anybody, so the order matters: nothing walks the nodes
// before they are known to be a tree, and nothing takes memory for vertices
// before their number is known to be in the file and below the limit.
func ParseMesh(b []byte) (*Mesh, error) {
	p := parser{mesh: &Mesh{source: b}}
	for _, step := range []func() error{
		p.open, p.checkExtensions, p.checkRig, p.checkPrimitives, p.checkTree, p.walk, p.load,
	} {
		err := step()
		if err == nil {
			err = p.err
		}
		if refusal := (*Refusal)(nil); err != nil && !errors.As(err, &refusal) {
			err = refuse(badGLB, "%v", err)
		}
		if err != nil {
			return nil, err
		}
	}
	return p.mesh, nil
}

type parser struct {
	*container
	mesh   *Mesh
	nodes  []node
	meshes [][]primitive // without the primitives that have no positions
	rigged bool          // a primitive has joints
	total  struct{ vertices, triangles int }
}

type node struct {
	mesh, skin int
	children   []int
}

type primitive struct {
	index, mode, position, corners int
}

func (p *parser) open() error {
	f, err := open(p.mesh.source, maxJSON)
	if err != nil {
		return err
	}
	p.container = f
	for _, mesh := range f.objects(f.doc, "meshes") {
		var drawn []primitive
		for i, o := range f.objects(mesh, "primitives") {
			attributes := f.object(o, "attributes")
			p.rigged = p.rigged || attributes["JOINTS_0"] != nil
			if attributes["POSITION"] == nil {
				continue // nothing to draw
			}
			drawn = append(drawn, primitive{
				index:    i,
				mode:     f.integer(o, "mode", modeTriangles),
				position: f.integer(attributes, "POSITION", none),
				corners:  f.integer(o, "indices", none),
			})
		}
		p.meshes = append(p.meshes, drawn)
	}
	// A file can have millions of empty nodes, so their list does not grow bit
	// by bit.
	nodes := f.objects(f.doc, "nodes")
	p.nodes = make([]node, len(nodes))
	for i, o := range nodes {
		p.nodes[i] = node{f.integer(o, "mesh", none), f.integer(o, "skin", none), f.integers(o, "children")}
	}
	return nil
}

// notSupported are extensions that change how the mesh or the textures are
// stored, or how often a mesh is shown. The browser's viewer would download a
// decoder for the third one from another host.
var notSupported = map[string]string{
	"KHR_draco_mesh_compression": "the file is compressed with %s; save it without compression",
	"EXT_meshopt_compression":    "the file is compressed with %s; save it without compression",
	"KHR_texture_basisu":         "the file has KTX2 textures (%s); save it with PNG, JPEG or WebP textures",
	"EXT_mesh_gpu_instancing":    "the file shows copies of a mesh with %s; save it with a separate object for each copy",
}

func (p *parser) checkExtensions() error {
	required := p.texts(p.doc, "extensionsRequired")
	for _, name := range append(p.texts(p.doc, "extensionsUsed"), required...) {
		if text, ok := notSupported[name]; ok {
			return refuse(unsupportedGLB, text, name)
		}
	}
	for _, name := range required {
		if name != "EXT_texture_webp" && name != "KHR_texture_transform" && !strings.HasPrefix(name, "KHR_materials_") {
			return refuse(unsupportedGLB, "the file needs the glTF extension %q, which is not supported; save it without it", name)
		}
	}
	for _, buffer := range p.objects(p.doc, "buffers") {
		if buffer["uri"] != nil {
			return refuse(unsupportedGLB, "the file keeps data outside its binary part; save it as one GLB file")
		}
	}
	// The browser's viewer would load such an image, also from another host.
	for _, image := range p.objects(p.doc, "images") {
		uri, _ := image["uri"].(string)
		if image["uri"] != nil && !strings.HasPrefix(strings.ToLower(uri), "data:") {
			return refuse(unsupportedGLB, "the file uses an image that is not inside it; save it with its textures included")
		}
	}
	return nil
}

func (p *parser) checkRig() error {
	if p.rigged || len(p.list(p.doc, "skins")) > 0 {
		return refuse(alreadyRigged, "the model already has a skeleton; send it without one")
	}
	if len(p.list(p.doc, "animations")) > 0 {
		return refuse(hasAnimation, "the model has an animation, which a skeleton would make wrong; send it without one")
	}
	return nil
}

func (p *parser) checkPrimitives() error {
	for _, mesh := range p.meshes {
		for _, q := range mesh {
			if q.mode != modeTriangles {
				return refuse(unsupportedGLB, "the model has points, lines, triangle strips or triangle fans; save it with plain triangles")
			}
			// A missing accessor is for checkTree, after all files that are
			// whole but not supported.
			position, err := p.accessor(q.position)
			if err == nil && position.component != typeFloat {
				return refuse(unsupportedGLB, "the positions of the model are not 32-bit floating-point numbers; save it without quantization")
			}
			corners, cornersErr := p.accessor(q.corners)
			if err == nil && position.sparse || cornersErr == nil && corners.sparse {
				return refuse(unsupportedGLB, "the model has sparse accessors, which are not supported")
			}
		}
	}
	return nil
}

// checkTree makes sure that no node has two parents and that every index is
// inside its list.
func (p *parser) checkTree() error {
	child := make([]bool, len(p.nodes))
	for i, n := range p.nodes {
		if n.mesh != none && (n.mesh < 0 || n.mesh >= len(p.meshes)) {
			return fmt.Errorf("node %d shows a mesh that the GLB file does not have", i)
		}
		if n.skin != none { // there are no skins, and WithRig adds some
			return fmt.Errorf("node %d has a skin that the GLB file does not have", i)
		}
		for _, c := range n.children {
			if c < 0 || c >= len(p.nodes) {
				return fmt.Errorf("node %d has a child that the GLB file does not have", i)
			}
			if child[c] {
				return fmt.Errorf("node %d is a child more than once", c)
			}
			child[c] = true
		}
	}
	scenes := p.objects(p.doc, "scenes")
	if len(scenes) == 0 {
		return errors.New("the GLB file has no scene")
	}
	if p.mesh.scene = p.integer(p.doc, "scene", 0); p.mesh.scene < 0 || p.mesh.scene >= len(scenes) {
		return errors.New("the GLB file's default scene does not exist")
	}
	seen := make([]int, len(p.nodes)) // the last scene that lists the node, counted from 1
	for i, scene := range scenes {
		for _, root := range p.integers(scene, "nodes") {
			if root < 0 || root >= len(p.nodes) {
				return fmt.Errorf("scene %d lists a node that the GLB file does not have", i)
			}
			if child[root] || seen[root] == i+1 {
				return fmt.Errorf("scene %d lists node %d, which has another place too", i, root)
			}
			seen[root] = i + 1
		}
	}
	for _, mesh := range p.meshes {
		for _, q := range mesh {
			if _, err := p.positions(q); err != nil {
				return err
			}
			if _, err := p.corners(q); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *parser) positions(q primitive) (values, error) {
	return p.values(q.position, "VEC3", typeFloat)
}

// corners are the indices of a primitive, and nothing when it has none.
func (p *parser) corners(q primitive) (values, error) {
	if q.corners == none {
		return values{}, nil
	}
	return p.values(q.corners, "SCALAR", typeByte, typeShort, typeInt)
}

// walk lists the nodes that show something, and adds up what they show. The
// nodes are a tree, so it comes to each of them once at most.
func (p *parser) walk() error {
	type visit struct {
		node, top int
		parent    *matrix
	}
	scenes := p.objects(p.doc, "scenes")
	tops := p.integers(scenes[p.mesh.scene], "nodes")
	next := make([]visit, 0, len(tops)) // the last one comes first
	for i := len(tops) - 1; i >= 0; i-- {
		next = append(next, visit{tops[i], tops[i], &identity})
	}
	times := map[int]int{} // how often a mesh is shown
	parts := 0
	for len(next) > 0 {
		at := next[len(next)-1]
		next = next[:len(next)-1]
		n := p.nodes[at.node]
		world, err := p.transform(at.node)
		if err != nil {
			return err
		}
		world = at.parent.times(world)
		for i := len(n.children) - 1; i >= 0; i-- {
			next = append(next, visit{n.children[i], at.top, &world})
		}
		if n.mesh == none || len(p.meshes[n.mesh]) == 0 {
			continue
		}
		s := shown{node: at.node, mesh: n.mesh, top: at.top, world: world}
		for _, q := range p.meshes[n.mesh] {
			if parts++; parts > maxParts {
				return refuse(unsupportedGLB, "the model has more than %d separate parts; join them", maxParts)
			}
			positions, err := p.positions(q)
			if err != nil {
				return err
			}
			corners, err := p.corners(q)
			if err != nil {
				return err
			}
			if q.corners == none {
				corners.count = positions.count
			}
			s.parts = append(s.parts, part{q.index, p.total.vertices, positions.count})
			if p.total.vertices += positions.count; p.total.vertices > MaxVertices {
				return refuse(tooManyVertices, "the model has more than %d vertices; reduce it first", MaxVertices)
			}
			if p.total.triangles += corners.count / 3; p.total.triangles > maxTriangles {
				return refuse(tooManyTriangles, "the model has more than %d triangles; reduce it first", maxTriangles)
			}
		}
		times[n.mesh]++
		p.mesh.shown = append(p.mesh.shown, s)
	}
	if p.total.triangles == 0 {
		return refuse(noTriangles, "the scene of the file shows no triangles")
	}
	if err := p.checkScenes(scenes); err != nil {
		return err
	}
	return p.checkCopies(times)
}

// checkScenes refuses a file in which a second scene shows the same meshes. The
// skeleton goes into the default scene, so the other one would lose its model.
func (p *parser) checkScenes(scenes []object) error {
	top := map[int]bool{}
	for _, s := range p.mesh.shown {
		top[s.top] = true
	}
	for i, scene := range scenes {
		for _, root := range p.integers(scene, "nodes") {
			if i != p.mesh.scene && top[root] {
				return refuse(unsupportedGLB, "two scenes of the file show the same objects; save it with one scene")
			}
		}
	}
	return nil
}

// checkCopies refuses a file whose rigged copy would have a much longer JSON
// part. Nodes that share a mesh need a copy of its entry each, and the entry
// can have any amount of text in it.
func (p *parser) checkCopies(times map[int]int) error {
	length := 0
	for mesh, n := range times {
		if n == 1 {
			continue
		}
		entry, err := p.item("meshes", mesh)
		if err != nil {
			return err
		}
		text, err := encode(entry)
		if err != nil {
			return err
		}
		if length += n * len(text); length > maxJSON {
			return refuse(unsupportedGLB, "the file shows the same meshes too many times; join the objects")
		}
	}
	return nil
}

// transform is a node's own transform.
func (p *parser) transform(i int) (matrix, error) {
	o, err := p.item("nodes", i)
	if err != nil {
		return matrix{}, err
	}
	if m := p.numbers(o, "matrix", 16); m != nil {
		for k, want := range map[int]float64{3: 0, 7: 0, 11: 0, 15: 1} {
			if !(math.Abs(m[k]-want) < 1e-6) {
				return matrix{}, fmt.Errorf("the matrix of node %d is not a transform", i)
			}
			m[k] = want
		}
		return matrix(m), nil
	}
	out := identity
	if r := p.numbers(o, "rotation", 4); r != nil {
		x, y, z, w := r[0], r[1], r[2], r[3]
		length := x*x + y*y + z*z + w*w
		if !(length > 0) {
			return matrix{}, fmt.Errorf("the rotation of node %d is empty", i)
		}
		s := 2 / length // 2 for a rotation of length 1, as it should be
		out = matrix{
			1 - s*(y*y+z*z), s * (x*y + w*z), s * (x*z - w*y), 0,
			s * (x*y - w*z), 1 - s*(x*x+z*z), s * (y*z + w*x), 0,
			s * (x*z + w*y), s * (y*z - w*x), 1 - s*(x*x+y*y), 0,
			0, 0, 0, 1,
		}
	}
	if scale := p.numbers(o, "scale", 3); scale != nil {
		for k := range 12 {
			if k%4 != 3 {
				out[k] *= scale[k/4]
			}
		}
	}
	if t := p.numbers(o, "translation", 3); t != nil {
		copy(out[12:], t)
	}
	return out, p.err
}

// load reads the vertices and the triangles.
func (p *parser) load() error {
	for _, s := range p.mesh.shown {
		if !finite(s.world[:]...) {
			return fmt.Errorf("node %d has a transform that is too large", s.node)
		}
		if s.world.mirrors() {
			return refuse(unsupportedGLB, "a part of the model is mirrored by a negative scale; apply the scale and save it again")
		}
	}
	m := p.mesh
	m.positions = make([][3]float32, 0, p.total.vertices)
	m.corners = make([]uint32, 0, 3*p.total.triangles)
	for _, s := range m.shown {
		primitives := p.meshes[s.mesh]
		for i, part := range s.parts {
			positions, err := p.positions(primitives[i])
			if err != nil {
				return err
			}
			for v := range positions.count {
				var at vector
				for k, x := range floats3(positions.at(v)) {
					at[k] = float64(x)
				}
				to := s.world.apply(at)
				if !finite(at[:]...) || !finite(to[:]...) {
					return fmt.Errorf("a vertex of mesh %d has no usable position", s.mesh)
				}
				m.positions = append(m.positions, [3]float32{float32(to[0]), float32(to[1]), float32(to[2])})
			}
			corners, err := p.corners(primitives[i])
			if err != nil {
				return err
			}
			if corners.b == nil {
				for v := range part.count / 3 * 3 {
					m.corners = append(m.corners, uint32(part.first+v))
				}
			}
			for c := range corners.count / 3 * 3 {
				v := unsigned(corners.at(c))
				if uint64(v) >= uint64(part.count) {
					return fmt.Errorf("a triangle of mesh %d uses a vertex that it does not have", s.mesh)
				}
				m.corners = append(m.corners, uint32(part.first)+v)
			}
		}
	}
	return nil
}

// unsigned reads a whole number of 1, 2 or 4 bytes.
func unsigned(b []byte) uint32 {
	switch len(b) {
	case 1:
		return uint32(b[0])
	case 2:
		return uint32(binary.LittleEndian.Uint16(b))
	}
	return binary.LittleEndian.Uint32(b)
}

func float(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }

func floats3(b []byte) [3]float32 {
	return [3]float32{float(b), float(b[4:]), float(b[8:])}
}

func appendFloat(b []byte, x float64) []byte {
	return binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(x)))
}

// EngineFile is a GLB file for the rigging engine, with nothing in it but the
// vertices and the triangles of the mesh. The engine gives every vertex back at
// the same place of its list, so that ReadRig knows which one it is.
func (m *Mesh) EngineFile() []byte {
	low, high := m.positions[0], m.positions[0]
	positions := make([]byte, 0, 12*len(m.positions))
	for _, at := range m.positions {
		for k, x := range at {
			low[k], high[k] = min(low[k], x), max(high[k], x)
			positions = appendFloat(positions, float64(x))
		}
	}
	corners := make([]byte, 0, 4*len(m.corners))
	for _, v := range m.corners {
		corners = binary.LittleEndian.AppendUint32(corners, v)
	}
	// A 32-bit number keeps its exact value as a 64-bit one, and so in the JSON.
	exact := func(v [3]float32) vector { return vector{float64(v[0]), float64(v[1]), float64(v[2])} }
	f := container{doc: object{
		"asset":   object{"version": "2.0", "generator": "llama-toolchest"},
		"buffers": []any{object{}},
		"scene":   0,
		"scenes":  []any{object{"nodes": []int{0}}},
		"nodes":   []any{object{"mesh": 0}},
		"meshes": []any{object{"primitives": []any{object{
			"attributes": object{"POSITION": 0}, "indices": 1, "mode": modeTriangles,
		}}}},
	}}
	f.append("accessors", object{
		"bufferView": f.add(positions, object{"target": targetData}), "componentType": typeFloat,
		"count": len(m.positions), "type": "VEC3", "min": exact(low), "max": exact(high),
	})
	f.append("accessors", object{
		"bufferView": f.add(corners, object{"target": targetData + 1}), "componentType": typeInt,
		"count": len(m.corners), "type": "SCALAR",
	})
	b, err := f.bytes()
	if err != nil { // not possible: at most 150 MB of plain numbers
		panic(err)
	}
	return b
}
