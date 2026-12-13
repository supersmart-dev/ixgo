package ixgo_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/goplus/ixgo"
)

// eachFusion runs f with fused steps on and off.
func eachFusion(t *testing.T, f func(t *testing.T)) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("fuse=%v", on), func(t *testing.T) {
			defer ixgo.SetFuseSteps(ixgo.SetFuseSteps(on))
			f(t)
		})
	}
}

// fuseProgram has compares ending a block, of each kind a fused step
// takes, at their edges: each operator, a constant on either side,
// unsigned and signed limits, NaN and -0.0, strings; a compare also
// stored, so not fused; named types, which aren't; and phis on edges
// that a fused step enters, swapping values.
const fuseProgram = `package main

import (
	"fmt"
	"math"
	"strings"
)

type myInt int

func ints[T int | int8 | int16 | int32 | int64 | uint | uint8 | uint16 | uint32 | uint64 | uintptr | myInt](vals []T) string {
	var b strings.Builder
	for _, x := range vals {
		for _, y := range vals {
			n := 0
			if x < y {
				n |= 1
			}
			if x <= y {
				n |= 2
			}
			if x > y {
				n |= 4
			}
			if x >= y {
				n |= 8
			}
			if x == y {
				n |= 16
			}
			if x != y {
				n |= 32
			}
			if x < 3 {
				n |= 64
			}
			if 3 < x {
				n |= 128
			}
			if 0 >= x {
				n |= 256
			}
			if x != 0 {
				n |= 512
			}
			b.WriteString(fmt.Sprint(n, " "))
		}
	}
	return b.String()
}

func floats[T float32 | float64](vals []T) string {
	var b strings.Builder
	for _, x := range vals {
		for _, y := range vals {
			n := 0
			if x < y {
				n |= 1
			}
			if x <= y {
				n |= 2
			}
			if x > y {
				n |= 4
			}
			if x >= y {
				n |= 8
			}
			if x == y {
				n |= 16
			}
			if x != y {
				n |= 32
			}
			if x < 0.5 {
				n |= 64
			}
			if 0 == x {
				n |= 128
			}
			b.WriteString(fmt.Sprint(n, " "))
		}
	}
	return b.String()
}

func strs(vals []string) string {
	n := 0
	for i, x := range vals {
		for j, y := range vals {
			if x < y {
				n += i
			}
			if x >= y {
				n -= j
			}
			if x == "b" {
				n *= 3
			}
			if "" != x {
				n++
			}
		}
	}
	return fmt.Sprint(n)
}

func stored() string {
	var flags []bool
	n := 0
	for i := 0; i < 10; i++ {
		c := i < 5
		if c {
			n++
		}
		flags = append(flags, c)
	}
	return fmt.Sprint(n, flags)
}

func loops() string {
	a, b := 0, 1
	for b < 1_000_000 {
		a, b = b, a+b
	}
	x, y, z := 1, 2, 3
	for i := uint(0); i != 9; i++ {
		x, y, z = z, x, y
	}
	sum := 0
	for i := range 1000 {
		sum += i
		if i%100 == 0 {
			sum -= i / 2
		}
	}
	var s string
	for k := 10; k > 0; k -= 3 {
		s += fmt.Sprint(k)
	}
	return fmt.Sprint(a, b, x, y, z, sum, s)
}

func Run() string {
	nan := math.NaN()
	negz := math.Copysign(0, -1)
	return strings.Join([]string{
		ints([]int{math.MinInt, -1, 0, 3, math.MaxInt}),
		ints([]int8{math.MinInt8, -1, 0, 3, math.MaxInt8}),
		ints([]int16{math.MinInt16, 0, 3, math.MaxInt16}),
		ints([]int32{math.MinInt32, 0, 3, math.MaxInt32}),
		ints([]int64{math.MinInt64, -3, 0, 3, math.MaxInt64}),
		ints([]uint{0, 3, 1 << 63, math.MaxUint}),
		ints([]uint8{0, 3, 128, 255}),
		ints([]uint16{0, 3, 1 << 15, math.MaxUint16}),
		ints([]uint32{0, 3, 1 << 31, math.MaxUint32}),
		ints([]uint64{0, 3, 1 << 63, math.MaxUint64}),
		ints([]uintptr{0, 3, 1 << 40}),
		ints([]myInt{-3, 0, 3, 4}),
		floats([]float64{math.Inf(-1), -1, negz, 0, 0.5, 3, math.Inf(1), nan}),
		floats([]float32{float32(math.Inf(-1)), -1, float32(negz), 0, 0.5, float32(nan)}),
		strs([]string{"", "a", "b", "ab", "ba", "\xff"}),
		stored(),
		loops(),
	}, "\n")
}
`

// Programs with fused compares and branches compute what compiled Go
// computes, with fusion on and off.
func TestFusedSteps(t *testing.T) {
	want := compiled(t, fuseProgram+"\nfunc main() { print(Run()) }\n")
	eachFusion(t, func(t *testing.T) {
		interp, err := ixgo.NewContext(0).LoadInterp("main.go", fuseProgram)
		if err != nil {
			t.Fatal(err)
		}
		v, err := interp.RunFunc("Run")
		if err != nil {
			t.Fatal(err)
		}
		if got := v.(string); got != want {
			t.Errorf("interpreted:\n%s\ncompiled:\n%s", got, want)
		}
	})
}

// A runtime error in a loop of fused steps names its own line.
func TestFusedStepsErrorLine(t *testing.T) {
	for name, src := range map[string]string{
		"divide": `func Run(d int) int {
	n := 0
	for i := 0; i < 10; i++ {
		if i > 3 {
			n += 100 / (d - i)
		}
	}
	return n
}`,
		"index": `func Run(d int) int {
	s, n := []int{1, 2, 3}, 0
	for i := 0; i != 10; i++ {
		if i >= d {
			n += s[i]
		}
	}
	return n
}`,
	} {
		t.Run(name, func(t *testing.T) {
			eachFusion(t, func(t *testing.T) {
				ctx := ixgo.NewContext(0)
				ctx.RunContext = context.Background()
				_, err := ctx.RunFile("main.go", "package main\n\n"+src+"\n\nfunc main() { Run(5) }\n", nil)
				var stack []byte
				var p ixgo.PanicError
				var f ixgo.FatalError
				switch {
				case errors.As(err, &p):
					stack = p.Stack()
				case errors.As(err, &f):
					stack = f.Stack()
				default:
					t.Fatalf("got %v, want a runtime error", err)
				}
				if !strings.Contains(string(stack), "\tmain.go:7 ") {
					t.Errorf("%v: stack names no main.go:7:\n%s", err, stack)
				}
			})
		})
	}
}
