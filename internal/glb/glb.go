// Package glb works with GLB files, the binary form of glTF 2.0. Read counts
// what is in a file. The rest of the package gives a model a skeleton: it reads
// the mesh (ParseMesh), writes the file for the rigging engine (EngineFile),
// takes the skeleton and the skin weights from its answer (ReadRig) and adds
// them to the file (WithRig).
package glb

import (
	"encoding/json"
	"fmt"
)

const (
	headerSize      = 12
	chunkHeaderSize = 8
	jsonChunk       = 0x4E4F534A // "JSON"
)

// Primitive modes that draw triangles. The others are points and lines.
const (
	modeTriangles     = 4
	modeTriangleStrip = 5
	modeTriangleFan   = 6
)

// Info is what a GLB file has in it.
type Info struct {
	Triangles, Vertices int
}

// document is the part of the JSON chunk that Read needs.
type document struct {
	Accessors []struct {
		Count int `json:"count"`
	} `json:"accessors"`
	Meshes []struct {
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    *int           `json:"indices"`
			Mode       *int           `json:"mode"`
		} `json:"primitives"`
	} `json:"meshes"`
}

// Read checks that b is a whole GLB file and counts the triangles and
// vertices of its meshes. A mesh counts once, however many nodes show it.
func Read(b []byte) (Info, error) {
	var info Info
	text, _, err := jsonPart(b)
	if err != nil {
		return info, err
	}
	var doc document
	if err := json.Unmarshal(text, &doc); err != nil {
		return info, fmt.Errorf("the GLB file's JSON chunk: %w", err)
	}
	count := func(accessor int) (int, error) {
		if accessor < 0 || accessor >= len(doc.Accessors) {
			return 0, fmt.Errorf("the GLB file has no accessor %d", accessor)
		}
		return doc.Accessors[accessor].Count, nil
	}
	counted := map[int]bool{} // primitives can share their vertices
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			position, ok := p.Attributes["POSITION"]
			if !ok {
				continue // nothing to draw
			}
			vertices, err := count(position)
			if err != nil {
				return info, err
			}
			if !counted[position] {
				counted[position] = true
				info.Vertices += vertices
			}
			corners := vertices
			if p.Indices != nil {
				if corners, err = count(*p.Indices); err != nil {
					return info, err
				}
			}
			mode := modeTriangles
			if p.Mode != nil {
				mode = *p.Mode
			}
			switch mode {
			case modeTriangles:
				info.Triangles += corners / 3
			case modeTriangleStrip, modeTriangleFan:
				info.Triangles += max(0, corners-2)
			}
		}
	}
	return info, nil
}
