package ui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
	"golang.org/x/text/unicode/bidi"
)

// Terminals do not lay out the Arabic script: foot, alacritty, kitty,
// ghostty and tmux neither join the letters of a word nor put a
// right-to-left line in reading order, so Persian arrives as isolated
// letters, backwards. This file does both itself.
//
// Laying out a line answers two questions at once, and they have to be
// answered together: what to print, and which column each letter of the
// text ended up in. Measuring, cutting, right-aligning, hit-testing a link
// and dragging a selection all need the second one, and a width measured on
// the text instead of on what was drawn is wrong by however many letters
// joined into one cell. Layout returns both.

// Mode is how right-to-left text is handed to the terminal.
type Mode int

const (
	// ModeShape joins the letters and puts the line in reading order here.
	// No terminal we run in does it, so this is the default.
	ModeShape Mode = iota
	// ModeOff hands the text over untouched, for a terminal that joins and
	// reorders it itself.
	ModeOff
)

var mode = ModeShape

// SetMode chooses how right-to-left text is drawn.
func SetMode(m Mode) { mode = m }

// CurrentMode is the mode in use.
func CurrentMode() Mode { return mode }

// Dir is the direction a paragraph reads in.
type Dir int

const (
	DirAuto Dir = iota // from the first strong letter of the text
	DirLTR
	DirRTL
)

type joinForms struct {
	iso, fin, ini, med rune // ini/med are 0 for a letter that joins only to its right
}

// arabicForms is every letter of the Arabic script that has contextual
// presentation forms, from Unicode's own decomposition data (the
// <isolated>, <final>, <initial> and <medial> mappings of the Arabic
// Presentation Forms blocks).
var arabicForms = map[rune]joinForms{
	0x0621: {0xFE80, 0x0000, 0x0000, 0x0000}, // hamza
	0x0622: {0xFE81, 0xFE82, 0x0000, 0x0000}, // alef with madda above
	0x0623: {0xFE83, 0xFE84, 0x0000, 0x0000}, // alef with hamza above
	0x0624: {0xFE85, 0xFE86, 0x0000, 0x0000}, // waw with hamza above
	0x0625: {0xFE87, 0xFE88, 0x0000, 0x0000}, // alef with hamza below
	0x0626: {0xFE89, 0xFE8A, 0xFE8B, 0xFE8C}, // yeh with hamza above
	0x0627: {0xFE8D, 0xFE8E, 0x0000, 0x0000}, // alef
	0x0628: {0xFE8F, 0xFE90, 0xFE91, 0xFE92}, // beh
	0x0629: {0xFE93, 0xFE94, 0x0000, 0x0000}, // teh marbuta
	0x062A: {0xFE95, 0xFE96, 0xFE97, 0xFE98}, // teh
	0x062B: {0xFE99, 0xFE9A, 0xFE9B, 0xFE9C}, // theh
	0x062C: {0xFE9D, 0xFE9E, 0xFE9F, 0xFEA0}, // jeem
	0x062D: {0xFEA1, 0xFEA2, 0xFEA3, 0xFEA4}, // hah
	0x062E: {0xFEA5, 0xFEA6, 0xFEA7, 0xFEA8}, // khah
	0x062F: {0xFEA9, 0xFEAA, 0x0000, 0x0000}, // dal
	0x0630: {0xFEAB, 0xFEAC, 0x0000, 0x0000}, // thal
	0x0631: {0xFEAD, 0xFEAE, 0x0000, 0x0000}, // reh
	0x0632: {0xFEAF, 0xFEB0, 0x0000, 0x0000}, // zain
	0x0633: {0xFEB1, 0xFEB2, 0xFEB3, 0xFEB4}, // seen
	0x0634: {0xFEB5, 0xFEB6, 0xFEB7, 0xFEB8}, // sheen
	0x0635: {0xFEB9, 0xFEBA, 0xFEBB, 0xFEBC}, // sad
	0x0636: {0xFEBD, 0xFEBE, 0xFEBF, 0xFEC0}, // dad
	0x0637: {0xFEC1, 0xFEC2, 0xFEC3, 0xFEC4}, // tah
	0x0638: {0xFEC5, 0xFEC6, 0xFEC7, 0xFEC8}, // zah
	0x0639: {0xFEC9, 0xFECA, 0xFECB, 0xFECC}, // ain
	0x063A: {0xFECD, 0xFECE, 0xFECF, 0xFED0}, // ghain
	0x0640: {0x0640, 0x0640, 0x0640, 0x0640}, // tatweel: the same stroke in every place
	0x0641: {0xFED1, 0xFED2, 0xFED3, 0xFED4}, // feh
	0x0642: {0xFED5, 0xFED6, 0xFED7, 0xFED8}, // qaf
	0x0643: {0xFED9, 0xFEDA, 0xFEDB, 0xFEDC}, // kaf
	0x0644: {0xFEDD, 0xFEDE, 0xFEDF, 0xFEE0}, // lam
	0x0645: {0xFEE1, 0xFEE2, 0xFEE3, 0xFEE4}, // meem
	0x0646: {0xFEE5, 0xFEE6, 0xFEE7, 0xFEE8}, // noon
	0x0647: {0xFEE9, 0xFEEA, 0xFEEB, 0xFEEC}, // heh
	0x0648: {0xFEED, 0xFEEE, 0x0000, 0x0000}, // waw
	0x0649: {0xFEEF, 0xFEF0, 0xFBE8, 0xFBE9}, // alef maksura
	0x064A: {0xFEF1, 0xFEF2, 0xFEF3, 0xFEF4}, // yeh
	0x0671: {0xFB50, 0xFB51, 0x0000, 0x0000}, // alef wasla
	0x0677: {0xFBDD, 0x0000, 0x0000, 0x0000}, // u with hamza above
	0x0679: {0xFB66, 0xFB67, 0xFB68, 0xFB69}, // tteh
	0x067A: {0xFB5E, 0xFB5F, 0xFB60, 0xFB61}, // tteheh
	0x067B: {0xFB52, 0xFB53, 0xFB54, 0xFB55}, // beeh
	0x067E: {0xFB56, 0xFB57, 0xFB58, 0xFB59}, // peh
	0x067F: {0xFB62, 0xFB63, 0xFB64, 0xFB65}, // teheh
	0x0680: {0xFB5A, 0xFB5B, 0xFB5C, 0xFB5D}, // beheh
	0x0683: {0xFB76, 0xFB77, 0xFB78, 0xFB79}, // nyeh
	0x0684: {0xFB72, 0xFB73, 0xFB74, 0xFB75}, // dyeh
	0x0686: {0xFB7A, 0xFB7B, 0xFB7C, 0xFB7D}, // tcheh
	0x0687: {0xFB7E, 0xFB7F, 0xFB80, 0xFB81}, // tcheheh
	0x0688: {0xFB88, 0xFB89, 0x0000, 0x0000}, // ddal
	0x068C: {0xFB84, 0xFB85, 0x0000, 0x0000}, // dahal
	0x068D: {0xFB82, 0xFB83, 0x0000, 0x0000}, // ddahal
	0x068E: {0xFB86, 0xFB87, 0x0000, 0x0000}, // dul
	0x0691: {0xFB8C, 0xFB8D, 0x0000, 0x0000}, // rreh
	0x0698: {0xFB8A, 0xFB8B, 0x0000, 0x0000}, // jeh
	0x06A4: {0xFB6A, 0xFB6B, 0xFB6C, 0xFB6D}, // veh
	0x06A6: {0xFB6E, 0xFB6F, 0xFB70, 0xFB71}, // peheh
	0x06A9: {0xFB8E, 0xFB8F, 0xFB90, 0xFB91}, // keheh
	0x06AD: {0xFBD3, 0xFBD4, 0xFBD5, 0xFBD6}, // ng
	0x06AF: {0xFB92, 0xFB93, 0xFB94, 0xFB95}, // gaf
	0x06B1: {0xFB9A, 0xFB9B, 0xFB9C, 0xFB9D}, // ngoeh
	0x06B3: {0xFB96, 0xFB97, 0xFB98, 0xFB99}, // gueh
	0x06BA: {0xFB9E, 0xFB9F, 0x0000, 0x0000}, // noon ghunna
	0x06BB: {0xFBA0, 0xFBA1, 0xFBA2, 0xFBA3}, // rnoon
	0x06BE: {0xFBAA, 0xFBAB, 0xFBAC, 0xFBAD}, // heh doachashmee
	0x06C0: {0xFBA4, 0xFBA5, 0x0000, 0x0000}, // heh with yeh above
	0x06C1: {0xFBA6, 0xFBA7, 0xFBA8, 0xFBA9}, // heh goal
	0x06C5: {0xFBE0, 0xFBE1, 0x0000, 0x0000}, // kirghiz oe
	0x06C6: {0xFBD9, 0xFBDA, 0x0000, 0x0000}, // oe
	0x06C7: {0xFBD7, 0xFBD8, 0x0000, 0x0000}, // u
	0x06C8: {0xFBDB, 0xFBDC, 0x0000, 0x0000}, // yu
	0x06C9: {0xFBE2, 0xFBE3, 0x0000, 0x0000}, // kirghiz yu
	0x06CB: {0xFBDE, 0xFBDF, 0x0000, 0x0000}, // ve
	0x06CC: {0xFBFC, 0xFBFD, 0xFBFE, 0xFBFF}, // farsi yeh
	0x06D0: {0xFBE4, 0xFBE5, 0xFBE6, 0xFBE7}, // e
	0x06D2: {0xFBAE, 0xFBAF, 0x0000, 0x0000}, // yeh barree
	0x06D3: {0xFBB0, 0xFBB1, 0x0000, 0x0000}, // yeh barree with hamza above
}

// lamAlef is lam followed by one of the alefs: one ligature, in its
// {isolated, final} form. A font is required to have these.
var lamAlef = map[rune][2]rune{
	0x0622: {0xFEF5, 0xFEF6},
	0x0623: {0xFEF7, 0xFEF8},
	0x0625: {0xFEF9, 0xFEFA},
	0x0627: {0xFEFB, 0xFEFC},
}

const (
	zwnj = 0x200C
	lrm  = 0x200E
	rlm  = 0x200F
)

func isMark(r rune) bool { return unicode.Is(unicode.Mn, r) }

func joinsNext(r rune) bool { f, ok := arabicForms[r]; return ok && f.ini != 0 }
func joinsPrev(r rune) bool { f, ok := arabicForms[r]; return ok && f.fin != 0 }

func isRTL(r rune) bool {
	switch {
	case r >= 0x0660 && r <= 0x0669, r >= 0x06F0 && r <= 0x06F9: // Arabic-Indic digits run LTR
		return false
	case r >= 0x0590 && r <= 0x08FF, r >= 0xFB1D && r <= 0xFDFF, r >= 0xFE70 && r <= 0xFEFF, r == zwnj:
		return true
	}
	return false
}

// HasRTL says whether s holds anything that reads right to left.
func HasRTL(s string) bool {
	for _, r := range s {
		if isRTL(r) {
			return true
		}
	}
	return false
}

func hasRTLRunes(rs []rune) bool {
	for _, r := range rs {
		if isRTL(r) {
			return true
		}
	}
	return false
}

// shapeRunes replaces the letters of the Arabic script with their
// contextual forms, and says for each rune it produces which rune of rs it
// came from. A zero-width joiner has done its work once the forms are
// chosen and is left out; so is the alef of a lam-alef ligature, whose
// column belongs to the ligature.
func shapeRunes(rs []rune) (out []rune, from []int) {
	prevBase := func(i int) rune {
		for j := i - 1; j >= 0; j-- {
			if !isMark(rs[j]) {
				return rs[j]
			}
		}
		return 0
	}
	nextBase := func(i int) (rune, int) {
		for j := i + 1; j < len(rs); j++ {
			if !isMark(rs[j]) {
				return rs[j], j
			}
		}
		return 0, -1
	}
	out, from = make([]rune, 0, len(rs)), make([]int, 0, len(rs))
	keep := func(r rune, at int) { out, from = append(out, r), append(from, at) }
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		f, ok := arabicForms[r]
		if !ok {
			if r != zwnj {
				keep(r, i)
			}
			continue
		}
		joinedBefore := joinsNext(prevBase(i)) && f.fin != 0
		next, ni := nextBase(i)
		if r == 0x0644 {
			if lig, ok := lamAlef[next]; ok {
				for j := i + 1; j < ni; j++ { // marks that sat between lam and alef
					keep(rs[j], j)
				}
				if joinedBefore {
					keep(lig[1], i)
				} else {
					keep(lig[0], i)
				}
				i = ni
				continue
			}
		}
		joinedAfter := f.ini != 0 && joinsPrev(next)
		switch {
		case joinedBefore && joinedAfter:
			keep(f.med, i)
		case joinedBefore:
			keep(f.fin, i)
		case joinedAfter:
			keep(f.ini, i)
		default:
			keep(f.iso, i)
		}
	}
	return out, from
}

var mirror = map[rune]rune{'(': ')', ')': '(', '[': ']', ']': '[', '{': '}', '}': '{', '<': '>', '>': '<', '«': '»', '»': '«'}

// Shaped is a line ready for the terminal.
type Shaped struct {
	Runes []rune // in display order, left to right
	From  []int  // From[j] is the rune of the text Runes[j] came from
	RTL   bool   // the paragraph reads right to left
}

// ParaRTL is the direction of a paragraph: what d asks for, or its first
// strong letter (the Unicode rules P2 and P3). Pass the whole paragraph,
// not one wrapped line of it, or its lines disagree about which margin
// they hang from.
func ParaRTL(s string, d Dir) bool {
	switch d {
	case DirLTR:
		return false
	case DirRTL:
		return true
	}
	for _, r := range s {
		p, _ := bidi.LookupRune(r)
		switch p.Class() {
		case bidi.L:
			return false
		case bidi.R, bidi.AL:
			return true
		}
	}
	return false
}

// dirRun is a stretch of one direction, in the order the text is written.
type dirRun struct {
	start, end int // runes [start, end)
	rtl        bool
}

// dirRuns splits rs into stretches of one direction with the Unicode
// bidirectional algorithm, which is what decides where the digits, the
// brackets and the punctuation between two scripts belong. A mark in front
// of the text fixes the paragraph direction, so a wrapped line keeps the
// direction of the paragraph it came from instead of guessing its own.
func dirRuns(rs []rune, rtl bool) []dirRun {
	whole := []dirRun{{0, len(rs), rtl}}
	if len(rs) == 0 {
		return nil
	}
	mark := rune(lrm)
	if rtl {
		mark = rlm
	}
	var p bidi.Paragraph
	if _, err := p.SetString(string(mark) + string(rs)); err != nil {
		return whole
	}
	o, err := p.Order()
	if err != nil || o.NumRuns() == 0 {
		return whole
	}
	var out []dirRun
	for i := 0; i < o.NumRuns(); i++ {
		r := o.Run(i)
		first, last := r.Pos()
		start, end := max(first-1, 0), last // [first, last] without the mark in front
		if end <= start {
			continue
		}
		out = append(out, dirRun{start: start, end: end, rtl: r.Direction() == bidi.RightToLeft})
	}
	if len(out) == 0 {
		return whole
	}
	return out
}

// ShapeLine lays rs out for the terminal: the letters joined, the
// right-to-left stretches in reading order, each stretch of the other
// direction left as it is inside them.
func ShapeLine(rs []rune, d Dir) Shaped {
	rtl := ParaRTL(string(rs), d)
	if mode == ModeOff || !hasRTLRunes(rs) {
		from := make([]int, len(rs))
		for i := range from {
			from[i] = i
		}
		return Shaped{Runes: slices.Clone(rs), From: from, RTL: rtl}
	}
	sh, from := shapeRunes(rs)
	runs := dirRuns(sh, rtl)
	if rtl {
		slices.Reverse(runs)
	}
	out, org := make([]rune, 0, len(sh)), make([]int, 0, len(sh))
	for _, rn := range runs {
		if !rn.rtl {
			for i := rn.start; i < rn.end; i++ {
				out, org = append(out, sh[i]), append(org, from[i])
			}
			continue
		}
		// Reversed letter by letter, but a combining mark stays in the
		// cell of the letter it sits on, so it must not be reversed away
		// from it.
		type cluster struct{ at, n int }
		var cs []cluster
		for i := rn.start; i < rn.end; i++ {
			if isMark(sh[i]) && len(cs) > 0 {
				cs[len(cs)-1].n++
				continue
			}
			cs = append(cs, cluster{at: i, n: 1})
		}
		for c := len(cs) - 1; c >= 0; c-- {
			for i := cs[c].at; i < cs[c].at+cs[c].n; i++ {
				r := sh[i]
				if m, ok := mirror[r]; ok && i == cs[c].at {
					r = m
				}
				out, org = append(out, r), append(org, from[i])
			}
		}
	}
	return Shaped{Runes: out, From: org, RTL: rtl}
}

// Line is a laid-out line: what to print, and which column every rune of
// the text ended up in.
type Line struct {
	Drawn string
	Width int   // the columns it takes, which is what to measure
	RTL   bool  // the paragraph reads right to left
	Cols  []int // Cols[i] is the column rune i of the text is drawn in
	At    []int // At[c] is the rune of the text drawn in column c, or -1
	From  []int // From[j] is the rune of the text the jth drawn rune came from, or -1
}

// Logical is the rune of the text drawn in column c, or -1 outside the
// line.
func (l Line) Logical(c int) int {
	if c < 0 || c >= len(l.At) {
		return -1
	}
	return l.At[c]
}

// Layout lays s out, taking its direction from its own first strong letter.
func Layout(s string) Line { return LayoutDir(s, DirAuto) }

// LayoutDir lays s out as part of a paragraph that reads in direction d.
func LayoutDir(s string, d Dir) Line {
	rs := []rune(s)
	sh := ShapeLine(rs, d)
	var b strings.Builder
	cols := make([]int, len(rs))
	for i := range cols {
		cols[i] = -1
	}
	at := make([]int, 0, len(rs))
	col := 0
	for j, r := range sh.Runes {
		b.WriteRune(r)
		w := runewidth.RuneWidth(r)
		k := sh.From[j]
		switch {
		case w == 0 && col > 0: // a mark shares the cell of its letter
			if cols[k] < 0 {
				cols[k] = col - 1
			}
		default:
			if cols[k] < 0 {
				cols[k] = col
			}
		}
		for range w {
			at = append(at, k)
		}
		col += w
	}
	// What was left out of the drawing (a joiner, the alef of a ligature)
	// is answered for by the cell beside it, so nothing maps nowhere.
	last := 0
	for i, c := range cols {
		if c < 0 {
			cols[i] = last
			continue
		}
		last = c
	}
	return Line{Drawn: b.String(), Width: col, RTL: sh.RTL, Cols: cols, At: at, From: sh.From}
}

// Fit lays s out and cuts it to at most w columns.
func Fit(s string, w int) Line { return FitDir(s, w, DirAuto) }

// FitDir lays s out in direction d and cuts it to at most w columns. The
// text is cut at its end, which in a right-to-left line is on the left, and
// the ellipsis goes on the side that was cut. The cut is made on the drawn
// width, not on the text's: joining takes two letters into one cell, so the
// text's own width says nothing about the columns it needs.
func FitDir(s string, w int, d Dir) Line {
	if w <= 0 {
		return Line{}
	}
	l := LayoutDir(s, d)
	if l.Width <= w {
		return l
	}
	rs := []rune(s)
	width := func(n int) int { return LayoutDir(string(rs[:n]), d).Width }
	lo, hi := 0, len(rs) // the most runes that fit beside the ellipsis
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if width(mid)+1 <= w {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	cut := LayoutDir(string(rs[:lo]), d)
	cut.RTL = l.RTL
	if cut.RTL {
		for i := range cut.Cols {
			cut.Cols[i]++
		}
		cut.At = append([]int{-1}, cut.At...)
		cut.From = append([]int{-1}, cut.From...)
		cut.Drawn = "…" + cut.Drawn
	} else {
		cut.At = append(cut.At, -1)
		cut.From = append(cut.From, -1)
		cut.Drawn += "…"
	}
	cut.Width++
	for i := len(cut.Cols); i < len(rs); i++ { // the runes that were cut
		cut.Cols = append(cut.Cols, -1)
	}
	return cut
}

// Visual is s shaped and in display order.
func Visual(s string) string {
	if !HasRTL(s) {
		return s
	}
	return Layout(s).Drawn
}
