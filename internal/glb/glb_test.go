package glb

import (
	"encoding/binary"
	"strings"
	"testing"
)

// file is a GLB file with the given JSON chunk and a small binary chunk.
func file(doc string) []byte {
	for len(doc)%4 != 0 {
		doc += " "
	}
	b := []byte("glTF")
	b = binary.LittleEndian.AppendUint32(b, 2)
	b = binary.LittleEndian.AppendUint32(b, uint32(12+8+len(doc)+8+4))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(doc)))
	b = append(append(b, "JSON"...), doc...)
	b = binary.LittleEndian.AppendUint32(b, 4)
	return append(b, "BIN\x00\x01\x02\x03\x04"...)
}

const accessors = `"accessors":[{"count":100},{"count":600},{"count":9}]`

func TestRead(t *testing.T) {
	for name, c := range map[string]struct {
		doc                 string
		triangles, vertices int
	}{
		"indexed":               {`{` + accessors + `,"meshes":[{"primitives":[{"mode":4,"attributes":{"POSITION":0},"indices":1}]}]}`, 200, 100},
		"no mode, no indices":   {`{` + accessors + `,"meshes":[{"primitives":[{"attributes":{"POSITION":2}}]}]}`, 3, 9},
		"a strip and a fan":     {`{` + accessors + `,"meshes":[{"primitives":[{"mode":5,"attributes":{"POSITION":2}}]},{"primitives":[{"mode":6,"attributes":{"POSITION":0}}]}]}`, 7 + 98, 109},
		"shared vertices":       {`{` + accessors + `,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1},{"attributes":{"POSITION":0},"indices":2}]}]}`, 203, 100},
		"lines and no position": {`{` + accessors + `,"meshes":[{"primitives":[{"mode":1,"attributes":{"POSITION":0}},{"attributes":{}}]}]}`, 0, 100},
		"no mesh":               {`{"asset":{"version":"2.0"}}`, 0, 0},
	} {
		got, err := Read(file(c.doc))
		if err != nil || got.Triangles != c.triangles || got.Vertices != c.vertices {
			t.Errorf("%s: %+v, %v, want %d triangles and %d vertices", name, got, err, c.triangles, c.vertices)
		}
	}
}

func TestReadRefuses(t *testing.T) {
	good := file(`{` + accessors + `}`)
	edit := func(at int, v uint32) []byte {
		b := append([]byte(nil), good...)
		binary.LittleEndian.PutUint32(b[at:], v)
		return b
	}
	for name, c := range map[string]struct {
		file []byte
		want string
	}{
		"empty":            {nil, "not a GLB file"},
		"another format":   {[]byte("\x89PNG\r\n\x1a\n0000"), "not a GLB file"},
		"version 1":        {edit(4, 1), "version 1"},
		"cut off":          {good[:len(good)-1], "but its header says"},
		"a wrong length":   {edit(8, 12), "but its header says 12"},
		"only a header":    {[]byte("glTF\x02\x00\x00\x00\x0c\x00\x00\x00"), "does not start with a JSON chunk"},
		"not a JSON chunk": {edit(16, 0x004E4942), "does not start with a JSON chunk"},
		"JSON chunk cut":   {edit(12, 1<<31), "JSON chunk is cut off"},
		"bad JSON":         {file(`{"accessors":`), "JSON chunk: "},
		"a missing part":   {file(`{"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}]}`), "no accessor 0"},
		"a negative index": {file(`{` + accessors + `,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":-1}]}]}`), "no accessor -1"},
	} {
		if _, err := Read(c.file); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
