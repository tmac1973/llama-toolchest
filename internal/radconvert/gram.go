package radconvert

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Radiance plugins save calibration data in one of two formats. rad-convert
// reads only the first one:
//
//   - gram.r<rank>.<weight>.bin (RADGRAM2): the whole matrix.
//   - <input>.safetensors with a "hessian_upper" tensor: the upper triangle of
//     the matrix, and the names of the weights that share it.
//
// Radiance has a script for the step between them (scripts/calib_st2gram.py),
// but its image does not. finishCalibrationDir does that step here.
const (
	gramMagic      = "RADGRAM2"
	gramHeaderSize = 32
	// maxGramWidth is far above any layer of a model, and keeps a broken file
	// from asking for all memory.
	maxGramWidth = 1 << 17
	// maxTensorHeader is the limit that the safetensors format sets.
	maxTensorHeader = 100 << 20
)

// hfLayerWeight matches the name that a weight has in a Hugging Face
// checkpoint: the layer, and the name in the layer.
var hfLayerWeight = regexp.MustCompile(`(?:^|\.)layers\.(\d+)\.(.+)$`)

// radianceWeightNames are the names that Radiance's recipes use for the
// weights of a Hugging Face checkpoint. Some models have q, k and v, or q and
// the gate, in one weight. Those get the same data, because all read the same
// input.
var radianceWeightNames = map[string][]string{
	"self_attn.q_proj":        {"attn_q", "attn_qg", "attn_qkv"},
	"self_attn.k_proj":        {"attn_k"},
	"self_attn.v_proj":        {"attn_v"},
	"self_attn.o_proj":        {"attn_output"},
	"self_attn.gate_proj":     {"attn_gate"},
	"linear_attn.in_proj_qkv": {"ssm_inz"},
	"linear_attn.out_proj":    {"ssm_out"},
	"mlp.gate_proj":           {"ffn_gate_up", "ffn_gate"},
	"mlp.up_proj":             {"ffn_up"},
	"mlp.down_proj":           {"ffn_down"},
}

// gramNames returns the names under which rad-convert looks for the data of a
// weight.
func gramNames(weight string) []string {
	if weight == "lm_head" {
		return []string{"output"}
	}
	if m := hfLayerWeight.FindStringSubmatch(weight); m != nil {
		if names := radianceWeightNames[m[2]]; len(names) > 0 {
			out := make([]string, len(names))
			for i, n := range names {
				out[i] = "blk." + m[1] + "." + n
			}
			return out
		}
	}
	return []string{weight}
}

// finishCalibrationDir gives the calibration data in dir the format that
// rad-convert reads, and returns for how many weights there is data. A file
// that is done already stays as it is, so an interrupted call can run again.
func finishCalibrationDir(ctx context.Context, dir string) (weights int, err error) {
	inputs, err := filepath.Glob(filepath.Join(escapeGlob(dir), "*.safetensors"))
	if err != nil {
		return 0, err
	}
	for _, path := range inputs {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := convertGram(path, dir); err != nil {
			return 0, fmt.Errorf("prepare the calibration file %s: %w", filepath.Base(path), err)
		}
		if err := os.Remove(path); err != nil {
			return 0, err
		}
	}
	return countGrams(dir)
}

// countGrams returns for how many weights dir has data that rad-convert can
// read. The ranks of one weight count once.
func countGrams(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), "gram.r")
		if !ok {
			continue
		}
		if name, ok := strings.CutSuffix(rest, ".bin"); ok {
			if _, weight, ok := strings.Cut(name, "."); ok {
				seen[weight] = true
			}
		}
	}
	return len(seen), nil
}

func escapeGlob(path string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(path)
}

// hessianFile is the header of a <input>.safetensors calibration file.
type hessianFile struct {
	width   int
	rows    uint64
	domain  uint32
	weights []string
	// start is where the numbers begin in the file.
	start int64
}

func readHessianHeader(f io.Reader, size int64) (hessianFile, error) {
	var n uint64
	if err := binary.Read(f, binary.LittleEndian, &n); err != nil {
		return hessianFile{}, fmt.Errorf("read the header size: %w", err)
	}
	if n == 0 || n > maxTensorHeader || int64(n)+8 > size {
		return hessianFile{}, fmt.Errorf("the header size %d is not possible", n)
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(f, raw); err != nil {
		return hessianFile{}, fmt.Errorf("read the header: %w", err)
	}
	var hdr struct {
		Meta struct {
			K       string `json:"k"`
			Rows    string `json:"rows"`
			Linears string `json:"linears"`
			Domain  string `json:"domain"`
		} `json:"__metadata__"`
		Hessian *struct {
			DType   string   `json:"dtype"`
			Offsets [2]int64 `json:"data_offsets"`
		} `json:"hessian_upper"`
	}
	if err := json.Unmarshal(raw, &hdr); err != nil {
		return hessianFile{}, fmt.Errorf("parse the header: %w", err)
	}
	if hdr.Hessian == nil || hdr.Hessian.DType != "F32" {
		return hessianFile{}, errors.New("no hessian_upper tensor of type F32")
	}
	out := hessianFile{start: 8 + int64(n) + hdr.Hessian.Offsets[0]}
	var err error
	if out.width, err = strconv.Atoi(hdr.Meta.K); err != nil || out.width <= 0 || out.width > maxGramWidth {
		return hessianFile{}, fmt.Errorf("the width %q is not possible", hdr.Meta.K)
	}
	if out.rows, err = strconv.ParseUint(hdr.Meta.Rows, 10, 64); err != nil {
		return hessianFile{}, fmt.Errorf("the number of rows %q is not a number", hdr.Meta.Rows)
	}
	if hdr.Meta.Domain != "" {
		d, err := strconv.ParseUint(hdr.Meta.Domain, 10, 32)
		if err != nil {
			return hessianFile{}, fmt.Errorf("the domain %q is not a number", hdr.Meta.Domain)
		}
		out.domain = uint32(d)
	}
	for w := range strings.SplitSeq(hdr.Meta.Linears, ",") {
		if w = strings.TrimSpace(w); w != "" {
			out.weights = append(out.weights, w)
		}
	}
	if len(out.weights) == 0 {
		return hessianFile{}, errors.New("it names no weight")
	}
	want := triangleSize(out.width) * 4
	if got := hdr.Hessian.Offsets[1] - hdr.Hessian.Offsets[0]; got != want || out.start+want > size {
		return hessianFile{}, fmt.Errorf("it has %d bytes of data, want %d", min(got, size-out.start), want)
	}
	return out, nil
}

// triangleSize is the number of values in the upper triangle of a k x k matrix.
func triangleSize(k int) int64 { return int64(k) * int64(k+1) / 2 }

// convertGram writes the data of one <input>.safetensors file as a RADGRAM2
// file per weight. The files of one input are links to the same data.
func convertGram(path, dir string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	h, err := readHessianHeader(f, info.Size())
	if err != nil {
		return err
	}
	tri := make([]byte, triangleSize(h.width)*4)
	if _, err := f.ReadAt(tri, h.start); err != nil {
		return fmt.Errorf("read the data: %w", err)
	}

	var names []string
	for _, w := range h.weights {
		for _, n := range gramNames(w) {
			// The name comes from the file, and becomes a file name.
			if strings.ContainsAny(n, `/\`) {
				return fmt.Errorf("the weight name %q is not possible", n)
			}
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	first := gramPath(dir, names[0])
	if err := writeGram(first, h, tri); err != nil {
		return err
	}
	for _, n := range names[1:] {
		if err := linkFile(first, gramPath(dir, n)); err != nil {
			return err
		}
	}
	return nil
}

func gramPath(dir, weight string) string {
	return filepath.Join(dir, "gram.r0."+weight+".bin")
}

// writeGram writes the whole matrix of the upper triangle tri, whose values
// are little-endian F32, row after row.
func writeGram(path string, h hessianFile, tri []byte) (err error) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	w := bufio.NewWriterSize(f, 1<<20)
	head := make([]byte, 0, gramHeaderSize)
	head = append(head, gramMagic...)
	head = binary.LittleEndian.AppendUint32(head, uint32(h.width))
	head = binary.LittleEndian.AppendUint32(head, 0) // rank
	head = binary.LittleEndian.AppendUint64(head, h.rows)
	head = binary.LittleEndian.AppendUint32(head, h.domain)
	head = binary.LittleEndian.AppendUint32(head, 0)
	if _, err = w.Write(head); err != nil {
		return err
	}
	k := h.width
	// rowStart[i] is where row i starts in tri: at its value on the diagonal.
	rowStart := make([]int64, k)
	for i := range rowStart {
		rowStart[i] = int64(i)*int64(k) - int64(i)*int64(i-1)/2
	}
	// The part of a row left of the diagonal is a column of the triangle.
	// Several rows at a time read each cache line of it once.
	const block = 64
	left := make([]byte, block*k*4)
	for lo := 0; lo < k; lo += block {
		hi := min(lo+block, k)
		for j := range hi {
			from := max(lo, j+1)
			src := (rowStart[j] + int64(from-j)) * 4
			for i := from; i < hi; i++ {
				copy(left[((i-lo)*k+j)*4:][:4], tri[src:src+4])
				src += 4
			}
		}
		for i := lo; i < hi; i++ {
			row := left[(i-lo)*k*4:]
			if _, err = w.Write(row[:i*4]); err != nil {
				return err
			}
			if _, err = w.Write(tri[rowStart[i]*4 : (rowStart[i]+int64(k-i))*4]); err != nil {
				return err
			}
		}
	}
	if err = w.Flush(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// linkFile gives the data of a file a second name in the same folder. A file
// system without hard links gets a relative symbolic link.
func linkFile(file, name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Link(file, name); err == nil {
		return nil
	}
	return os.Symlink(filepath.Base(file), name)
}
