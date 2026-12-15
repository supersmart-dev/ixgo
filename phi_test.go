package ixgo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/goplus/ixgo"
)

// phiProgram has loops whose heads merge values from several edges: a
// head reached from 2, 3, and many places (continue from several branches,
// labelled break and continue, goto, switch fallthrough, select), phis
// swapping values, and phis of strings, interfaces, structs, and floats.
// Run gives one line per case.
const phiProgram = `package main

import (
	"fmt"
	"strings"
)

func twoPreds() string {
	sum, i := 0, 0
	for i < 1000 {
		sum += i * i
		i++
	}
	return fmt.Sprint(sum, i)
}

func continues() string {
	a, b, c := 0, 0, 0
	for i := 0; i < 300; i++ {
		if i%2 == 0 {
			a += i
			continue
		}
		if i%3 == 0 {
			b += i
			continue
		}
		if i%5 == 0 {
			c -= i
			continue
		}
		c += i
	}
	return fmt.Sprint(a, b, c)
}

func labelled() string {
	n, last := 0, ""
outer:
	for i := 0; i < 20; i++ {
		for j := 0; j < 20; j++ {
			if j > i {
				continue outer
			}
			if i*j > 150 {
				break outer
			}
			if (i+j)%7 == 0 {
				last = fmt.Sprint(i, j)
				continue
			}
			n += i - j
		}
	}
	return fmt.Sprint(n, last)
}

func gotos() string {
	i, s := 0, ""
loop:
	if i < 10 {
		if i%3 == 0 {
			s += "x"
			i++
			goto loop
		}
		s += fmt.Sprint(i)
		i += 2
		goto loop
	}
	return s
}

func fallthroughs() string {
	acc := []int{}
	x, y := 1, 0
	for k := 0; k < 12; k++ {
		switch k % 4 {
		case 0:
			x *= 2
			fallthrough
		case 1:
			y += x
		case 2:
			x, y = y, x
			continue
		default:
			x--
		}
		acc = append(acc, x, y)
	}
	return fmt.Sprint(acc, x, y)
}

func selects() string {
	ch := make(chan int, 4)
	done := make(chan struct{})
	got, idle := 0, 0
	for round := 0; round < 40; round++ {
		if round == 30 {
			close(done)
		}
		if round%3 == 0 && round < 30 {
			ch <- round
		}
		select {
		case v := <-ch:
			got += v
		case <-done:
			idle += 100
		default:
			idle++
		}
	}
	return fmt.Sprint(got, idle)
}

func swaps() string {
	a, b := 0, 1
	for i := 0; i < 50; i++ {
		a, b = b, a+b
	}
	x, y, z := "x", "y", "z"
	for i := 0; i < 7; i++ {
		x, y, z = z, x, y
	}
	p, q := 1, 2
	for i := 0; i < 5; i++ {
		p, q = q, p
		if i == 3 {
			p, q = q, p
			continue
		}
	}
	// two phis only, each the other's input
	u, w := "u", "w"
	for turns() {
		u, w = w, u
	}
	return fmt.Sprint(a, b, x, y, z, p, q, u, w)
}

var turn int

func turns() bool {
	turn++
	return turn <= 7
}

type pt struct {
	x, y int
	tag  string
}

func types() string {
	s := ""
	var v any = 0
	p := pt{}
	f := 0.5
	var err error
	for i := 0; i < 9; i++ {
		s = s + string(rune('a'+i))
		switch i % 3 {
		case 0:
			v = i
		case 1:
			v = fmt.Sprint(i)
		default:
			v = nil
		}
		p = pt{p.y + i, p.x, p.tag + s[:1]}
		f = f*1.5 + 0.25
		if i == 4 {
			err = fmt.Errorf("at %d", i)
		}
	}
	return fmt.Sprint(s, v, p, f, err)
}

func manyPreds() string {
	var b strings.Builder
	n := 0
	for i := 0; i < 64; i++ {
		switch {
		case i%11 == 0:
			n += 11
			continue
		case i%7 == 0:
			n += 7
			continue
		case i%5 == 0:
			n += 5
			continue
		case i%3 == 0:
			n += 3
			continue
		case i%2 == 0:
			n += 2
			continue
		}
		n++
		b.WriteByte(byte('0' + n%10))
	}
	return fmt.Sprint(n, b.String())
}

func Run() string {
	return strings.Join([]string{
		"two " + twoPreds(),
		"continues " + continues(),
		"labelled " + labelled(),
		"gotos " + gotos(),
		"fallthroughs " + fallthroughs(),
		"selects " + selects(),
		"swaps " + swaps(),
		"types " + types(),
		"many " + manyPreds(),
	}, "\n")
}
`

// Loops whose heads merge values from several predecessors compute what
// compiled Go computes.
func TestPhiEdges(t *testing.T) {
	interp, err := ixgo.NewContext(0).LoadInterp("main.go", phiProgram)
	if err != nil {
		t.Fatal(err)
	}
	v, err := interp.RunFunc("Run")
	if err != nil {
		t.Fatal(err)
	}
	got := v.(string)
	want := compiled(t, phiProgram+"\nfunc main() { print(Run()) }\n")
	if got != want {
		t.Errorf("interpreted:\n%s\ncompiled:\n%s", got, want)
	}
}

// compiled runs src with the go command and gives what it prints to
// stderr (print's output).
func compiled(t *testing.T, src string) string {
	t.Helper()
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "main.go")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(gobin, "run", file)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go run: %v\n%s", err, out)
	}
	return string(out)
}
