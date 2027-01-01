package glb

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
)

const (
	binChunk = 0x004E4942 // "BIN\0"

	// maxJSON is the longest JSON part that is read from a file of another
	// program. JSON that is mostly empty objects takes about 50 times its size
	// in memory once it is read.
	maxJSON = 16 << 20
)

// The component types and the buffer view target of glTF that this package
// uses.
const (
	typeByte   = 5121 // unsigned, as the next two
	typeShort  = 5123
	typeInt    = 5125
	typeFloat  = 5126
	targetData = 34962 // vertex data
)

// Numbers that are no index and no size. A missing number and a negative one
// are not the same: a file may leave out a node's mesh, but may not ask for
// mesh -1.
const (
	none   = -1
	broken = -2
)

// object is a JSON object as it was read. Its numbers are json.Number, so
// that they are written again as they were.
type object = map[string]any

// container is a GLB file, split into its parts. The JSON part is changed in
// place, so what this package does not know stays in it. The binary part only
// grows at its end.
type container struct {
	doc   object
	bin   []byte   // the binary part; these are the bytes of the file, not a copy
	added [][]byte // what add puts behind it
	size  int      // the length of both
	extra []byte   // the chunks behind the binary part, kept as they are

	// err is the first value with a wrong type that the methods below met.
	// They then return an empty value, and the caller looks here once.
	err error
}

// jsonPart checks the headers of a GLB file and returns the JSON chunk and
// what is behind it.
func jsonPart(b []byte) (text, rest []byte, err error) {
	if len(b) < headerSize || string(b[:4]) != "glTF" {
		return nil, nil, errors.New("not a GLB file")
	}
	if v := binary.LittleEndian.Uint32(b[4:]); v != 2 {
		return nil, nil, fmt.Errorf("GLB version %d; only 2 is known", v)
	}
	if n := binary.LittleEndian.Uint32(b[8:]); uint64(n) != uint64(len(b)) {
		return nil, nil, fmt.Errorf("the GLB file is %d bytes, but its header says %d", len(b), n)
	}
	rest = b[headerSize:]
	if len(rest) < chunkHeaderSize || binary.LittleEndian.Uint32(rest[4:]) != jsonChunk {
		return nil, nil, errors.New("the GLB file does not start with a JSON chunk")
	}
	size := binary.LittleEndian.Uint32(rest)
	rest = rest[chunkHeaderSize:]
	if uint64(size) > uint64(len(rest)) {
		return nil, nil, errors.New("the GLB file's JSON chunk is cut off")
	}
	return rest[:size], rest[size:], nil
}

// chunk takes the first chunk from b.
func chunk(b []byte) (kind uint32, data, rest []byte, err error) {
	if len(b) >= chunkHeaderSize {
		size := uint64(binary.LittleEndian.Uint32(b))
		kind = binary.LittleEndian.Uint32(b[4:])
		if b = b[chunkHeaderSize:]; size <= uint64(len(b)) {
			return kind, b[:size], b[size:], nil
		}
	}
	return 0, nil, nil, errors.New("the GLB file's last chunk is cut off")
}

// open splits a GLB file. A JSON part longer than limit bytes is refused
// before it is read; with the limit 0, every length is read.
func open(b []byte, limit int) (*container, error) {
	text, rest, err := jsonPart(b)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(text) > limit {
		return nil, fmt.Errorf("the GLB file's JSON chunk is %d bytes; at most %d are read", len(text), limit)
	}
	f := &container{}
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&f.doc); err != nil {
		return nil, fmt.Errorf("the GLB file's JSON chunk: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the GLB file's JSON chunk has more than one value")
	}
	if f.doc == nil {
		return nil, errors.New("the GLB file's JSON chunk is empty")
	}
	if len(rest) > 0 {
		kind, data, after, err := chunk(rest)
		if err != nil {
			return nil, err
		}
		if kind == binChunk {
			f.bin, rest = data, after
		}
	}
	f.extra = rest
	for len(rest) > 0 {
		if _, _, rest, err = chunk(rest); err != nil {
			return nil, err
		}
	}
	f.size = padded(len(f.bin))
	return f, nil
}

// padded is the next multiple of 4, where the next part of a file can start.
func padded(n int) int { return (n + 3) &^ 3 }

// encode writes a value as JSON, with its characters as they are.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// bytes writes the file.
func (f *container) bytes() ([]byte, error) {
	if len(f.added) > 0 {
		buffer, err := f.item("buffers", 0)
		if err != nil {
			return nil, err
		}
		buffer["byteLength"] = f.size
	}
	text, err := encode(f.doc)
	if err != nil {
		return nil, err
	}
	total := headerSize + chunkHeaderSize + padded(len(text)) + len(f.extra)
	if f.size > 0 {
		total += chunkHeaderSize + f.size
	}
	if total > math.MaxUint32 {
		return nil, errors.New("the GLB file would be larger than 4 GiB")
	}
	u32 := binary.LittleEndian.AppendUint32
	out := append(make([]byte, 0, total), "glTF"...)
	out = u32(u32(out, 2), uint32(total))
	out = u32(u32(out, uint32(padded(len(text)))), jsonChunk)
	out = append(out, text...)
	for len(out)%4 != 0 {
		out = append(out, ' ')
	}
	if f.size > 0 {
		out = u32(u32(out, uint32(f.size)), binChunk)
		for _, part := range append([][]byte{f.bin}, f.added...) {
			out = append(out, part...)
			out = append(out, make([]byte, padded(len(part))-len(part))...)
		}
	}
	return append(out, f.extra...), nil
}

// add puts data behind the binary part, and the buffer view for it behind the
// other ones. It returns the index of the view.
func (f *container) add(data []byte, view object) int {
	view["buffer"], view["byteOffset"], view["byteLength"] = 0, f.size, len(data)
	f.added = append(f.added, data)
	f.size += padded(len(data))
	return f.append("bufferViews", view)
}

// append puts an entry at the end of one of the lists at the top of the JSON
// part, and returns its index.
func (f *container) append(key string, entry object) int {
	list, _ := f.doc[key].([]any)
	f.doc[key] = append(list, entry)
	return len(list)
}

// item is one entry of a list at the top of the JSON part.
func (f *container) item(key string, i int) (object, error) {
	list, _ := f.doc[key].([]any)
	if i < 0 || i >= len(list) {
		return nil, fmt.Errorf("the GLB file uses an entry of %q that it does not have", key)
	}
	o, ok := list[i].(object)
	if !ok {
		return nil, fmt.Errorf("the GLB file's %q has an entry that is not an object", key)
	}
	return o, nil
}

func (f *container) wrong(key, want string) {
	if f.err == nil {
		f.err = fmt.Errorf("the GLB file's %q is not %s", key, want)
	}
}

// list, object, objects, integer, integers, numbers and texts read a value of
// a JSON object. A value that is missing or null is empty.

func (f *container) list(o object, key string) []any {
	list, ok := o[key].([]any)
	if !ok && o[key] != nil {
		f.wrong(key, "a list")
	}
	return list
}

func (f *container) object(o object, key string) object {
	v, ok := o[key].(object)
	if !ok && o[key] != nil {
		f.wrong(key, "an object")
	}
	return v
}

func (f *container) objects(o object, key string) []object {
	list := f.list(o, key)
	out := make([]object, len(list))
	for i, v := range list {
		var ok bool
		if out[i], ok = v.(object); !ok {
			f.wrong(key, "a list of objects")
			return nil
		}
	}
	return out
}

func (f *container) integer(o object, key string, missing int) int {
	if o[key] == nil {
		return missing
	}
	return f.whole(key, o[key])
}

func (f *container) integers(o object, key string) []int {
	list := f.list(o, key)
	out := make([]int, len(list))
	for i, v := range list {
		out[i] = f.whole(key, v)
	}
	return out
}

// whole reads an index or a size. No file has a use for one above 32 bits, and
// with this limit no sum or product of them overflows.
func (f *container) whole(key string, v any) int {
	if n, ok := v.(json.Number); ok {
		if x, err := n.Float64(); err == nil && x == math.Trunc(x) && x <= math.MaxUint32 {
			if x < 0 {
				return broken
			}
			return int(x)
		}
	}
	f.wrong(key, "a whole number in the usual range")
	return broken
}

func (f *container) numbers(o object, key string, count int) []float64 {
	if o[key] == nil {
		return nil
	}
	list := f.list(o, key)
	if len(list) != count {
		f.wrong(key, fmt.Sprintf("a list of %d numbers", count))
		return nil
	}
	out := make([]float64, count)
	for i, v := range list {
		n, _ := v.(json.Number)
		x, err := n.Float64()
		if err != nil {
			f.wrong(key, fmt.Sprintf("a list of %d numbers", count))
			return nil
		}
		out[i] = x
	}
	return out
}

func (f *container) texts(o object, key string) []string {
	list := f.list(o, key)
	out := make([]string, len(list))
	for i, v := range list {
		var ok bool
		if out[i], ok = v.(string); !ok {
			f.wrong(key, "a list of texts")
			return nil
		}
	}
	return out
}

// accessor is an entry of the list "accessors". Its data is not checked.
type accessor struct {
	view, offset, count, component int
	kind                           string
	sparse                         bool
}

func (f *container) accessor(i int) (accessor, error) {
	o, err := f.item("accessors", i)
	if err != nil {
		return accessor{}, err
	}
	kind, _ := o["type"].(string)
	return accessor{
		view:      f.integer(o, "bufferView", none),
		offset:    f.integer(o, "byteOffset", 0),
		count:     f.integer(o, "count", broken),
		component: f.integer(o, "componentType", broken),
		kind:      kind,
		sparse:    o["sparse"] != nil,
	}, f.err
}

// values are the values of an accessor, each of them size bytes long.
type values struct {
	b                   []byte
	count, size, stride int
}

func (v values) at(i int) []byte { return v.b[i*v.stride:][:v.size] }

var (
	componentSize = map[int]int{typeByte: 1, typeShort: 2, typeInt: 4, typeFloat: 4}
	componentsOf  = map[string]int{"SCALAR": 1, "VEC3": 3, "VEC4": 4, "MAT4": 16}
)

// values finds the values of accessor i in the binary part. It fails when they
// are not all there, or when they are not of the given kind and one of the
// given component types.
func (f *container) values(i int, kind string, components ...int) (values, error) {
	a, err := f.accessor(i)
	if err != nil {
		return values{}, err
	}
	fits := false
	for _, c := range components {
		fits = fits || a.component == c
	}
	if !fits || a.kind != kind || a.sparse {
		return values{}, fmt.Errorf("the GLB file's accessor %d has the wrong type", i)
	}
	if a.view == none {
		return values{}, fmt.Errorf("the GLB file's accessor %d has no data", i)
	}
	view, err := f.item("bufferViews", a.view)
	if err != nil {
		return values{}, err
	}
	buffer, err := f.item("buffers", f.integer(view, "buffer", broken))
	if err != nil {
		return values{}, err
	}
	v := values{count: a.count, size: componentSize[a.component] * componentsOf[kind]}
	v.stride = f.integer(view, "byteStride", v.size)
	start, length := f.integer(view, "byteOffset", 0), f.integer(view, "byteLength", broken)
	whole := f.integer(buffer, "byteLength", broken)
	if f.err != nil {
		return values{}, f.err
	}
	switch {
	case f.integer(view, "buffer", broken) != 0 || whole > len(f.bin):
		return values{}, errors.New("the GLB file's binary chunk is missing or cut off")
	case start < 0 || length < 0 || start+length > whole:
		return values{}, fmt.Errorf("the GLB file's buffer view %d is longer than its data", a.view)
	case v.stride < v.size || v.stride > 252: // the largest stride that glTF allows
		return values{}, fmt.Errorf("the GLB file's buffer view %d has the stride %d", a.view, v.stride)
	case a.count < 1:
		return values{}, fmt.Errorf("the GLB file's accessor %d is empty", i)
	case a.offset < 0 || a.offset+v.stride*(a.count-1)+v.size > length:
		return values{}, fmt.Errorf("the GLB file's accessor %d is longer than its data", i)
	}
	v.b = f.bin[start+a.offset : start+length]
	return v, nil
}
