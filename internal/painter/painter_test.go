package painter

import (
	"image"
	"image/color"
	"reflect"
	"slices"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	lt "github.com/oligo/gvcode/internal/layout"
	"golang.org/x/image/math/fixed"
)

type fixedRuns []RenderRun

func (f fixedRuns) Split(_ lt.Line, runs *[]RenderRun) { *runs = append((*runs)[:0], f...) }

// material returns a color recorded into an operation list of its own, so that
// painted can tell where it is used.
func material() (*op.Ops, op.CallOp) {
	ops := new(op.Ops)
	m := op.Record(ops)
	paint.ColorOp{Color: color.NRGBA{A: 0xff}}.Add(ops)
	return ops, m.Stop()
}

// painted returns the names of the materials that out uses, in painting order.
func painted(out *op.Ops, materials map[*op.Ops]string) []string {
	names := map[uintptr]string{}
	for ops, name := range materials {
		names[reflect.ValueOf(&ops.Internal).Pointer()] = name
	}
	var order []string
	refs := reflect.ValueOf(&out.Internal).Elem().FieldByName("refs")
	for i := range refs.Len() {
		if ref := refs.Index(i).Elem(); ref.Kind() == reflect.Pointer {
			if name, ok := names[ref.Pointer()]; ok {
				order = append(order, name)
			}
		}
	}
	return order
}

func TestDecorationBackgroundIsUnderText(t *testing.T) {
	textOps, textColor := material()
	bgOps, bg := material()
	borderOps, border := material()

	glyph := text.Glyph{Advance: fixed.I(8), Ascent: fixed.I(10), Descent: fixed.I(3), Runes: 1}
	line := lt.Line{Glyphs: []*text.Glyph{&glyph}, Ascent: glyph.Ascent, Descent: glyph.Descent, YOff: 10, Runes: 1}
	glyphs := []text.Glyph{glyph}

	out := new(op.Ops)
	gtx := layout.Context{Ops: out, Constraints: layout.Exact(image.Pt(100, 100))}
	var tp TextPainter
	tp.SetViewport(image.Rect(0, 0, 100, 100), image.Point{})
	tp.Paint(gtx, text.NewShaper(), []lt.Line{line}, textColor,
		fixedRuns{{Glyphs: glyphs}},
		fixedRuns{{Glyphs: glyphs, Bg: bg, Border: &BorderStyle{Color: border}}})

	got := painted(out, map[*op.Ops]string{textOps: "text", bgOps: "background", borderOps: "border"})
	if want := []string{"background", "text", "border"}; !slices.Equal(got, want) {
		t.Fatalf("painted %v, want %v", got, want)
	}
}
