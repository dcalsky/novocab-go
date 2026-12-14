// Package novocab estimates token counts without shipping a tokenizer vocabulary.
//
// It is a Go port of github.com/wdhwg001/novocab at commit
// 064026432bf5b96882b1e4c3933da0a1f1b9740f. The counting rules and coefficient
// summation order intentionally follow that reference implementation.
package novocab

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

const (
	// ReferenceCommit is the upstream novocab revision implemented by this package.
	ReferenceCommit = "064026432bf5b96882b1e4c3933da0a1f1b9740f"
	// UnicodeVersion is the category-table version used by BucketCounts.
	UnicodeVersion = "16.0.0"
)

// Generation selects a text tokenizer generation.
type Generation string

const (
	Claude       Generation = "claude"
	ClaudeLegacy Generation = "claude-legacy"
	O200K        Generation = "o200k"
	CL100K       Generation = "cl100k"
	Gemini       Generation = "gemini"
)

// Generations returns all supported text tokenizer generations.
func Generations() []Generation {
	return []Generation{Claude, ClaudeLegacy, O200K, CL100K, Gemini}
}

// MarkerNames returns the 20 Latin-word marker bucket names in Counts.Markers index order.
func MarkerNames() []string {
	out := make([]string, MarkerCount)
	copy(out, bucketNames[bMkStart:bHangNoSpace])
	return out
}

// Options controls Estimate and EstimateCounts. A zero Generation selects Claude.
type Options struct {
	Generation Generation
}

// ErrInvalidUTF8 is returned by strict entry points when input contains malformed UTF-8.
var ErrInvalidUTF8 = errors.New("novocab: text is not valid UTF-8")

// Counts holds all 62 raw counters produced by BucketCounts. Estimate prices
// CJKPunct at the CJK rate, yielding 61 priced coefficients per generation.
type Counts struct {
	WS, NL, WSChars, Indent          int64
	CJK, Kana, Hang                  int64
	CJKPunct, Fullwidth, CJKPunctStd int64
	CJKRuns, HangNoSpace             int64
	Mark, Num                        int64
	Cyr, Arb, ArbWords, Heb, Other   int64
	LatChars, LatAcc, LatOther       int64
	Caps                             int64
	Word2, Word35, Word68            int64
	LongChars                        int64
	Title2, Title35, Title68         int64
	TitleChars                       int64
	Acc68, Camel                     int64
	Emoji                            int64
	Punct, PunctWide                 int64
	PunctRun, PunctRun3              int64
	Underscore, Comma                int64
	Apostrophe, DashWide             int64
	Markers                          [MarkerCount]int64
}

// NamedCount is one stable, display-ready counter entry.
type NamedCount struct {
	Name  string
	Count int64
}

// Named returns all 62 counters in reference-implementation order.
func (c Counts) Named() []NamedCount {
	vals := c.byBucket()
	out := make([]NamedCount, len(bucketNames))
	for i, name := range bucketNames {
		out[i] = NamedCount{Name: name, Count: vals[i]}
	}
	return out
}

type runeRange struct{ lo, hi rune }

var (
	cjkRanges = []runeRange{
		{0x2E80, 0x2EFF}, {0x3040, 0x309F}, {0x30A0, 0x30FF}, {0x3100, 0x312F},
		{0x3130, 0x318F}, {0x31F0, 0x31FF}, {0x3400, 0x4DBF}, {0x4E00, 0x9FFF},
		{0xA000, 0xA4CF}, {0xAC00, 0xD7AF}, {0xF900, 0xFAFF}, {0x20000, 0x2FA1F},
	}
	kanaRanges     = []runeRange{{0x3040, 0x30FF}, {0x31F0, 0x31FF}}
	hangRanges     = []runeRange{{0x3130, 0x318F}, {0xAC00, 0xD7AF}}
	cjkPunctRanges = []runeRange{{0x3000, 0x303F}, {0xFE30, 0xFE4F}, {0xFF00, 0xFFEF}}
	cyrillicRanges = []runeRange{{0x0400, 0x052F}, {0x2DE0, 0x2DFF}, {0xA640, 0xA69F}}
	arabicRanges   = []runeRange{
		{0x0600, 0x06FF}, {0x0750, 0x077F}, {0x08A0, 0x08FF},
		{0xFB50, 0xFDFF}, {0xFE70, 0xFEFF},
	}
	hebrewRanges        = []runeRange{{0x0590, 0x05FF}, {0xFB1D, 0xFB4F}}
	greekRanges         = []runeRange{{0x0370, 0x03FF}, {0x1F00, 0x1FFF}}
	thaiRanges          = []runeRange{{0x0E00, 0x0E7F}}
	devanagariRanges    = []runeRange{{0x0900, 0x097F}, {0xA8E0, 0xA8FF}}
	latinAccentedRanges = []runeRange{
		{0x00C0, 0x00FF}, {0x0100, 0x017F}, {0x0180, 0x024F}, {0x1E00, 0x1EFF},
	}
	symbolRanges = []runeRange{
		{0x2190, 0x21FF}, {0x2200, 0x22FF}, {0x2300, 0x23FF}, {0x2460, 0x24FF},
		{0x2500, 0x25FF}, {0x2600, 0x27BF}, {0x2900, 0x297F}, {0x2B00, 0x2BFF},
	}
	emojiRanges     = []runeRange{{0x1F000, 0x1FAFF}}
	variationRanges = []runeRange{{0xFE00, 0xFE0F}, {0xE0100, 0xE01EF}}
	spaceRanges     = []runeRange{
		{0x0009, 0x000D}, {0x0020, 0x0020}, {0x0085, 0x0085}, {0x00A0, 0x00A0},
		{0x1680, 0x1680}, {0x2000, 0x200A}, {0x2028, 0x2029}, {0x202F, 0x202F},
		{0x205F, 0x205F}, {0x3000, 0x3000},
	}
	digitRanges = []runeRange{{0x0030, 0x0039}, {0x0660, 0x0669}, {0x06F0, 0x06F9}}
)

func inRanges(r rune, ranges []runeRange) bool {
	for _, rr := range ranges {
		if rr.lo <= r && r <= rr.hi {
			return true
		}
	}
	return false
}

func inSortedRanges(r rune, ranges []runeRange) bool {
	low, high := 0, len(ranges)
	for low < high {
		mid := int(uint(low+high) >> 1)
		rr := ranges[mid]
		switch {
		case r < rr.lo:
			high = mid
		case r > rr.hi:
			low = mid + 1
		default:
			return true
		}
	}
	return false
}

type script uint8

const (
	scriptLatin script = iota
	scriptCJK
	scriptCJKPunct
	scriptCyrillic
	scriptGreek
	scriptArabic
	scriptHebrew
	scriptThai
	scriptDevanagari
)

func scriptOf(r rune) script {
	if r < utf8.RuneSelf {
		return scriptLatin
	}
	switch {
	case inRanges(r, cjkRanges):
		return scriptCJK
	case inRanges(r, cjkPunctRanges):
		return scriptCJKPunct
	case inRanges(r, cyrillicRanges):
		return scriptCyrillic
	case inRanges(r, greekRanges):
		return scriptGreek
	case inRanges(r, arabicRanges):
		return scriptArabic
	case inRanges(r, hebrewRanges):
		return scriptHebrew
	case inRanges(r, thaiRanges):
		return scriptThai
	case inRanges(r, devanagariRanges):
		return scriptDevanagari
	default:
		return scriptLatin
	}
}

func isASCIILetter(b byte) bool {
	b |= 'a' - 'A'
	return b >= 'a' && b <= 'z'
}

func isCased(r rune) bool {
	if r < utf8.RuneSelf {
		return isASCIILetter(byte(r))
	}
	return inSortedRanges(r, unicode16Cased)
}

func isLetter(r rune) bool {
	if r < utf8.RuneSelf {
		return isASCIILetter(byte(r))
	}
	return inSortedRanges(r, unicode16Letter)
}

func isUpper(r rune) bool {
	if r < utf8.RuneSelf {
		return r >= 'A' && r <= 'Z'
	}
	return inSortedRanges(r, unicode16Upper)
}

func isMark(r rune) bool {
	return r >= utf8.RuneSelf && inSortedRanges(r, unicode16NonspacingMark)
}

func isSpace(r rune) bool {
	if r < utf8.RuneSelf {
		return r == ' ' || r >= '\t' && r <= '\r'
	}
	return inRanges(r, spaceRanges)
}

func isHorizontalSpace(r rune) bool {
	if r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == 0x85 || r == 0x2028 || r == 0x2029 {
		return false
	}
	return isSpace(r)
}

func isDigit(r rune) bool {
	if r < utf8.RuneSelf {
		return r >= '0' && r <= '9'
	}
	return inRanges(r, digitRanges)
}

func isPunctRun(r rune) bool {
	return r >= 0x21 && r <= 0x26 || r >= 0x28 && r <= 0x2F ||
		r >= 0x3A && r <= 0x40 || r >= 0x5B && r <= 0x60 ||
		r >= 0x7B && r <= 0x7E
}

func isEmojiLike(r rune) bool {
	if r < utf8.RuneSelf {
		return false
	}
	return r == 0x200D || inRanges(r, variationRanges) || inRanges(r, emojiRanges) || inRanges(r, symbolRanges)
}

// BucketCounts performs one left-to-right pass over Unicode code points.
//
// Malformed UTF-8 sequences are replaced with U+FFFD before counting. Use
// BucketCountsStrict when malformed input must be rejected instead.
func BucketCounts(text string) (Counts, error) {
	return bucketCounts(text, false)
}

// BucketCountsStrict performs one left-to-right pass over Unicode code points,
// rejecting malformed UTF-8 with ErrInvalidUTF8.
func BucketCountsStrict(text string) (Counts, error) {
	return bucketCounts(text, true)
}

func bucketCounts(text string, strictUTF8 bool) (Counts, error) {
	if !utf8.ValidString(text) {
		if strictUTF8 {
			return Counts{}, ErrInvalidUTF8
		}
		text = strings.ToValidUTF8(text, "\uFFFD")
	}
	var c Counts
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case isSpace(r):
			i = scanSpace(text, i, &c)
		case scriptOf(r) == scriptCJK || scriptOf(r) == scriptCJKPunct:
			i = scanCJK(text, i, &c)
		case isMark(r):
			c.Mark++
			i += size
		case isDigit(r):
			i = scanDigits(text, i, &c)
		case isLetter(r):
			i = scanWord(text, i, scriptOf(r), &c)
		case isEmojiLike(r):
			c.Emoji++
			i += size
		case isPunctRun(r):
			i = scanPunctRun(text, i, &c)
		default:
			countOtherPunct(r, &c)
			i += size
		}
	}
	return c, nil
}

func scanSpace(text string, start int, c *Counts) int {
	var chars int64
	sawNL, afterNL := false, false
	i := start
	for i < len(text) {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !isSpace(r) {
			break
		}
		if r == '\n' {
			c.NL++
			sawNL, afterNL = true, false
		} else if sawNL {
			afterNL = true
		}
		chars++
		i += size
	}
	c.WS++
	c.WSChars += chars
	if afterNL {
		c.Indent++
	}
	return i
}

func scanCJK(text string, start int, c *Counts) int {
	prev := rune(-1)
	if start > 0 {
		prev, _ = utf8.DecodeLastRuneInString(text[:start])
	}
	i := start
	for i < len(text) {
		r, size := utf8.DecodeRuneInString(text[i:])
		if isSpace(r) {
			break
		}
		switch scriptOf(r) {
		case scriptCJK:
			switch {
			case inRanges(r, kanaRanges):
				c.Kana++
			case inRanges(r, hangRanges):
				c.Hang++
				if !inRanges(prev, hangRanges) && !isHorizontalSpace(prev) {
					c.HangNoSpace++
				}
			default:
				c.CJK++
			}
		case scriptCJKPunct:
			c.CJKPunct++
			if r >= 0xFF00 && r <= 0xFFEF {
				c.Fullwidth++
			} else if r >= 0x3000 && r <= 0x303F {
				c.CJKPunctStd++
			}
		default:
			c.CJKRuns++
			return i
		}
		prev = r
		i += size
	}
	c.CJKRuns++
	return i
}

func scanDigits(text string, start int, c *Counts) int {
	var length int64
	i := start
	for i < len(text) {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !isDigit(r) {
			break
		}
		length++
		i += size
	}
	c.Num += (length + 2) / 3
	return i
}

func scanWord(text string, start int, sc script, c *Counts) int {
	i := start
	var length int64
	for i < len(text) {
		if sc == scriptLatin && text[i] < utf8.RuneSelf {
			if !isASCIILetter(text[i]) {
				break
			}
			length++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if !isLetter(r) || scriptOf(r) != sc || sc == scriptLatin && r >= 0x2000 {
			break
		}
		length++
		i += size
	}
	if i == start {
		_, size := utf8.DecodeRuneInString(text[start:])
		c.Punct++
		c.PunctWide++
		return start + size
	}
	switch sc {
	case scriptCyrillic:
		c.Cyr += length
	case scriptArabic:
		c.Arb += length
		c.ArbWords++
	case scriptHebrew:
		c.Heb += length
	case scriptGreek, scriptThai, scriptDevanagari:
		c.Other += length
	default:
		countLatinWord(text[start:i], c)
	}
	return i
}

func countLatinWord(word string, c *Counts) {
	var stackBuf [64]byte
	folded := append(stackBuf[:0], '^')

	var length, acc, cased, upper, camel int64
	firstUpper, prevCased, prevUpper := false, false, false

	for pos := 0; pos < len(word); {
		var rCased, rUpper bool
		var fb byte
		if b := word[pos]; b < utf8.RuneSelf {
			rCased = true
			rUpper = b >= 'A' && b <= 'Z'
			fb = b | ('a' - 'A')
			pos++
		} else {
			r, size := utf8.DecodeRuneInString(word[pos:])
			rCased, rUpper = isCased(r), isUpper(r)
			if inRanges(r, latinAccentedRanges) {
				acc++
			} else if r >= 0x0250 {
				c.LatOther++
			}
			fb = '#'
			pos += size
		}
		if length == 0 {
			firstUpper = rUpper
		} else if rUpper && prevCased && !prevUpper {
			camel++
		}
		if rCased {
			cased++
			if rUpper {
				upper++
			}
		}
		folded = append(folded, fb)
		prevCased, prevUpper = rCased, rUpper
		length++
	}
	folded = append(folded, '$')

	c.LatAcc += acc
	c.LatChars += length
	for idx, m := range markers {
		if length >= m.minLen && (!m.plain || acc == 0) && bytes.Contains(folded, m.pat) {
			c.Markers[idx]++
		}
	}

	if length >= 2 && cased > 0 && cased == upper {
		c.Caps += length
		return
	}
	countLatinShape(length, firstUpper, acc > 0, c)
	c.Camel += camel
}

func countLatinShape(length int64, title, hasAcc bool, c *Counts) {
	switch {
	case length <= 2:
		c.Word2++
		if title {
			c.Title2++
		}
	case length <= 5:
		c.Word35++
		if title {
			c.Title35++
		}
	case length <= 8:
		c.Word68++
		if title {
			c.Title68++
		}
		if hasAcc {
			c.Acc68++
		}
	default:
		c.LongChars += length
		if title {
			c.TitleChars += length
		}
	}
}

func scanPunctRun(text string, start int, c *Counts) int {
	var length int64
	i := start
	for i < len(text) {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !isPunctRun(r) {
			break
		}
		c.Punct++
		switch r {
		case '_':
			c.Underscore++
		case ',':
			c.Comma++
		}
		length++
		i += size
	}
	c.PunctRun++
	if length >= 3 {
		c.PunctRun3++
	}
	return i
}

func countOtherPunct(r rune, c *Counts) {
	c.Punct++
	if r >= utf8.RuneSelf {
		c.PunctWide++
		if r >= 0x2010 && r <= 0x2015 {
			c.DashWide++
		}
	} else if r == '\'' {
		c.Apostrophe++
	}
}

func resolveCoefficients(opts Options) ([pricedCount]float64, error) {
	gen := opts.Generation
	if gen == "" {
		gen = Claude
	}
	coef, ok := coefficients[gen]
	if !ok {
		return [pricedCount]float64{}, fmt.Errorf("novocab: unknown generation %q", gen)
	}
	return coef, nil
}

func estimateCounts(c Counts, coef [pricedCount]float64) int64 {
	if c == (Counts{}) {
		return 0
	}
	vals := c.byBucket()
	var total float64
	for i, w := range coef {
		b := priceOrder[i]
		n := vals[b]
		switch b {
		case bPunct:
			n -= vals[bPunctWide]
		case bCJK:
			n += vals[bCJKPunct]
		}
		total += float64(w * float64(n))
	}
	return max(int64(1), int64(math.RoundToEven(total)))
}

// EstimateCounts returns an estimated token count from counters previously
// produced by BucketCounts. It avoids rescanning text when evaluating multiple
// generations or when callers also need the raw counters.
func EstimateCounts(c Counts, opts Options) (int64, error) {
	coef, err := resolveCoefficients(opts)
	if err != nil {
		return 0, err
	}
	return estimateCounts(c, coef), nil
}

// Estimate returns an estimated token count for text.
//
// Malformed UTF-8 sequences are replaced with U+FFFD before counting. Use
// EstimateStrict when malformed input must be rejected instead.
func Estimate(text string, opts Options) (int64, error) {
	return estimate(text, opts, false)
}

// EstimateStrict returns an estimated token count for text, rejecting malformed
// UTF-8 with ErrInvalidUTF8.
func EstimateStrict(text string, opts Options) (int64, error) {
	return estimate(text, opts, true)
}

func estimate(text string, opts Options, strictUTF8 bool) (int64, error) {
	if text == "" {
		return 0, nil
	}
	coef, err := resolveCoefficients(opts)
	if err != nil {
		return 0, err
	}
	c, err := bucketCounts(text, strictUTF8)
	if err != nil {
		return 0, err
	}
	return estimateCounts(c, coef), nil
}
