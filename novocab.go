// Package novocab estimates token counts without shipping a tokenizer vocabulary.
//
// It is a Go port of github.com/wdhwg001/novocab at commit
// 3fc5d196045ea8d742d0db4148d1b08e5fa76fad. The counting rules and coefficient
// order intentionally follow that reference implementation.
package novocab

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

const (
	// ReferenceCommit is the upstream novocab revision implemented by this package.
	ReferenceCommit = "3fc5d196045ea8d742d0db4148d1b08e5fa76fad"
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

// Profile selects the fitted coefficient set.
type Profile string

const (
	DefaultProfile      Profile = "default"
	MultilingualProfile Profile = "multilingual"
)

// Profiles returns all supported coefficient profiles.
func Profiles() []Profile {
	return []Profile{DefaultProfile, MultilingualProfile}
}

// Options controls Estimate. Zero values select Claude and DefaultProfile.
type Options struct {
	Generation    Generation
	Profile       Profile
	SplitCJKPunct bool
}

var ErrInvalidUTF8 = errors.New("novocab: text is not valid UTF-8")

// Counts contains all internal counters. The default estimate uses 22 fields;
// MultilingualProfile additionally prices LatMark, and SplitCJKPunct separately
// prices CJKPunct.
type Counts struct {
	WS, NL                       int64
	CJK, Kana, Hang, CJKPunct    int64
	Num, Caps                    int64
	Punct, PunctWide, PunctRun   int64
	Emoji                        int64
	Word2, Word35, Word68        int64
	LongChars, Camel, Mark       int64
	Cyr, LatAcc, Arb, Heb, Other int64
	LatMark                      int64
}

// NamedCount is one stable, display-ready counter entry.
type NamedCount struct {
	Name  string
	Count int64
}

// Named returns all counters in reference-implementation order.
func (c Counts) Named() []NamedCount {
	return []NamedCount{
		{"ws", c.WS}, {"nl", c.NL}, {"cjk", c.CJK}, {"kana", c.Kana},
		{"hang", c.Hang}, {"cjkPunct", c.CJKPunct}, {"num", c.Num},
		{"caps", c.Caps}, {"punct", c.Punct}, {"punctWide", c.PunctWide},
		{"punctRun", c.PunctRun}, {"emoji", c.Emoji}, {"word2", c.Word2},
		{"word35", c.Word35}, {"word68", c.Word68}, {"longChars", c.LongChars},
		{"camel", c.Camel}, {"mark", c.Mark}, {"cyr", c.Cyr},
		{"latacc", c.LatAcc}, {"arb", c.Arb}, {"heb", c.Heb},
		{"other", c.Other}, {"latMark", c.LatMark},
	}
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

func isCased(r rune) bool {
	if r < utf8.RuneSelf {
		r |= 'a' - 'A'
		return r >= 'a' && r <= 'z'
	}
	return inSortedRanges(r, unicode16Cased)
}

func isLetter(r rune) bool {
	if r < utf8.RuneSelf {
		r |= 'a' - 'A'
		return r >= 'a' && r <= 'z'
	}
	return inSortedRanges(r, unicode16Letter)
}

func isUpper(r rune) bool {
	if r < utf8.RuneSelf {
		return r >= 'A' && r <= 'Z'
	}
	return inSortedRanges(r, unicode16Upper)
}

func isSpace(r rune) bool {
	if r < utf8.RuneSelf {
		return r == ' ' || r >= '\t' && r <= '\r'
	}
	return inRanges(r, spaceRanges)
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

func foldASCII(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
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
		if isSpace(r) {
			j := i
			for j < len(text) {
				q, qsize := utf8.DecodeRuneInString(text[j:])
				if !isSpace(q) {
					break
				}
				if q == '\n' {
					c.NL++
				}
				j += qsize
			}
			c.WS++
			i = j
			continue
		}

		sc := scriptOf(r)
		if sc == scriptCJK {
			switch {
			case inRanges(r, kanaRanges):
				c.Kana++
			case inRanges(r, hangRanges):
				c.Hang++
			default:
				c.CJK++
			}
			i += size
			continue
		}
		if sc == scriptCJKPunct {
			c.CJKPunct++
			i += size
			continue
		}
		if r >= utf8.RuneSelf && inSortedRanges(r, unicode16NonspacingMark) {
			c.Mark++
			i += size
			continue
		}
		if isDigit(r) {
			j := i
			length := 0
			for j < len(text) {
				q, qsize := utf8.DecodeRuneInString(text[j:])
				if !isDigit(q) {
					break
				}
				length++
				j += qsize
			}
			c.Num += int64((length + 2) / 3)
			i = j
			continue
		}
		if isLetter(r) {
			j := i
			var length int64
			asciiWord := true
			for j < len(text) {
				if sc == scriptLatin && text[j] < utf8.RuneSelf {
					ch := text[j]
					if (ch < 'A' || ch > 'Z') && (ch < 'a' || ch > 'z') {
						break
					}
					length++
					j++
					continue
				}
				q, qsize := utf8.DecodeRuneInString(text[j:])
				if !isLetter(q) || scriptOf(q) != sc || sc == scriptLatin && q >= 0x2000 {
					break
				}
				asciiWord = asciiWord && q < utf8.RuneSelf
				length++
				j += qsize
			}
			if j == i {
				c.Punct++
				c.PunctWide++
				i += size
				continue
			}
			switch sc {
			case scriptCyrillic:
				c.Cyr += length
			case scriptArabic:
				c.Arb += length
			case scriptHebrew:
				c.Heb += length
			case scriptGreek, scriptThai, scriptDevanagari:
				c.Other += length
			default:
				if asciiWord {
					countASCIIWord(text[i:j], &c)
				} else {
					countLatinWord(text[i:j], &c)
				}
			}
			i = j
			continue
		}
		if isEmojiLike(r) {
			c.Emoji++
			i += size
			continue
		}
		if isPunctRun(r) {
			j := i
			for j < len(text) {
				q, qsize := utf8.DecodeRuneInString(text[j:])
				if !isPunctRun(q) {
					break
				}
				c.Punct++
				j += qsize
			}
			c.PunctRun++
			i = j
			continue
		}
		c.Punct++
		if r >= 128 {
			c.PunctWide++
		}
		i += size
	}
	return c, nil
}

func countASCIIWord(word string, c *Counts) {
	upper := 0
	hasEI := false
	var prevLower byte
	prevUpper := false
	var camel int64
	for i := range len(word) {
		ch := word[i]
		lower := ch
		isUpper := ch >= 'A' && ch <= 'Z'
		if isUpper {
			lower += 'a' - 'A'
			upper++
			if i > 0 && !prevUpper {
				camel++
			}
		}
		if i > 0 && prevLower == 'e' && lower == 'i' {
			hasEI = true
		}
		prevLower, prevUpper = lower, isUpper
	}
	length := len(word)
	if length >= 6 && hasEI {
		c.LatMark++
	}
	if length >= 6 && (word[0] == 'k' || word[0] == 'K') {
		c.LatMark++
	}
	last := word[length-1]
	if last >= 'A' && last <= 'Z' {
		last += 'a' - 'A'
	}
	if length >= 5 && last == 'a' {
		c.LatMark++
	}
	if length >= 5 && last == 'i' {
		c.LatMark++
	}
	if length >= 6 {
		secondLast := word[length-2]
		if secondLast >= 'A' && secondLast <= 'Z' {
			secondLast += 'a' - 'A'
		}
		if secondLast == 'e' && last == 'n' {
			c.LatMark++
		}
	}
	if length >= 2 && upper == length {
		c.Caps += int64(length)
		return
	}
	countWordLength(length, c)
	c.Camel += camel
}

func countWordLength(length int, c *Counts) {
	switch length {
	case 1, 2:
		c.Word2++
	case 3, 4, 5:
		c.Word35++
	case 6, 7, 8:
		c.Word68++
	default:
		c.LongChars += int64(length)
	}
}

func countLatinWord(word string, c *Counts) {
	var first, secondLast, last, prev rune
	length, cased, upper := 0, 0, 0
	hashR, hasEI := false, false
	prevCased, prevUpper := false, false
	var camel int64
	for _, r := range word {
		rCased, rUpper := isCased(r), isUpper(r)
		if length == 0 {
			first = r
		} else {
			a, b := foldASCII(prev), foldASCII(r)
			if b == 'r' && !(a >= 'a' && a <= 'z') {
				hashR = true
			}
			if a == 'e' && b == 'i' {
				hasEI = true
			}
			if rUpper && prevCased && !prevUpper {
				camel++
			}
		}
		if r >= utf8.RuneSelf && inRanges(r, latinAccentedRanges) {
			c.LatAcc++
		}
		if rCased {
			cased++
			if rUpper {
				upper++
			}
		}
		secondLast, last, prev = last, r, r
		prevCased, prevUpper = rCased, rUpper
		length++
	}
	last = foldASCII(last)
	if hashR {
		c.LatMark++
	}
	if length >= 6 && hasEI {
		c.LatMark++
	}
	if length >= 6 && foldASCII(first) == 'k' {
		c.LatMark++
	}
	if length >= 5 && last == 'a' {
		c.LatMark++
	}
	if length >= 5 && last == 'i' {
		c.LatMark++
	}
	if length >= 6 && foldASCII(secondLast) == 'e' && last == 'n' {
		c.LatMark++
	}

	if length >= 2 && cased > 0 && cased == upper {
		c.Caps += int64(length)
		return
	}
	countWordLength(length, c)
	c.Camel += camel
}

type coefficients struct {
	ws, nl, cjk, kana, hang, num, caps, punct, punctWide, punctRun, emoji float64
	word2, word35, word68, longChars, camel, mark                         float64
	cyr, latAcc, arb, heb, other, latMark                                 float64
}

var defaultCoefficients = map[Generation]coefficients{
	Claude:       {0.15082, 0.88951, 1.14050, 0.81266, 1.33051, 1.64130, 0.88050, 0.30109, 0.30750, 0.94150, 5.67236, 0.42890, 1.25169, 2.06196, 0.32142, 1.81557, 1.71751, 0.37246, 1.09752, 0.73599, 0.77411, 0.72418, 0},
	ClaudeLegacy: {0.21966, 1.09437, 1.13777, 0.81275, 1.31089, 1.57510, 0.39795, 0.13921, 0.24288, 0.97765, 4.88216, 0.38281, 0.92090, 1.09653, 0.11396, 1.84319, 1.73718, 0.36422, 1.12890, 0.72180, 0.76283, 0.71339, 0},
	O200K:        {0.20807, 0.87552, 0.85869, 0.78964, 0.73488, 1.27501, 0.17197, 0.10887, 0, 0.63549, 3.90532, 0.91323, 0.88736, 0.82891, 0.14146, 0.90845, 0.63148, 0.24104, 0.11085, 0.32115, 0.41437, 0.37851, 0},
	CL100K:       {0.26741, 0.98286, 1.29798, 1.03003, 1.23908, 0.84841, 0.17286, 0.15759, 1.68743, 0.56427, 2.47126, 1.11275, 0.81344, 0.59397, 0.15955, 0.37484, 1.03969, 0.47875, 0.97388, 0.76789, 1.12564, 0.99794, 0},
	Gemini:       {0.05273, 1.42431, 0.70727, 0.46900, 0.70079, 2.04923, 0.25771, 0.11437, 0.07056, 0.87915, 3.58867, 0.85964, 0.89277, 1.29285, 0.09807, 1.15128, 0.20149, 0.24213, 0.09373, 0.37441, 0.51904, 0.40764, 0},
}

var multilingualCoefficients = map[Generation]coefficients{
	Claude:       {0.15082, 0.88951, 1.14310, 0.81086, 1.33073, 1.52637, 0.82205, 0.30109, 0.30750, 0.94150, 5.67236, 0.73601, 1.34254, 1.82737, 0.34596, 0.98601, 1.71420, 0.37274, 0.92756, 0.73575, 0.77437, 0.72405, 3.43702},
	ClaudeLegacy: {0.21966, 1.09437, 1.13996, 0.81084, 1.31086, 1.47540, 0.38407, 0.13921, 0.24288, 0.97765, 4.88216, 0.59266, 0.84269, 0.98384, 0.17420, 1.05661, 1.73205, 0.36438, 1.11371, 0.72164, 0.76303, 0.71322, 2.70713},
	O200K:        {0.20807, 0.87552, 0.85058, 0.79129, 0.73318, 1.49297, 0.15776, 0.10887, 0, 0.63549, 3.90532, 0.50323, 0.36867, 1.69633, 0.18338, 0.61205, 0.62055, 0.23960, 0.54693, 0.32059, 0.41248, 0.37746, 1.30142},
	CL100K:       {0.26741, 0.98286, 1.29043, 1.03156, 1.23761, 1.05524, 0.13703, 0.15759, 1.68743, 0.56427, 2.47126, 0.67849, 0.44266, 1.30123, 0.19689, 0, 1.02896, 0.47736, 1.30033, 0.76736, 1.12379, 0.99686, 2.10752},
	Gemini:       {0.05273, 1.42431, 0.70238, 0.46972, 0.69969, 2.15797, 0.21536, 0.11437, 0.07056, 0.87915, 3.58867, 0.70466, 0.43391, 1.96863, 0.15664, 0.64534, 0.19169, 0.24137, 0.44270, 0.37394, 0.51788, 0.40679, 1.33791},
}

type cjkPunctCoefficients struct{ cjk, punct float64 }

var splitCJKCoefficients = map[Generation]cjkPunctCoefficients{
	Claude: {1.00494, 2.56856}, ClaudeLegacy: {1.01816, 2.39782},
	O200K: {0.76445, 1.84569}, CL100K: {1.23216, 1.99136}, Gemini: {0.56341, 2.22289},
}

func resolveCoefficients(opts Options) (Options, coefficients, error) {
	if opts.Generation == "" {
		opts.Generation = Claude
	}
	if opts.Profile == "" {
		opts.Profile = DefaultProfile
	}
	var table map[Generation]coefficients
	switch opts.Profile {
	case DefaultProfile:
		table = defaultCoefficients
	case MultilingualProfile:
		table = multilingualCoefficients
	default:
		return Options{}, coefficients{}, fmt.Errorf("novocab: unknown profile %q", opts.Profile)
	}
	coef, ok := table[opts.Generation]
	if !ok {
		return Options{}, coefficients{}, fmt.Errorf("novocab: unknown generation %q", opts.Generation)
	}
	return opts, coef, nil
}

func estimateCounts(c Counts, opts Options, coef coefficients) int64 {
	if c == (Counts{}) {
		return 0
	}
	total := coef.ws*float64(c.WS) + coef.nl*float64(c.NL) +
		coef.kana*float64(c.Kana) + coef.hang*float64(c.Hang) +
		coef.num*float64(c.Num) + coef.caps*float64(c.Caps) +
		coef.punct*float64(c.Punct-c.PunctWide) + coef.punctWide*float64(c.PunctWide) +
		coef.punctRun*float64(c.PunctRun) + coef.emoji*float64(c.Emoji) +
		coef.word2*float64(c.Word2) + coef.word35*float64(c.Word35) +
		coef.word68*float64(c.Word68) + coef.longChars*float64(c.LongChars) +
		coef.camel*float64(c.Camel) + coef.mark*float64(c.Mark) +
		coef.cyr*float64(c.Cyr) + coef.latAcc*float64(c.LatAcc) +
		coef.arb*float64(c.Arb) + coef.heb*float64(c.Heb) +
		coef.other*float64(c.Other) + coef.latMark*float64(c.LatMark)
	if opts.SplitCJKPunct {
		s := splitCJKCoefficients[opts.Generation]
		total += s.cjk*float64(c.CJK) + s.punct*float64(c.CJKPunct)
	} else {
		total += coef.cjk * float64(c.CJK+c.CJKPunct)
	}
	return max(int64(1), int64(math.RoundToEven(total)))
}

// EstimateCounts returns an estimated token count from counters previously
// produced by BucketCounts. It avoids rescanning text when evaluating multiple
// generations or when callers also need the raw counters.
func EstimateCounts(c Counts, opts Options) (int64, error) {
	opts, coef, err := resolveCoefficients(opts)
	if err != nil {
		return 0, err
	}
	return estimateCounts(c, opts, coef), nil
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
	opts, coef, err := resolveCoefficients(opts)
	if err != nil {
		return 0, err
	}
	c, err := bucketCounts(text, strictUTF8)
	if err != nil {
		return 0, err
	}
	return estimateCounts(c, opts, coef), nil
}
