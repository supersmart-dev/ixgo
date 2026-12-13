package ixgo_test

import (
	"testing"
	"time"

	"github.com/goplus/ixgo"
)

// Abort stops an endless loop whichever way its function was called: from
// the interpreter's entry, by a direct call (a function without defers, a
// method, a closure), by a dynamic call of a func value, and by a function's
// call of itself, with or without defers, directly or through another; and
// whether its steps are fused (fuse.go) or not.
func TestAbortStopsLoops(t *testing.T) {
	for name, src := range map[string]string{
		"entry": `func Run() { for {} }`,
		"direct": `func spin() { for {} }

func Run() { spin() }`,
		"result": `func spin() int {
	n := 0
	for {
		n++
	}
}

func Run() { _ = spin() }`,
		"results": `func spin() (int, int) { for {} }

func Run() { _, _ = spin() }`,
		"method": `type T struct{}

func (T) spin() { for {} }

func Run() { T{}.spin() }`,
		"closure": `func Run() {
	n := 0
	f := func() {
		for {
			n++
		}
	}
	f()
}`,
		"funcval": `var f func()

func Run() {
	f = func() { for {} }
	f()
}`,
		"self": `func down(n int) {
	if n == 0 {
		for {}
	}
	down(n - 1)
}

func Run() { down(100) }`,
		"selfdefer": `func down(n int) {
	if n > 0 {
		defer func() {}()
		down(n - 1)
		return
	}
	for {}
}

func Run() { down(100) }`,
		"mutual": `func a(n int) {
	if n == 0 {
		for {}
	}
	b(n - 1)
}

func b(n int) { a(n) }

func Run() { a(100) }`,
		// loops whose steps fuse: a compare ending the block, phis
		// assigned by the branch
		"counted": `func Run() {
	for i := 0; i < 1; i *= 1 {
	}
}`,
		"countedcall": `func spin(n uint) uint {
	for i := uint(0); i != n; i += 2 {
	}
	return n
}

func Run() { _ = spin(1) }`,
		"swap": `func Run() {
	a, b := 1, 2
	for a != 0 {
		a, b = b, a
	}
}`,
		"selfcounted": `func down(n int) {
	if n == 0 {
		for i := 0; i >= 0; i = (i + 1) & 7 {
		}
	}
	down(n - 1)
}

func Run() { down(100) }`,
		"strings": `func spin(s string) {
	for t := s; t < "b"; t = s + t[:1] {
	}
}

func Run() { spin("a") }`,
	} {
		t.Run(name, func(t *testing.T) {
			eachFusion(t, func(t *testing.T) { abortStops(t, src) })
		})
	}
}

// abortStops runs src's Run, aborts it, and fails if it doesn't stop.
func abortStops(t *testing.T, src string) {
	ctx := ixgo.NewContext(0)
	interp, err := ctx.LoadInterp("main.go", "package main\n\n"+src+"\n")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := interp.RunFunc("Run")
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	interp.Abort()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("aborted run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Errorf("still running 2s after Abort")
	}
}

// What looking for an abort costs on the fast call path: calls (fib) and
// a loop's instructions in a function called directly.
func BenchmarkFastPathCalls(b *testing.B) {
	benchmarkRun(b, `func fib(n int) int {
	if n < 2 {
		return n
	}
	return fib(n-1) + fib(n-2)
}

func Run() int { return fib(20) }`)
}

func BenchmarkFastPathLoop(b *testing.B) {
	benchmarkRun(b, `func sum(n int) int {
	s := 0
	for i := 0; i < n; i++ {
		s += i
	}
	return s
}

func Run() int { return sum(100000) }`)
}

func benchmarkRun(b *testing.B, src string) {
	interp, err := ixgo.NewContext(0).LoadInterp("main.go", "package main\n\n"+src+"\n")
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := interp.RunFunc("Run"); err != nil {
			b.Fatal(err)
		}
	}
}
