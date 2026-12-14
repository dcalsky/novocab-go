package novocab

type bucket uint8

const (
	bWS bucket = iota
	bNL
	bCJK
	bKana
	bHang
	bCJKPunct
	bNum
	bCaps
	bPunct
	bPunctWide
	bPunctRun
	bEmoji
	bWord2
	bWord35
	bWord68
	bLongChars
	bCamel
	bMark
	bCyr
	bLatAcc
	bArb
	bHeb
	bOther
	bTitle2
	bTitle35
	bTitle68
	bTitleChars
	bAcc68
	bLatChars
	bLatOther
	bIndent
	bWSChars
	bCJKRuns
	bFullwidth
	bCJKPunctStd
	bPunctRun3
	bUnderscore
	bComma
	bApostrophe
	bDashWide
	bArbWords
	bMkCaretKGe5
	bMkIK
	bMkAKGe5
	bMkIDollarGe6
	bMkEK
	bMkADollarPlain
	bMkKO
	bMkIDollarGe5Plain
	bMkEnDollar
	bMkHashS
	bMkHashLGe5Plain
	bMkAA
	bMkADollarGe5Plain
	bMkCaretSA
	bMkNEGe5
	bMkCaretKAGe6Plain
	bMkRZ
	bMkARGe6Plain
	bMkZSPlain
	bMkSZPlain
	bHangNoSpace
	bucketCount
)

const (
	bMkStart    = bMkCaretKGe5
	pricedCount = int(bucketCount) - 1
)

// MarkerCount is the number of Latin-word letter markers in Counts.Markers.
const MarkerCount = int(bHangNoSpace - bMkStart)

var bucketNames = [bucketCount]string{
	bWS:                "ws",
	bNL:                "nl",
	bCJK:               "cjk",
	bKana:              "kana",
	bHang:              "hang",
	bCJKPunct:          "cjkPunct",
	bNum:               "num",
	bCaps:              "caps",
	bPunct:             "punct",
	bPunctWide:         "punctWide",
	bPunctRun:          "punctRun",
	bEmoji:             "emoji",
	bWord2:             "word2",
	bWord35:            "word35",
	bWord68:            "word68",
	bLongChars:         "longChars",
	bCamel:             "camel",
	bMark:              "mark",
	bCyr:               "cyr",
	bLatAcc:            "latacc",
	bArb:               "arb",
	bHeb:               "heb",
	bOther:             "other",
	bTitle2:            "title2",
	bTitle35:           "title35",
	bTitle68:           "title68",
	bTitleChars:        "titleChars",
	bAcc68:             "acc68",
	bLatChars:          "latChars",
	bLatOther:          "latOther",
	bIndent:            "indent",
	bWSChars:           "wsChars",
	bCJKRuns:           "cjkRuns",
	bFullwidth:         "fullwidth",
	bCJKPunctStd:       "cjkPunctStd",
	bPunctRun3:         "punctRun3",
	bUnderscore:        "underscore",
	bComma:             "comma",
	bApostrophe:        "apostrophe",
	bDashWide:          "dashWide",
	bArbWords:          "arbWords",
	bMkCaretKGe5:       "mk:^k:ge5",
	bMkIK:              "mk:ik",
	bMkAKGe5:           "mk:ak:ge5",
	bMkIDollarGe6:      "mk:i$:ge6",
	bMkEK:              "mk:ek",
	bMkADollarPlain:    "mk:a$:plain",
	bMkKO:              "mk:ko",
	bMkIDollarGe5Plain: "mk:i$:ge5:plain",
	bMkEnDollar:        "mk:en$",
	bMkHashS:           "mk:#s",
	bMkHashLGe5Plain:   "mk:#l:ge5:plain",
	bMkAA:              "mk:aa",
	bMkADollarGe5Plain: "mk:a$:ge5:plain",
	bMkCaretSA:         "mk:^sa",
	bMkNEGe5:           "mk:ne:ge5",
	bMkCaretKAGe6Plain: "mk:^ka:ge6:plain",
	bMkRZ:              "mk:rz",
	bMkARGe6Plain:      "mk:ar:ge6:plain",
	bMkZSPlain:         "mk:zs:plain",
	bMkSZPlain:         "mk:sz:plain",
	bHangNoSpace:       "hangNoSpace",
}

type markerSpec struct {
	pat    []byte
	minLen int64
	plain  bool
}

var markers = [MarkerCount]markerSpec{
	{[]byte("^k"), 5, false},
	{[]byte("ik"), 1, false},
	{[]byte("ak"), 5, false},
	{[]byte("i$"), 6, false},
	{[]byte("ek"), 1, false},
	{[]byte("a$"), 1, true},
	{[]byte("ko"), 1, false},
	{[]byte("i$"), 5, true},
	{[]byte("en$"), 1, false},
	{[]byte("#s"), 1, false},
	{[]byte("#l"), 5, true},
	{[]byte("aa"), 1, false},
	{[]byte("a$"), 5, true},
	{[]byte("^sa"), 1, false},
	{[]byte("ne"), 5, false},
	{[]byte("^ka"), 6, true},
	{[]byte("rz"), 1, false},
	{[]byte("ar"), 6, true},
	{[]byte("zs"), 1, true},
	{[]byte("sz"), 1, true},
}

// priceOrder matches the exact summation order of COEFFICIENTS in novocab.py so
// ties on .5 round identically across implementations.
var priceOrder = [pricedCount]bucket{
	bWS, bNL, bCJK, bKana, bHang, bNum, bCaps, bPunct,
	bPunctWide, bPunctRun, bEmoji, bWord2, bWord35, bWord68, bLongChars, bCamel,
	bMark, bCyr, bLatAcc, bArb, bHeb, bOther, bTitle2, bTitle35,
	bTitle68, bTitleChars, bMkCaretKGe5, bMkIK, bMkAKGe5, bMkIDollarGe6, bMkEK, bMkADollarPlain,
	bIndent, bAcc68, bMkKO, bDashWide, bMkIDollarGe5Plain, bCJKRuns, bMkEnDollar, bMkHashS,
	bPunctRun3, bMkHashLGe5Plain, bLatChars, bUnderscore, bMkAA, bMkADollarGe5Plain, bMkCaretSA, bMkNEGe5,
	bMkCaretKAGe6Plain, bFullwidth, bComma, bApostrophe, bWSChars, bMkRZ, bCJKPunctStd, bMkARGe6Plain,
	bMkZSPlain, bLatOther, bMkSZPlain, bArbWords, bHangNoSpace,
}

// coefficients holds 61 fitted floats per tokenizer generation in priceOrder.
var coefficients = map[Generation][pricedCount]float64{
	Claude: {
		0.11348, 0.48790, 1.08669, 0.77593, 1.10345, 1.33328, 0.68524, 0.18834,
		0.37180, 0.93446, 1.09175, 0.85408, 0.81459, 1.00346, 0.21416, 1.24676,
		1.59375, 0.41770, 0.94857, 0.62708, 0.77702, 0.74146, 0.68346, 1.09174,
		1.23368, 0.14419, 0.59918, 2.17489, 2.72113, 0.00000, 0.71555, 0.00000,
		0.76520, 0.72654, 0.25725, 1.47718, 3.08825, 0.64207, 2.79575, 0.00000,
		0.59501, 14.50232, 0.07006, 0.23854, 4.34797, 2.13775, 2.99183, 0.75554,
		4.57584, 0.77492, 0.22387, 0.63835, 0.06118, 4.35071, 0.43979, 0.39517,
		14.12831, 2.12780, 0.00000, 0.56722, 0.00000,
	},
	ClaudeLegacy: {
		0.11300, 0.57763, 1.12016, 0.78319, 1.15106, 1.34987, 0.17351, 0.06934,
		0.50113, 0.95805, 1.40037, 0.72130, 0.45559, 0.29530, 0.07481, 0.55826,
		1.49908, 0.44059, 1.10234, 0.62827, 0.78812, 0.75061, 0.26790, 0.49613,
		0.57509, 0.10689, 0.90266, 1.72017, 2.57722, 0.00000, 0.63899, 0.05467,
		1.08810, 0.50827, 0.47134, 0.79668, 2.22267, 0.51090, 1.98726, 0.00000,
		0.23358, 13.79551, 0.08145, 0.08520, 2.07190, 1.42813, 2.05996, 0.74814,
		3.77208, 0.38526, 0.10314, 0.65022, 0.06615, 2.10163, 0.29782, 0.48263,
		1.40536, 3.31747, 0.00000, 0.58149, 0.00000,
	},
	O200K: {
		0.34358, 0.45161, 0.82890, 0.74088, 0.64480, 1.04480, 0.04141, 0.00000,
		0.13630, 0.88509, 0.69587, 0.50315, 0.17313, 0.03078, 0.01369, 0.22882,
		0.47935, 0.25154, 0.26434, 0.13411, 0.37436, 0.35190, 0.19868, 0.14187,
		0.11700, 0.05872, 0.71631, 1.45316, 0.98102, 0.27580, 2.00436, 0.14541,
		0.44325, 1.77488, 1.66799, 1.38662, 1.70345, 0.00000, 0.77182, 1.86572,
		0.47380, 4.98245, 0.09467, 0.00000, 0.53432, 0.84998, 0.30860, 0.32358,
		2.81650, 0.93362, 0.18421, 0.26959, 0.01871, 2.23883, 0.43897, 0.33374,
		6.70646, 2.22737, 2.15175, 0.80798, 0.79129,
	},
	CL100K: {
		0.48690, 0.49843, 1.31560, 0.95173, 1.16344, 1.13883, 0.00489, 0.00000,
		1.22231, 0.83240, 0.51514, 0.54566, 0.15089, 0.00000, 0.07702, 0.05776,
		1.21142, 0.50001, 1.10909, 0.67783, 1.07295, 0.96465, 0.00290, 0.15234,
		0.00000, 0.04074, 1.01973, 1.68965, 1.45413, 0.78294, 1.90121, 0.43201,
		0.74230, 1.40504, 1.97795, 0.11021, 2.36279, 0.00000, 1.64837, 0.20344,
		0.53996, 10.44445, 0.05509, 0.00000, 3.45918, 1.56308, 1.17914, 0.21382,
		2.97896, 0.53640, 0.42464, 0.14877, 0.00000, 1.79485, 0.39194, 0.14486,
		4.64554, 2.53540, 0.98928, 0.25295, 0.82169,
	},
	Gemini: {
		0.14403, 0.77466, 0.64330, 0.43174, 0.66300, 2.16533, 0.13131, 0.04979,
		0.10384, 0.96071, 0.40797, 0.77579, 0.61973, 0.57800, 0.09083, 0.70234,
		0.07909, 0.28850, 0.11857, 0.18877, 0.49677, 0.40494, 0.12728, 0.08823,
		0.00000, 0.03159, 0.65795, 1.23781, 1.02724, 0.67860, 1.34009, 0.26652,
		0.74767, 2.00385, 2.39254, 1.51938, 1.29880, 0.00000, 1.28897, 1.79849,
		0.07572, 13.43466, 0.03135, 0.20517, 1.52123, 0.68869, 0.89778, 0.00000,
		2.11375, 1.39800, 0.25980, 0.34843, 0.02348, 1.52799, 0.88173, 0.09944,
		8.64541, 1.54281, 1.50796, 0.84403, 0.53070,
	},
}

func (c Counts) byBucket() [bucketCount]int64 {
	v := [bucketCount]int64{
		bWS:          c.WS,
		bNL:          c.NL,
		bCJK:         c.CJK,
		bKana:        c.Kana,
		bHang:        c.Hang,
		bCJKPunct:    c.CJKPunct,
		bNum:         c.Num,
		bCaps:        c.Caps,
		bPunct:       c.Punct,
		bPunctWide:   c.PunctWide,
		bPunctRun:    c.PunctRun,
		bEmoji:       c.Emoji,
		bWord2:       c.Word2,
		bWord35:      c.Word35,
		bWord68:      c.Word68,
		bLongChars:   c.LongChars,
		bCamel:       c.Camel,
		bMark:        c.Mark,
		bCyr:         c.Cyr,
		bLatAcc:      c.LatAcc,
		bArb:         c.Arb,
		bHeb:         c.Heb,
		bOther:       c.Other,
		bTitle2:      c.Title2,
		bTitle35:     c.Title35,
		bTitle68:     c.Title68,
		bTitleChars:  c.TitleChars,
		bAcc68:       c.Acc68,
		bLatChars:    c.LatChars,
		bLatOther:    c.LatOther,
		bIndent:      c.Indent,
		bWSChars:     c.WSChars,
		bCJKRuns:     c.CJKRuns,
		bFullwidth:   c.Fullwidth,
		bCJKPunctStd: c.CJKPunctStd,
		bPunctRun3:   c.PunctRun3,
		bUnderscore:  c.Underscore,
		bComma:       c.Comma,
		bApostrophe:  c.Apostrophe,
		bDashWide:    c.DashWide,
		bArbWords:    c.ArbWords,
		bHangNoSpace: c.HangNoSpace,
	}
	copy(v[bMkStart:], c.Markers[:])
	return v
}
