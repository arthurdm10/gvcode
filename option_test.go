package gvcode

import (
	"image"
	stdColor "image/color"
	"reflect"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/oligo/gvcode/textstyle/syntax"
)

// typeText types s one rune at a time at the caret.
func typeText(e *Editor, s string) {
	for _, r := range s {
		at, end := e.Selection()
		e.onTextInput(key.EditEvent{Range: key.Range{Start: at, End: end}, Text: string(r)})
	}
}

func newTypingEditor(content string, opts ...EditorOption) *Editor {
	e := &Editor{}
	e.WithOptions(append(opts, WithTextSize(unit.Sp(14)))...)
	e.SetText(content)
	e.text.Layout(layout.Context{Constraints: layout.Exact(image.Pt(800, 600))}, text.NewShaper())
	return e
}

func TestTypedQuotes(t *testing.T) {
	for _, tc := range []struct {
		name, raw, typed, want string
	}{
		{"open quote is closed", "", `'`, `''`},
		{"closing quote is skipped", "", `'a' "b" ("c")`, `'a' "b" ("c")`},
		{"empty", "", `"" x`, `"" x`},
		{"apostrophe in a word", "", `don't`, `don't`},
		{"escaped quote", "", `"a\"b\""`, `"a\"b\""`},
		{"escaped backslash", "", `'\\'`, `'\\'`},
		{"raw quote after a backslash", "'", `'\'`, `'\'`},
		{"raw applies to the given quotes only", "'", `"\""`, `"\""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTypingEditor("", WithRawQuotes(tc.raw))
			typeText(e, tc.typed)
			if got := e.Text(); got != tc.want {
				t.Fatalf("typed %q, editor holds %q, want %q", tc.typed, got, tc.want)
			}
		})
	}
}

func TestQuoteNotInsertedByEditorIsNotSkipped(t *testing.T) {
	e := newTypingEditor(`"`)
	typeText(e, `"`)
	if got := e.Text(); got == `"` {
		t.Fatal("typing a quote before one that was there already did nothing")
	}

	// Undo takes the pair back; a quote that is at its place later is not it.
	e = newTypingEditor("")
	typeText(e, `"`)
	e.undo()
	e.Insert(`x"`)
	e.SetCaret(1, 1)
	typeText(e, `"`)
	if got, want := e.Text(), `x""`; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}

	// Typing over a selection replaces it.
	e = newTypingEditor("")
	typeText(e, `(`)
	e.SetCaret(1, 2)
	typeText(e, `)`)
	if got, want := e.Text(), `()`; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

// focusedFrames focuses e and returns a function that lays it out at a time
// and returns when it asks for the next frame, if it does.
func focusedFrames(e *Editor) func(now time.Time, events ...key.Event) (time.Time, bool) {
	scheme := syntax.ColorScheme{}
	scheme.Foreground = color.MakeColor(stdColor.NRGBA{A: 0xff})
	scheme.SelectColor = color.MakeColor(stdColor.NRGBA{B: 0xff, A: 0x60})
	e.WithOptions(WithTextSize(unit.Sp(14)), WithColorScheme(scheme))
	router, shaper, ops := new(input.Router), text.NewShaper(), new(op.Ops)
	frame := func(now time.Time, events ...key.Event) (time.Time, bool) {
		for _, ev := range events {
			router.Queue(ev)
		}
		ops.Reset()
		e.Layout(layout.Context{Ops: ops, Now: now, Source: router.Source(), Constraints: layout.Exact(image.Pt(400, 300))}, shaper)
		router.Frame(ops)
		return router.WakeupTime()
	}
	start := time.Unix(100, 0)
	frame(start)
	router.Source().Execute(key.FocusCmd{Tag: e})
	frame(start)
	frame(start)
	return frame
}

func TestWithCaretBlink(t *testing.T) {
	for _, blink := range []bool{true, false} {
		e := &Editor{}
		e.SetText("abc")
		e.WithOptions(WithCaretBlink(blink))
		frame := focusedFrames(e)
		hidden := time.Unix(100, 0).Add(700 * time.Millisecond) // a blinking caret is hidden then
		_, asked := frame(hidden)
		if e.showCaret == blink {
			t.Errorf("blink %v: caret shown = %v", blink, e.showCaret)
		}
		if asked != blink {
			t.Errorf("blink %v: asked for a frame = %v", blink, asked)
		}
	}
}

func TestWithOccurrenceHighlights(t *testing.T) {
	marked := func(e *Editor) bool {
		tree := reflect.ValueOf(e.text).Elem().FieldByName("decorations")
		return len((*decoration.DecorationTree)(tree.UnsafePointer()).QueryRange(0, e.Len())) > 0
	}
	right := key.Event{Name: key.NameRightArrow, State: key.Press}
	extend := key.Event{Name: key.NameRightArrow, Modifiers: key.ModShift, State: key.Press}
	for _, enabled := range []bool{true, false} {
		for _, ev := range []key.Event{right, extend} {
			e := &Editor{}
			e.SetText(strings.Repeat("abc ", 3))
			e.WithOptions(WithOccurrenceHighlights(enabled))
			focusedFrames(e)(time.Unix(100, 0), ev)
			if got := marked(e); got != enabled {
				t.Errorf("enabled %v, modifiers %q: highlighted = %v", enabled, ev.Modifiers, got)
			}
			e.WithOptions(WithOccurrenceHighlights(false))
			if marked(e) {
				t.Errorf("highlights remain after turning them off")
			}
		}
	}
}

// Decorations are only looked at again after an edit, which must move them.
func TestDecorationsFollowEdits(t *testing.T) {
	e := &Editor{}
	e.SetText("abc def")
	frame := focusedFrames(e)
	e.AddDecorations(decoration.Decoration{Source: "test", Start: 4, End: 7})
	frame(time.Unix(100, 0))
	start := func() int {
		tree := reflect.ValueOf(e.text).Elem().FieldByName("decorations")
		all := (*decoration.DecorationTree)(tree.UnsafePointer()).QueryRange(0, e.Len())
		if len(all) != 1 {
			t.Fatalf("%d decorations, want 1", len(all))
		}
		return all[0].Start
	}

	e.SetCaret(0, 0)
	e.Insert("xy")
	frame(time.Unix(100, 0))
	if got := start(); got != 6 {
		t.Fatalf("after an insertion the decoration starts at %d, want 6", got)
	}
}
