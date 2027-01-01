package glb

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// pack is a GLB file with the given parts. A nil binary part is left out.
func pack(doc string, bin []byte) []byte {
	for len(doc)%4 != 0 {
		doc += " "
	}
	b := binary.LittleEndian.AppendUint32([]byte("glTF"), 2)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(doc)))
	b = append(append(b, "JSON"...), doc...)
	if bin != nil {
		b = addChunk(b, "BIN\x00", bin)
	}
	binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
	return b
}

func addChunk(b []byte, kind string, data []byte) []byte {
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	b = append(append(b, kind...), data...)
	binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
	return b
}

// little writes numbers as they are in the binary part.
func little(values ...any) []byte {
	var b bytes.Buffer
	for _, v := range values {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
	return b.Bytes()
}

// triangle is a file with one triangle. Its positions are accessor 0 and its
// indices accessor 1.
const triangle = `{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"mesh":0}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}],
"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"},{"bufferView":1,"componentType":5123,"count":3,"type":"SCALAR"}],
"bufferViews":[{"buffer":0,"byteLength":36},{"buffer":0,"byteOffset":36,"byteLength":6}],"buffers":[{"byteLength":42}]}`

func triangleData() []byte {
	return little([]float32{0, 0, 0, 1, 0, 0, 0, 1, 0}, []uint16{0, 1, 2, 0})
}

// with is a JSON text with some values replaced. The keys are paths, such as
// "nodes.0.mesh"; the values are JSON, and an empty one removes the key.
func with(t testing.TB, doc string, changes map[string]string) string {
	t.Helper()
	var root any
	if err := json.Unmarshal([]byte(doc), &root); err != nil {
		t.Fatal(err)
	}
	for path, text := range changes {
		var value any
		if text != "" {
			if err := json.Unmarshal([]byte(text), &value); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
		}
		at, keys := root, strings.Split(path, ".")
		for i, key := range keys {
			if list, ok := at.([]any); ok {
				var n int
				fmt.Sscan(key, &n)
				if i == len(keys)-1 {
					list[n] = value
				}
				at = list[n]
				continue
			}
			o := at.(map[string]any)
			if i == len(keys)-1 {
				if o[key] = value; text == "" {
					delete(o, key)
				}
			}
			at = o[key]
		}
	}
	b, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantRefusal(t *testing.T, name string, b []byte, code, text string) {
	t.Helper()
	m, err := ParseMesh(b)
	var r *Refusal
	if !errors.As(err, &r) {
		t.Errorf("%s: %v, %v, want a refusal", name, m, err)
		return
	}
	if r.Code != code || !strings.Contains(r.Message, text) {
		t.Errorf("%s: %s, %q, want %s, %q", name, r.Code, r.Message, code, text)
	}
}

func TestParseMeshRefuses(t *testing.T) {
	type changes = map[string]string
	nan := float32(math.NaN())
	for name, c := range map[string]struct {
		changes    changes
		bin        []byte
		code, text string
	}{
		"Draco":                    {changes{"extensionsUsed": `["KHR_draco_mesh_compression"]`, "extensionsRequired": `["KHR_draco_mesh_compression"]`, "accessors.0.bufferView": "", "accessors.1.bufferView": ""}, nil, unsupportedGLB, "compressed with KHR_draco_mesh_compression"},
		"meshopt":                  {changes{"extensionsUsed": `["EXT_meshopt_compression"]`}, nil, unsupportedGLB, "compressed with EXT_meshopt_compression"},
		"KTX2":                     {changes{"extensionsUsed": `["KHR_texture_basisu"]`}, nil, unsupportedGLB, "KTX2 textures"},
		"instancing":               {changes{"extensionsUsed": `["EXT_mesh_gpu_instancing"]`}, nil, unsupportedGLB, "EXT_mesh_gpu_instancing"},
		"quantized":                {changes{"extensionsRequired": `["KHR_materials_unlit","KHR_mesh_quantization"]`}, nil, unsupportedGLB, `"KHR_mesh_quantization"`},
		"another buffer":           {changes{"buffers.0.uri": `"model.bin"`}, nil, unsupportedGLB, "outside its binary part"},
		"an image on the web":      {changes{"images": `[{"uri":"data:image/png;base64,AAAA"},{"uri":"https://example.com/skin.png"}]`}, nil, unsupportedGLB, "an image that is not inside it"},
		"an image beside the file": {changes{"images": `[{"uri":"textures/data:skin.png"}]`}, nil, unsupportedGLB, "an image that is not inside it"},
		"an image with a number":   {changes{"images": `[{"uri":5}]`}, nil, unsupportedGLB, "an image that is not inside it"},
		"Draco and an image":       {changes{"extensionsUsed": `["KHR_draco_mesh_compression"]`, "images": `[{"uri":"skin.png"}]`}, nil, unsupportedGLB, "compressed with KHR_draco_mesh_compression"},
		"a skin":                   {changes{"skins": `[{"joints":[0]}]`}, nil, alreadyRigged, "already has a skeleton"},
		"joints":                   {changes{"meshes.0.primitives.0.attributes.JOINTS_0": `0`}, nil, alreadyRigged, "already has a skeleton"},
		"an animation":             {changes{"animations": `[{"channels":[],"samplers":[]}]`}, nil, hasAnimation, "has an animation"},
		"sparse positions":         {changes{"accessors.0.sparse": `{"count":1}`}, nil, unsupportedGLB, "sparse"},
		"sparse indices":           {changes{"accessors.1.sparse": `{"count":1}`}, nil, unsupportedGLB, "sparse"},
		"short positions":          {changes{"accessors.0.componentType": `5122`}, nil, unsupportedGLB, "floating-point"},
		"a strip":                  {changes{"meshes.0.primitives.0.mode": `5`}, nil, unsupportedGLB, "plain triangles"},
		"lines":                    {changes{"meshes.0.primitives.0.mode": `1`}, nil, unsupportedGLB, "plain triangles"},

		"no scene":                 {changes{"scenes": ""}, nil, badGLB, "has no scene"},
		"another default scene":    {changes{"scene": "1"}, nil, badGLB, "default scene"},
		"two parents":              {changes{"nodes": `[{"children":[2]},{"children":[2]},{"mesh":0}]`}, nil, badGLB, "node 2 is a child more than once"},
		"a child listed twice":     {changes{"nodes": `[{"children":[1,1]},{"mesh":0}]`}, nil, badGLB, "node 1 is a child more than once"},
		"a root that is a child":   {changes{"nodes": `[{"children":[1]},{"mesh":0}]`, "scenes.0.nodes": `[0,1]`}, nil, badGLB, "lists node 1"},
		"its own child":            {changes{"nodes.0.children": `[0]`}, nil, badGLB, "lists node 0"},
		"a root listed twice":      {changes{"scenes.0.nodes": `[0,0]`}, nil, badGLB, "lists node 0"},
		"no such root":             {changes{"scenes.0.nodes": `[7]`}, nil, badGLB, "lists a node"},
		"no such child":            {changes{"nodes.0.children": `[1]`}, nil, badGLB, "has a child"},
		"a negative child":         {changes{"nodes.0.children": `[-1]`}, nil, badGLB, "has a child"},
		"no such mesh":             {changes{"nodes.0.mesh": `1`}, nil, badGLB, "shows a mesh"},
		"mesh -1":                  {changes{"nodes.0.mesh": `-1`}, nil, badGLB, "shows a mesh"},
		"a skin that is not there": {changes{"nodes.0.skin": `0`}, nil, badGLB, "has a skin"},
		"no such accessor":         {changes{"meshes.0.primitives.0.attributes.POSITION": `9`}, nil, badGLB, `"accessors"`},
		"indices -1":               {changes{"meshes.0.primitives.0.indices": `-1`}, nil, badGLB, `"accessors"`},
		"positions without data":   {changes{"accessors.0.bufferView": ""}, nil, badGLB, "accessor 0 has no data"},
		"indices without data":     {changes{"accessors.1.bufferView": ""}, nil, badGLB, "accessor 1 has no data"},
		"no such buffer view":      {changes{"accessors.0.bufferView": "2"}, nil, badGLB, `"bufferViews"`},
		"a second buffer":          {changes{"buffers": `[{"byteLength":42},{"byteLength":42}]`, "bufferViews.0.buffer": "1"}, nil, badGLB, "binary chunk"},
		"no such buffer":           {changes{"bufferViews.0.buffer": "1"}, nil, badGLB, `"buffers"`},
		"a long accessor":          {changes{"accessors.0.count": `4`}, nil, badGLB, "accessor 0 is longer"},
		"a huge accessor":          {changes{"accessors.0.count": `4294967295`}, nil, badGLB, "accessor 0 is longer"},
		"an accessor too far back": {changes{"accessors.0.byteOffset": `4`}, nil, badGLB, "accessor 0 is longer"},
		"an empty accessor":        {changes{"accessors.0.count": `0`}, nil, badGLB, "accessor 0 is empty"},
		"a long view":              {changes{"bufferViews.1.byteLength": `7`}, nil, badGLB, "buffer view 1 is longer"},
		"a small stride":           {changes{"bufferViews.0.byteStride": `4`}, nil, badGLB, "the stride 4"},
		"a huge stride":            {changes{"bufferViews.0.byteStride": `4294967295`}, nil, badGLB, "the stride"},
		"a short binary part":      {nil, triangleData()[:40], badGLB, "missing or cut off"},
		"flat positions":           {changes{"accessors.0.type": `"VEC2"`}, nil, badGLB, "wrong type"},
		"float indices":            {changes{"accessors.1.componentType": `5126`}, nil, badGLB, "wrong type"},
		"half an index":            {changes{"nodes.0.mesh": `0.5`}, nil, badGLB, "whole number"},
		"a text for a list":        {changes{"nodes": `"many"`}, nil, badGLB, `"nodes" is not a list`},
		"a number for a node":      {changes{"nodes": `[5]`}, nil, badGLB, `"nodes" is not a list of objects`},
		"a short translation":      {changes{"nodes.0.translation": `[1,2]`}, nil, badGLB, "a list of 3 numbers"},
		"an empty rotation":        {changes{"nodes.0.rotation": `[0,0,0,0]`}, nil, badGLB, "rotation of node 0"},
		"a matrix with a view":     {changes{"nodes.0.matrix": `[1,0,0,1,0,1,0,0,0,0,1,0,0,0,0,1]`}, nil, badGLB, "not a transform"},

		"nothing in the scene":  {changes{"scenes.0.nodes": ""}, nil, noTriangles, "shows no triangles"},
		"a mesh not in a scene": {changes{"nodes": `[{},{"mesh":0}]`}, nil, noTriangles, "shows no triangles"},
		"no positions":          {changes{"meshes.0.primitives.0.attributes": `{}`}, nil, noTriangles, "shows no triangles"},
		"two corners":           {changes{"accessors.1.count": `2`}, nil, noTriangles, "shows no triangles"},
		"two scenes":            {changes{"scenes": `[{"nodes":[0]},{"nodes":[0]}]`}, nil, unsupportedGLB, "two scenes"},

		"mirrored":               {changes{"nodes.0.scale": `[-1,1,1]`}, nil, unsupportedGLB, "mirrored"},
		"mirrored by its parent": {changes{"nodes": `[{"children":[1],"scale":[1,-2,1]},{"mesh":0,"scale":[2,2,2]}]`}, nil, unsupportedGLB, "mirrored"},
		"a wrong index":          {nil, little([]float32{0, 0, 0, 1, 0, 0, 0, 1, 0}, []uint16{0, 1, 3, 0}), badGLB, "a vertex that it does not have"},
		"not a number":           {nil, little([]float32{0, 0, 0, 1, nan, 0, 0, 1, 0}, []uint16{0, 1, 2, 0}), badGLB, "no usable position"},
		"too far away":           {changes{"nodes.0.scale": `[1e30,1,1]`}, little([]float32{0, 0, 0, 1e30, 0, 0, 0, 1, 0}, []uint16{0, 1, 2, 0}), badGLB, "no usable position"},
		"a huge transform":       {changes{"nodes.0.scale": `[1e200,1,1]`}, nil, badGLB, "too large"},
	} {
		if c.bin == nil {
			c.bin = triangleData()
		}
		wantRefusal(t, name, pack(with(t, triangle, c.changes), c.bin), c.code, c.text)
	}

	good := pack(triangle, triangleData())
	for name, c := range map[string]struct {
		b    []byte
		text string
	}{
		"a text file":         {[]byte("# My model\n\nIt is a goblin."), "not a GLB file"},
		"empty":               {nil, "not a GLB file"},
		"bad JSON":            {pack(`{"nodes":`, nil), "JSON chunk: "},
		"two JSON values":     {pack(`{} {}`, nil), "more than one value"},
		"null":                {pack(`null`, nil), "is empty"},
		"a huge number":       {pack(strings.Replace(triangle, `{"mesh":0}`, `{"mesh":0,"scale":[1e999,1,1]}`, 1), triangleData()), "a list of 3 numbers"},
		"no binary part":      {pack(triangle, nil), "missing or cut off"},
		"a cut binary part":   {addChunk(good[:len(good):len(good)], "BIN", nil), "last chunk is cut off"},
		"a cut unknown chunk": {cutEnd(addChunk(bytes.Clone(good), "XTRA", []byte("1234"))), "last chunk is cut off"},
	} {
		wantRefusal(t, name, c.b, badGLB, c.text)
	}
}

// cutEnd removes the last byte of a file and corrects the length in its header.
func cutEnd(b []byte) []byte {
	b = b[:len(b)-1]
	binary.LittleEndian.PutUint32(b[8:], uint32(len(b)))
	return b
}

// Of two reasons, the first one in the order of the checks decides.
func TestParseMeshOrder(t *testing.T) {
	doc := with(t, triangle, map[string]string{
		"extensionsUsed": `["KHR_draco_mesh_compression"]`, "skins": `[{}]`, "animations": `[{}]`, "scenes": "",
	})
	wantRefusal(t, "everything", pack(doc, triangleData()), unsupportedGLB, "compressed")
	doc = with(t, doc, map[string]string{"extensionsUsed": ""})
	wantRefusal(t, "without Draco", pack(doc, triangleData()), alreadyRigged, "")
	doc = with(t, doc, map[string]string{"skins": "", "accessors.0.sparse": "{}"})
	wantRefusal(t, "without a skin", pack(doc, triangleData()), hasAnimation, "")
	doc = with(t, doc, map[string]string{"animations": ""})
	wantRefusal(t, "without an animation", pack(doc, triangleData()), unsupportedGLB, "sparse")
	doc = with(t, doc, map[string]string{"accessors.0.sparse": ""})
	wantRefusal(t, "without a sparse accessor", pack(doc, triangleData()), badGLB, "no scene")
}

// Files that are small, or that say little, and would take a lot of time or
// memory if they were not refused early.
func TestParseMeshHarmfulFiles(t *testing.T) {
	// Each node lists the next one twice, which makes 2^59 ways to the last.
	var nodes []string
	for i := range 59 {
		nodes = append(nodes, fmt.Sprintf(`{"children":[%d,%d]}`, i+1, i+1))
	}
	doubled := with(t, triangle, map[string]string{"nodes": "[" + strings.Join(nodes, ",") + `,{"mesh":0}]`})

	// A mesh of 200 KB that 10,000 nodes show.
	big := little(make([]float32, 3*9000))
	many := func(doc string) string {
		list := strings.Repeat(`{"mesh":0},`, 10000)
		roots, _ := json.Marshal(slices.Collect(func(yield func(int) bool) {
			for i := range 10000 {
				if !yield(i) {
					return
				}
			}
		}))
		return with(t, doc, map[string]string{"nodes": "[" + strings.TrimSuffix(list, ",") + "]", "scenes.0.nodes": string(roots)})
	}
	bigDoc := many(with(t, triangle, map[string]string{
		"meshes.0.primitives.0.indices": "", "accessors.0.count": "9000",
		"bufferViews.0.byteLength": "108000", "bufferViews.1.byteOffset": "0", "buffers.0.byteLength": "108000",
	}))
	// Few vertices with many triangles.
	corners := with(t, triangle, map[string]string{
		"accessors.1": `{"bufferView":1,"componentType":5121,"count":99999,"type":"SCALAR"}`,
		"bufferViews": `[{"buffer":0,"byteLength":36},{"buffer":0,"byteOffset":36,"byteLength":99999}]`, "buffers.0.byteLength": "100035",
	})
	// A mesh entry with a long text in it, which each node would get a copy of.
	wordy := strings.Replace(triangle, `"meshes":[{`, `"meshes":[{"extras":"`+strings.Repeat("x", 1<<20)+`",`, 1)
	wordy = with(t, wordy, map[string]string{"nodes": `[` + strings.TrimSuffix(strings.Repeat(`{"mesh":0},`, 20), ",") + `]`, "scenes.0.nodes": `[0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19]`})

	for name, c := range map[string]struct {
		b          []byte
		code, text string
	}{
		"doubled nodes":      {pack(doubled, triangleData()), badGLB, "a child more than once"},
		"a long JSON part":   {pack(`{"a":"`+strings.Repeat(" ", maxJSON)+`"}`, nil), badGLB, "at most"},
		"a deep JSON part":   {pack(strings.Repeat("[", 8<<20), nil), badGLB, "JSON chunk"},
		"a mesh shown often": {pack(bigDoc, big), tooManyVertices, "more than 4194304 vertices"},
		"many triangles":     {pack(many(corners), append(triangleData()[:36], make([]byte, 99999)...)), tooManyTriangles, "more than 8388608 triangles"},
		"many parts":         {pack(many(triangle), triangleData()), unsupportedGLB, "more than 4096 separate parts"},
		"many copies":        {pack(wordy, triangleData()), unsupportedGLB, "too many times"},
	} {
		start := time.Now()
		used := allocated(func() { wantRefusal(t, name, c.b, c.code, c.text) })
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s: refused after %v", name, d)
		}
		if limit := uint64(64<<20 + 4*len(c.b)); used > limit {
			t.Errorf("%s: %d bytes of memory for a file of %d", name, used, len(c.b))
		}
	}
}

// A chain of nodes that is as long as the JSON part allows.
func TestParseMeshDeepNodes(t *testing.T) {
	const depth = 200000
	var nodes strings.Builder
	for i := range depth {
		fmt.Fprintf(&nodes, `{"children":[%d],"translation":[0,0.001,0]},`, i+1)
	}
	m, err := ParseMesh(pack(strings.Replace(triangle, `"nodes":[{"mesh":0}]`, `"nodes":[`+nodes.String()+`{"mesh":0}]`, 1), triangleData()))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.positions[0][1]; math.Abs(float64(got)-depth*0.001) > 1e-3 {
		t.Errorf("the first vertex is at height %v, want %v", got, depth*0.001)
	}
}

// parts is a file with everything that makes the texture step difficult: two
// nodes that share a mesh, a parent with a scale and a turn, a matrix, a
// primitive without indices, interleaved vertices, 8-bit and 32-bit indices, a
// node and a mesh that the scene does not show, a morph target without data,
// and things that this package does not know.
const parts = `{"asset":{"version":"2.0","extras":{"seed":42,"exact":0.500788331,"one":1.0}},
"extensionsUsed":["KHR_texture_transform","ACME_sparkle"],"extensions":{"ACME_sparkle":{"power":1e3,"text":"<b> & \u00e9"}},
"scene":1,"scenes":[{"name":"empty"},{"name":"main","nodes":[0,2,3,5]}],
"nodes":[{"name":"group","children":[1],"scale":[2,2,2],"translation":[1,0,0],"rotation":[0,0.7071067811865476,0,0.7071067811865476]},
 {"name":"small","mesh":0,"translation":[0,1,0],"weights":[0.5]},
 {"name":"plain","mesh":0,"extras":{"keep":true}},
 {"name":"lever","mesh":1,"matrix":[1,0,0,0,0,0,1,0,0,-1,0,0,5,6,7,1],"children":[4]},
 {"name":"lamp"},{"name":"camera"},{"name":"hidden","mesh":0}],
"meshes":[{"name":"shared","weights":[0],"primitives":[
  {"attributes":{"POSITION":0,"NORMAL":1},"indices":2,"material":0,"targets":[{"POSITION":5}]},
  {"attributes":{"POSITION":3},"material":0}]},
 {"name":"single","primitives":[{"attributes":{"POSITION":3},"indices":4,"extensions":{"ACME_sparkle":{}}},{"attributes":{}}]}],
"materials":[{"name":"skin","pbrMetallicRoughness":{"baseColorTexture":{"index":0}}}],
"textures":[{"source":0}],"images":[{"bufferView":3,"mimeType":"image/png"}],
"accessors":[{"bufferView":0,"componentType":5126,"count":4,"type":"VEC3","min":[0,0,0],"max":[1,2,3]},
 {"bufferView":0,"byteOffset":12,"componentType":5126,"count":4,"type":"VEC3"},
 {"bufferView":1,"componentType":5121,"count":7,"type":"SCALAR"},
 {"bufferView":2,"componentType":5126,"count":3,"type":"VEC3"},
 {"bufferView":2,"byteOffset":36,"componentType":5125,"count":3,"type":"SCALAR"},
 {"componentType":5126,"count":4,"type":"VEC3"}],
"bufferViews":[{"buffer":0,"byteLength":96,"byteStride":24},{"buffer":0,"byteOffset":96,"byteLength":7},
 {"buffer":0,"byteOffset":104,"byteLength":48},{"buffer":0,"byteOffset":152,"byteLength":5}],
"buffers":[{"byteLength":157}]}`

func partsFile() []byte {
	up := []float32{0, 1, 0}
	bin := little(
		[]float32{0, 0, 0}, up, []float32{1, 0, 0}, up, []float32{1, 2, 3}, up, []float32{0, 2, 0}, up,
		[]uint8{0, 1, 2, 0, 2, 3, 99, 0}, // the seventh is no whole triangle
		[]float32{0, 0, 0, 0, 0, 1, 0, 1, 0}, []uint32{2, 1, 0},
		[]byte("image\x00\x00\x00"))
	return addChunk(pack(parts, bin), "XTRA", []byte("keep"))
}

func TestParseMesh(t *testing.T) {
	m, err := ParseMesh(partsFile())
	if err != nil {
		t.Fatal(err)
	}
	want := [][3]float32{
		// "small": one up, turned by 90 degrees, so that x becomes -z and z
		// becomes x, twice the size, and then one to the side.
		{1, 2, 0}, {1, 2, -2}, {7, 6, -2}, {1, 6, 0},
		{1, 2, 0}, {3, 2, 0}, {1, 4, 0},
		// "plain": as it is.
		{0, 0, 0}, {1, 0, 0}, {1, 2, 3}, {0, 2, 0},
		{0, 0, 0}, {0, 0, 1}, {0, 1, 0},
		// "lever": y becomes z and z becomes -y.
		{5, 6, 7}, {5, 5, 7}, {5, 6, 8},
	}
	near := func(a, b [3]float32) bool {
		for k := range a {
			if math.Abs(float64(a[k]-b[k])) > 1e-6 {
				return false
			}
		}
		return true
	}
	if !slices.EqualFunc(m.positions, want, near) {
		t.Errorf("positions\n%v, want\n%v", m.positions, want)
	}
	corners := []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 7, 8, 9, 7, 9, 10, 11, 12, 13, 16, 15, 14}
	if !slices.Equal(m.corners, corners) {
		t.Errorf("corners %v, want %v", m.corners, corners)
	}

	// The engine's file shows the same, and needs nothing that the file has not.
	b := m.EngineFile()
	again, err := ParseMesh(b)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again.positions, m.positions) || !slices.Equal(again.corners, m.corners) {
		t.Error("the engine's file has another mesh")
	}
	if info, err := Read(b); err != nil || info != (Info{Triangles: 7, Vertices: 17}) {
		t.Errorf("the engine's file: %+v, %v", info, err)
	}
	f, err := open(b, maxJSON)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.item("accessors", 0)
	if low, high := f.numbers(a, "min", 3), f.numbers(a, "max", 3); !reflect.DeepEqual(low, []float64{0, 0, -2}) || !reflect.DeepEqual(high, []float64{7, 6, 8}) {
		t.Errorf("min %v, max %v", low, high)
	}
}

// Images inside the file are accepted, in both ways that glTF has for them.
func TestParseMeshImages(t *testing.T) {
	for name, images := range map[string]string{
		"in a buffer view":          `[{"bufferView":0,"mimeType":"image/png"}]`,
		"as a data address":         `[{"uri":"data:image/png;base64,AAAA"}]`,
		"in capital letters":        `[{"uri":"DATA:image/png;base64,AAAA"}]`,
		"an address of null":        `[{"uri":null,"bufferView":0,"mimeType":"image/png"}]`,
		"several, and an empty one": `[{"bufferView":0,"mimeType":"image/png"},{"uri":"Data:image/webp;base64,AAAA"},{}]`,
	} {
		if _, err := ParseMesh(pack(with(t, triangle, map[string]string{"images": images}), triangleData())); err != nil {
			t.Errorf("an image %s: %v", name, err)
		}
	}
}

// A file without indices, a default scene and a component of its own.
func TestParseMeshDefaults(t *testing.T) {
	doc := with(t, triangle, map[string]string{"scene": "", "meshes.0.primitives.0.indices": "", "extensionsRequired": `["EXT_texture_webp","KHR_materials_unlit"]`})
	m, err := ParseMesh(pack(doc, triangleData()))
	if err != nil || !slices.Equal(m.corners, []uint32{0, 1, 2}) {
		t.Errorf("%v, %v", m, err)
	}
}
