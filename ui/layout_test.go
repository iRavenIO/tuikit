package ui

import (
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

// The width of a line is the width of what is drawn, never of the text: a
// lam-alef is two letters in one cell, and a joiner is a letter that takes
// none.
func TestWidthIsMeasuredOnWhatIsDrawn(t *testing.T) {
	for _, s := range []string{"سلام", "می‌روم", "لا", "کتاب‌ها", "آهنگ 12", "Hello"} {
		l := Layout(s)
		if l.Width != runewidth.StringWidth(l.Drawn) {
			t.Errorf("Layout(%q).Width = %d, drawn %q is %d wide", s, l.Width, l.Drawn, runewidth.StringWidth(l.Drawn))
		}
	}
	if w := Layout("می‌روم").Width; w != 5 { // 6 runes, the joiner takes no cell
		t.Errorf("می‌روم is %d cells wide, want 5", w)
	}
	if w := Layout("لا").Width; w != 1 { // one ligature
		t.Errorf("لا is %d cells wide, want 1", w)
	}
}

// Every rune of the text knows its column, and every column knows its
// rune: that map is what a click, a link and a drag are resolved through.
func TestColumnsAndRunesPointAtEachOther(t *testing.T) {
	l := Layout("سلام")
	if len(l.Cols) != 4 {
		t.Fatalf("Cols has %d entries for 4 runes", len(l.Cols))
	}
	// The line reads right to left, so the first letter is in the last cell.
	if l.Cols[0] != l.Width-1 {
		t.Errorf("the first letter is in column %d, want %d", l.Cols[0], l.Width-1)
	}
	for i, c := range l.Cols {
		// Runes that joined into one cell (lam-alef) share it, so the cell
		// reports whichever of them the ligature was built from.
		if got := l.Logical(c); got != i && l.Cols[got] != c {
			t.Errorf("rune %d is in column %d, which reports rune %d", i, c, got)
		}
	}
	if l.Logical(-1) != -1 || l.Logical(l.Width+5) != -1 {
		t.Error("a column outside the line should report no rune")
	}
}

func TestColumnsOfAMixedLine(t *testing.T) {
	// "Tanha" is left to right inside a right-to-left line: its letters
	// must run left to right, in order.
	const s = "تنها/ Tanha"
	at := len([]rune(s)) - len("Tanha") // where Tanha starts, counted in runes
	l := Layout(s)
	first := l.Cols[at]
	for i := 1; i < len("Tanha"); i++ {
		if c := l.Cols[at+i]; c != first+i {
			t.Errorf("letter %d of Tanha is in column %d, want %d", i, c, first+i)
		}
	}
	if first != 0 {
		t.Errorf("the Latin run should sit on the left of a right-to-left line, got column %d", first)
	}
}

// A paragraph decides which margin its lines hang from. One wrapped line
// of a Persian paragraph may hold only English, and it must not flip.
func TestParagraphDirectionIsNotGuessedPerLine(t *testing.T) {
	if !LayoutDir("Hello", DirRTL).RTL {
		t.Error("a line of a right-to-left paragraph should stay right to left")
	}
	if LayoutDir("سلام", DirLTR).RTL {
		t.Error("a line of a left-to-right paragraph should stay left to right")
	}
	// Forced left to right, the Persian word still reads right to left
	// inside the line, but the line itself starts on the left.
	l := LayoutDir("x سلام", DirLTR)
	if l.Drawn[0] != 'x' {
		t.Errorf("drawn %q should start with x", l.Drawn)
	}
	if !ParaRTL("سلام x", DirAuto) || ParaRTL("x سلام", DirAuto) {
		t.Error("the direction comes from the first strong letter")
	}
	if ParaRTL("123 …", DirAuto) {
		t.Error("with no strong letter the direction is left to right")
	}
}

// Harakat have no width; they must stay in the cell of the letter they sit
// on rather than being dropped or taking a cell of their own.
func TestMarksShareTheCellOfTheirLetter(t *testing.T) {
	const s = "سَلام" // seen + fatha + lam + alef + meem
	l := Layout(s)
	if l.Width != 3 {
		t.Errorf("%q is %d cells wide, want 3", s, l.Width)
	}
	if !strings.ContainsRune(l.Drawn, 0x064E) {
		t.Errorf("the fatha was dropped from %q", l.Drawn)
	}
	rs := []rune(s)
	if l.Cols[1] != l.Cols[0] {
		t.Errorf("the fatha is in column %d, its letter in %d", l.Cols[1], l.Cols[0])
	}
	cv := NewCanvas(l.Width, 1)
	cv.Draw(0, 0, l.Drawn, Style{}, l.Width)
	if !strings.ContainsRune(cv.Plain(), 0x064E) {
		t.Errorf("the fatha was lost on the canvas: %q", cv.Plain())
	}
	_ = rs
}

// A line too long is cut at its end. In a right-to-left line the end is on
// the left, so that is where the ellipsis goes.
func TestFitCutsTheEndAndKeepsTheWidth(t *testing.T) {
	for _, c := range []struct {
		s string
		w int
	}{{"سلام دنیا خوبی", 6}, {"hello there world", 6}, {"می‌روم به خانه", 4}, {"سلام", 1}} {
		l := Fit(c.s, c.w)
		if l.Width > c.w {
			t.Errorf("Fit(%q, %d) is %d wide", c.s, c.w, l.Width)
		}
		if l.Width != runewidth.StringWidth(l.Drawn) {
			t.Errorf("Fit(%q, %d): width %d, drawn %q", c.s, c.w, l.Width, l.Drawn)
		}
		if len(l.Cols) != len([]rune(c.s)) {
			t.Errorf("Fit(%q, %d): %d columns for %d runes", c.s, c.w, len(l.Cols), len([]rune(c.s)))
		}
	}
	if d := Fit("سلام دنیا خوبی", 6).Drawn; !strings.HasPrefix(d, "…") {
		t.Errorf("a right-to-left line should be cut on the left: %q", d)
	}
	if d := Fit("hello there world", 6).Drawn; !strings.HasSuffix(d, "…") {
		t.Errorf("a left-to-right line should be cut on the right: %q", d)
	}
	if l := Fit("سلام", 0); l.Width != 0 || l.Drawn != "" {
		t.Error("no room means nothing is drawn")
	}
}

// Every line of a paragraph must end at the same margin, whatever letters
// it holds: the sidebar's dates used to drift because the width was taken
// from the text.
func TestRightAlignedLinesEndAtTheSameColumn(t *testing.T) {
	cv := NewCanvas(20, 3)
	for i, s := range []string{"سلام", "می‌روم", "کتاب‌های من"} {
		cv.TextRight(0, i, 20, s, Style{})
	}
	for i, row := range strings.Split(cv.Plain(), "\n") {
		if strings.HasSuffix(row, " ") {
			t.Errorf("row %d does not reach the right margin: %q", i, row)
		}
	}
}

func TestModeOffHandsTheTextOver(t *testing.T) {
	defer SetMode(CurrentMode())
	SetMode(ModeOff)
	l := Layout("سلام")
	if l.Drawn != "سلام" {
		t.Errorf("with the mode off the text is drawn as it is, got %q", l.Drawn)
	}
	if !l.RTL {
		t.Error("the direction is still known")
	}
	for i, c := range l.Cols {
		if c != i {
			t.Errorf("rune %d is in column %d", i, c)
		}
	}
}

// Drawing coloured text needs the other direction of the map: which rune
// of the text each drawn rune came from, so its colour travels with it.
func TestDrawnRunesKnowWhereTheyCameFrom(t *testing.T) {
	for _, s := range []string{"سلام", "تنها/ Tanha", "Hello", "می‌روم"} {
		l := Layout(s)
		if n := len([]rune(l.Drawn)); n != len(l.From) {
			t.Errorf("Layout(%q): %d drawn runes, %d origins", s, n, len(l.From))
		}
		for j, i := range l.From {
			if i < 0 || i >= len([]rune(s)) {
				t.Errorf("Layout(%q): drawn rune %d came from %d", s, j, i)
			}
		}
	}
	l := Fit("سلام دنیا خوبی", 6)
	if n := len([]rune(l.Drawn)); n != len(l.From) {
		t.Errorf("Fit: %d drawn runes, %d origins", n, len(l.From))
	}
	if l.From[0] != -1 {
		t.Error("the ellipsis came from no rune of the text")
	}
}
