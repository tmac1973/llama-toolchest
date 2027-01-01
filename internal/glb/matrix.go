package glb

import "math"

// vector is a point or a direction. +Y is up and +Z is the front, as in glTF.
type vector = [3]float64

func minus(a, b vector) vector { return vector{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

func cross(a, b vector) vector {
	return vector{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// sideways is the length of v seen from above.
func sideways(v vector) float64 { return math.Hypot(v[0], v[2]) }

// matrix is a transform, column after column as in glTF. Its last row is
// always 0, 0, 0, 1.
type matrix [16]float64

var identity = matrix{0: 1, 5: 1, 10: 1, 15: 1}

// times is the transform that does b first and then a.
func (a matrix) times(b matrix) matrix {
	var out matrix
	for column := range 4 {
		for row := range 3 {
			for k := range 4 {
				out[4*column+row] += a[4*k+row] * b[4*column+k]
			}
		}
	}
	out[15] = 1
	return out
}

func (a matrix) apply(v vector) vector {
	var out vector
	for row := range 3 {
		out[row] = a[row]*v[0] + a[4+row]*v[1] + a[8+row]*v[2] + a[12+row]
	}
	return out
}

// mirrors tells whether the transform turns a left hand into a right hand.
func (a matrix) mirrors() bool {
	x, y, z := vector(a[0:3]), vector(a[4:7]), vector(a[8:11])
	n := cross(x, y)
	return n[0]*z[0]+n[1]*z[1]+n[2]*z[2] < 0
}

// finite tells whether all numbers fit into the 32-bit numbers of a GLB file.
func finite(numbers ...float64) bool {
	for _, x := range numbers {
		if !(math.Abs(x) <= math.MaxFloat32) { // also true for NaN
			return false
		}
	}
	return true
}
