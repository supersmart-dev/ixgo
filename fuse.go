package ixgo

import (
	"cmp"
	"go/token"
	"go/types"
	"reflect"

	"github.com/visualfc/xtype"
	"golang.org/x/tools/go/ssa"
)

// Fused steps. The commonest sequences of a loop run as one step instead
// of one per instruction:
//
//   - a branch (Jump or If) to a block with phis assigns them for its own
//     edge, known when it is compiled, and enters the block past its phi
//     step;
//   - an integer, float, or string compare whose one use is the If ending
//     its block is made by the If, which compares and branches; the
//     compare's own step and register go.
//
// Neither can panic, so a runtime error still names the instruction it
// came from; and a loop is still at least one step a turn, so an abort
// still reaches it. Tracing and ExperimentalSupportGC (which keeps
// per-instruction register liveness) compile one step per instruction, as
// does a build with the ixgo_nofuse tag.

// fuseSteps turns fusion on; the ixgo_nofuse build tag and tests turn it off.
var fuseSteps = true

// fuses reports whether p's steps may be fused.
func (p *function) fuses() bool {
	return fuseSteps && p.Interp.ctx.Mode&(EnableTracing|ExperimentalSupportGC) == 0
}

// branch is a jump from one block to another, with the phis of the block
// it enters assigned for its edge.
type branch struct {
	from int
	to   *ssa.BasicBlock
	ipc  int        // where it enters to: past the phi step if it assigns the phis
	skip int        // 1 if it assigns the phis
	dst  []register // the phis
	src  []register // their values on this edge
}

func makeBranch(p *function, from, to *ssa.BasicBlock) *branch {
	b := &branch{from: from.Index, to: to}
	edge := -1
	for j, pred := range to.Preds {
		if pred == from {
			edge = j // the first, as the phi step takes it
			break
		}
	}
	if edge < 0 {
		return b
	}
	for _, instr := range to.Instrs {
		phi, ok := instr.(*ssa.Phi)
		if !ok {
			break
		}
		b.dst = append(b.dst, p.regIndex(phi))
		b.src = append(b.src, p.regIndex(phi.Edges[edge]))
	}
	if len(b.dst) > 0 {
		b.skip = 1
	}
	p.branches = append(p.branches, b)
	return b
}

// placeBranches sets where p's branches enter, once its blocks are all
// compiled.
func (p *function) placeBranches() {
	for _, b := range p.branches {
		b.ipc = p.Blocks[b.to.Index] + b.skip
	}
	p.branches = nil
}

// take assigns the phis, every value read before any is written, and
// enters the block.
func (b *branch) take(fr *frame) {
	if b.skip != 0 {
		b.assign(fr)
	}
	fr.pred, fr.block, fr.ipc = b.from, b.to, b.ipc
}

//go:noinline
func (b *branch) assign(fr *frame) {
	switch len(b.dst) {
	case 1:
		fr.stack[b.dst[0]] = fr.stack[b.src[0]]
		return
	case 2:
		v0, v1 := fr.stack[b.src[0]], fr.stack[b.src[1]]
		fr.stack[b.dst[0]], fr.stack[b.dst[1]] = v0, v1
		return
	}
	if cap(fr.phiVals) < len(b.src) {
		fr.phiVals = make([]value, len(b.src))
	}
	values := fr.phiVals[:len(b.src)]
	for i, r := range b.src {
		values[i] = fr.stack[r]
	}
	for i, r := range b.dst {
		fr.stack[r] = values[i]
	}
}

// makeJump is a Jump's step when p fuses.
func makeJump(p *function, instr *ssa.Jump) func(fr *frame) {
	b := makeBranch(p, instr.Block(), instr.Block().Succs[0])
	return func(fr *frame) { b.take(fr) }
}

// makeIf is an If's step when p fuses.
func makeIf(p *function, instr *ssa.If) func(fr *frame) {
	block := instr.Block()
	yes, no := makeBranch(p, block, block.Succs[0]), makeBranch(p, block, block.Succs[1])
	if c, ok := instr.Cond.(*ssa.BinOp); ok && fusedCond(p, c) {
		switch compareKind(p, c) {
		case reflect.Int:
			return makeCompareIf[int](p, c, yes, no)
		case reflect.Int8:
			return makeCompareIf[int8](p, c, yes, no)
		case reflect.Int16:
			return makeCompareIf[int16](p, c, yes, no)
		case reflect.Int32:
			return makeCompareIf[int32](p, c, yes, no)
		case reflect.Int64:
			return makeCompareIf[int64](p, c, yes, no)
		case reflect.Uint:
			return makeCompareIf[uint](p, c, yes, no)
		case reflect.Uint8:
			return makeCompareIf[uint8](p, c, yes, no)
		case reflect.Uint16:
			return makeCompareIf[uint16](p, c, yes, no)
		case reflect.Uint32:
			return makeCompareIf[uint32](p, c, yes, no)
		case reflect.Uint64:
			return makeCompareIf[uint64](p, c, yes, no)
		case reflect.Uintptr:
			return makeCompareIf[uintptr](p, c, yes, no)
		case reflect.Float32:
			return makeCompareIf[float32](p, c, yes, no)
		case reflect.Float64:
			return makeCompareIf[float64](p, c, yes, no)
		case reflect.String:
			return makeCompareIf[string](p, c, yes, no)
		}
		panic("unreachable")
	}
	ic, kc, vc := p.regIndex3(instr.Cond)
	if kc == kindConst {
		b := no
		if xtype.Bool(vc) {
			b = yes
		}
		return func(fr *frame) { b.take(fr) }
	}
	if _, ok := instr.Cond.Type().(*types.Basic); ok {
		return func(fr *frame) {
			if fr.stack[ic].(bool) {
				yes.take(fr)
			} else {
				no.take(fr)
			}
		}
	}
	return func(fr *frame) {
		if fr.bool(ic) {
			yes.take(fr)
		} else {
			no.take(fr)
		}
	}
}

// compareKind is the kind of c's operands if a fused step can compare
// them, or Invalid.
func compareKind(p *function, c *ssa.BinOp) reflect.Kind {
	typ := p.Interp.preToType(c.X.Type())
	if typ.PkgPath() != "" {
		return reflect.Invalid
	}
	switch k := typ.Kind(); k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.String:
		return k
	}
	return reflect.Invalid
}

// fusedCond reports whether the If ending c's block makes c's step: c is
// a compare of a kind compareKind takes, not of two constants, and that If
// is its one use.
func fusedCond(p *function, c *ssa.BinOp) bool {
	if !p.fuses() {
		return false
	}
	switch c.Op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
	default:
		return false
	}
	refs := *c.Referrers()
	if len(refs) != 1 {
		return false
	}
	if instr, ok := refs[0].(*ssa.If); !ok || instr.Block() != c.Block() {
		return false
	}
	_, xconst := c.X.(*ssa.Const)
	_, yconst := c.Y.(*ssa.Const)
	if xconst && yconst {
		return false
	}
	return compareKind(p, c) != reflect.Invalid
}

// makeCompareIf compares c's operands, of type T, and takes yes or no.
func makeCompareIf[T cmp.Ordered](p *function, c *ssa.BinOp, yes, no *branch) func(fr *frame) {
	op := c.Op
	ix, kx, vx := p.regIndex3(c.X)
	iy, ky, vy := p.regIndex3(c.Y)
	if kx == kindConst {
		// c < x is x > c: the constant goes on the right.
		ix, iy, vy, ky = iy, ix, vx, kx
		switch op {
		case token.LSS:
			op = token.GTR
		case token.LEQ:
			op = token.GEQ
		case token.GTR:
			op = token.LSS
		case token.GEQ:
			op = token.LEQ
		}
	}
	if ky == kindConst {
		y := vy.(T)
		switch op {
		case token.EQL:
			return func(fr *frame) {
				if fr.stack[ix].(T) == y {
					yes.take(fr)
				} else {
					no.take(fr)
				}
			}
		case token.NEQ:
			return func(fr *frame) {
				if fr.stack[ix].(T) != y {
					yes.take(fr)
				} else {
					no.take(fr)
				}
			}
		case token.LSS:
			return func(fr *frame) {
				if fr.stack[ix].(T) < y {
					yes.take(fr)
				} else {
					no.take(fr)
				}
			}
		case token.LEQ:
			return func(fr *frame) {
				if fr.stack[ix].(T) <= y {
					yes.take(fr)
				} else {
					no.take(fr)
				}
			}
		case token.GTR:
			return func(fr *frame) {
				if fr.stack[ix].(T) > y {
					yes.take(fr)
				} else {
					no.take(fr)
				}
			}
		case token.GEQ:
			return func(fr *frame) {
				if fr.stack[ix].(T) >= y {
					yes.take(fr)
				} else {
					no.take(fr)
				}
			}
		}
	}
	switch op {
	case token.EQL:
		return func(fr *frame) {
			if fr.stack[ix].(T) == fr.stack[iy].(T) {
				yes.take(fr)
			} else {
				no.take(fr)
			}
		}
	case token.NEQ:
		return func(fr *frame) {
			if fr.stack[ix].(T) != fr.stack[iy].(T) {
				yes.take(fr)
			} else {
				no.take(fr)
			}
		}
	case token.LSS:
		return func(fr *frame) {
			if fr.stack[ix].(T) < fr.stack[iy].(T) {
				yes.take(fr)
			} else {
				no.take(fr)
			}
		}
	case token.LEQ:
		return func(fr *frame) {
			if fr.stack[ix].(T) <= fr.stack[iy].(T) {
				yes.take(fr)
			} else {
				no.take(fr)
			}
		}
	case token.GTR:
		return func(fr *frame) {
			if fr.stack[ix].(T) > fr.stack[iy].(T) {
				yes.take(fr)
			} else {
				no.take(fr)
			}
		}
	case token.GEQ:
		return func(fr *frame) {
			if fr.stack[ix].(T) >= fr.stack[iy].(T) {
				yes.take(fr)
			} else {
				no.take(fr)
			}
		}
	}
	panic("unreachable")
}
