package novocab

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func markerCounts(pairs ...any) [MarkerCount]int64 {
	var out [MarkerCount]int64
	for i := 0; i < len(pairs); i += 2 {
		b := pairs[i].(bucket)
		v := int64(pairs[i+1].(int))
		out[b-bMkStart] = v
	}
	return out
}

func TestBucketCountsReferenceCases(t *testing.T) {
	tests := []struct {
		name string
		text string
		want Counts
	}{
		{"empty", "", Counts{}},
		{"whitespace-indent", " \t\n\r\n  ", Counts{WS: 1, NL: 2, WSChars: 7, Indent: 1}},
		{"whitespace-no-indent", " \n  \n", Counts{WS: 1, NL: 2, WSChars: 5}},
		{
			"cjk-punct-classes",
			"你好，世界。\u3000\ufe30\uff01",
			Counts{WS: 1, WSChars: 1, CJK: 4, CJKPunct: 4, Fullwidth: 2, CJKPunctStd: 1, CJKRuns: 2},
		},
		{
			"kana-hangul-spacing",
			"한글 かなカナ 한글\n한글\t한글\u3000한글한中글",
			Counts{WS: 5, NL: 1, WSChars: 5, CJK: 1, Kana: 4, Hang: 12, CJKRuns: 6, HangNoSpace: 3},
		},
		{"digits", "1234567 ١٢٣ ۱۲۳", Counts{WS: 2, WSChars: 2, Num: 5}},
		{
			"latin-shapes-title",
			"A a an Three medium GiganticWord parseConfig HTTPServer API É",
			Counts{
				WS: 9, WSChars: 9,
				Caps: 3, Word2: 4, Word35: 1, Word68: 1, LongChars: 33, Camel: 2,
				LatAcc: 1, LatChars: 52,
				Title2: 2, Title35: 1, TitleChars: 22,
				Markers: markerCounts(bMkADollarPlain, 2, bMkARGe6Plain, 1),
			},
		},
		{
			"accent-latother-mark",
			"Café ÉCOLE Cafe\u0301 Ḁbcdef əlmnop ªµ",
			Counts{
				WS: 5, WSChars: 5,
				Caps: 5, Word2: 1, Word35: 2, Word68: 2, Mark: 1,
				LatAcc: 3, LatChars: 27, LatOther: 1,
				Title35: 2, Title68: 1, Acc68: 1,
				Markers: markerCounts(bMkHashLGe5Plain, 1),
			},
		},
		{
			"scripts-arabic-words",
			"Привет العربية مرحبا עברית Ελληνικά ไทย हिन्दी",
			Counts{
				WS: 6, WSChars: 6, Punct: 2, PunctWide: 2, Mark: 1,
				Cyr: 6, Arb: 12, ArbWords: 2, Heb: 5, Other: 14,
			},
		},
		{
			"emoji-and-symbols",
			"👨\u200d👩\u200d👧\u200d👦 → ∑️",
			Counts{WS: 2, WSChars: 2, Emoji: 9, Mark: 1},
		},
		{
			"punctuation-and-dashes",
			"}); => \"\"\" __,, don't a.b.c —–‐",
			Counts{
				WS: 6, WSChars: 6,
				Punct: 18, PunctWide: 3, PunctRun: 6, PunctRun3: 3,
				Underscore: 2, Comma: 2, Apostrophe: 1, DashWide: 3,
				Word2: 4, Word35: 1, LatChars: 7,
				Markers: markerCounts(bMkADollarPlain, 1),
			},
		},
		{
			"wide-fallback",
			"ℂ · ，",
			Counts{WS: 2, WSChars: 2, CJKPunct: 1, Fullwidth: 1, CJKRuns: 1, Punct: 2, PunctWide: 2},
		},
		{
			"all-20-markers",
			"kinder ik akkkk bazari ek bara ko barai gehen és əlmnop aa barara sa neeee karaka rz arrrrr zsx szx",
			Counts{
				WS: 19, WSChars: 19,
				Word2: 7, Word35: 7, Word68: 6,
				LatAcc: 1, LatChars: 80, LatOther: 1,
				Markers: markerCounts(
					bMkCaretKGe5, 2,
					bMkIK, 1,
					bMkAKGe5, 2,
					bMkIDollarGe6, 1,
					bMkEK, 1,
					bMkADollarPlain, 5,
					bMkKO, 1,
					bMkIDollarGe5Plain, 2,
					bMkEnDollar, 1,
					bMkHashS, 1,
					bMkHashLGe5Plain, 1,
					bMkAA, 1,
					bMkADollarGe5Plain, 2,
					bMkCaretSA, 1,
					bMkNEGe5, 1,
					bMkCaretKAGe6Plain, 1,
					bMkRZ, 1,
					bMkARGe6Plain, 4,
					bMkZSPlain, 1,
					bMkSZPlain, 1,
				),
			},
		},
	}

	// Verify the reference cases hit every single one of the 62 buckets.
	var hit [bucketCount]bool
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BucketCounts(tt.text)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("BucketCounts(%q)\n got: %+v\nwant: %+v", tt.text, got, tt.want)
			}
			for i, v := range got.byBucket() {
				if v > 0 {
					hit[i] = true
				}
			}
		})
	}
	for i, seen := range hit {
		if !seen {
			t.Errorf("bucket %q was not exercised by TestBucketCountsReferenceCases", bucketNames[i])
		}
	}
}

func TestEdgeCases(t *testing.T) {
	t.Run("long-latin-word-exceeds-stack-buffer", func(t *testing.T) {
		word := "karaka" + strings.Repeat("b", 80) + "en"
		got, err := BucketCounts(word)
		if err != nil {
			t.Fatal(err)
		}
		if got.LongChars != int64(len(word)) || got.LatChars != int64(len(word)) {
			t.Fatalf("unexpected lengths: %+v", got)
		}
		if got.Markers[bMkCaretKAGe6Plain-bMkStart] != 1 || got.Markers[bMkEnDollar-bMkStart] != 1 {
			t.Fatalf("missing markers on >64-byte word: %+v", got.Markers)
		}
	})

	t.Run("all-caps-still-scores-markers-not-title", func(t *testing.T) {
		got, err := BucketCounts("KINDER")
		if err != nil {
			t.Fatal(err)
		}
		if got.Caps != 6 || got.Title68 != 0 || got.Word68 != 0 || got.LatChars != 6 {
			t.Fatalf("unexpected caps counts: %+v", got)
		}
		if got.Markers[bMkCaretKGe5-bMkStart] != 1 {
			t.Fatalf("ALL-CAPS word missed mk:^k:ge5: %+v", got.Markers)
		}
	})

	t.Run("plain-marker-suppressed-by-accented-not-latother", func(t *testing.T) {
		accented, err := BucketCounts("káramazov")
		if err != nil {
			t.Fatal(err)
		}
		if accented.Markers[bMkARGe6Plain-bMkStart] != 0 || accented.LatAcc != 1 {
			t.Fatalf("accented word should suppress plain marker: %+v", accented)
		}
		latOther, err := BucketCounts("əlaramz")
		if err != nil {
			t.Fatal(err)
		}
		if latOther.Markers[bMkHashLGe5Plain-bMkStart] != 1 || latOther.Markers[bMkARGe6Plain-bMkStart] != 1 || latOther.LatOther != 1 {
			t.Fatalf("latOther word should still match plain markers: %+v", latOther)
		}
	})

	t.Run("hangul-after-every-boundary", func(t *testing.T) {
		// Start of text, after LF, after CR, after punct, after Han -> all count as hangNoSpace.
		// After ASCII space, tab, NBSP, ideographic space -> none count.
		got, err := BucketCounts("한\n한\r한!한中한 한\t한\u00a0한\u3000한")
		if err != nil {
			t.Fatal(err)
		}
		if got.Hang != 9 || got.HangNoSpace != 5 {
			t.Fatalf("got hang=%d hangNoSpace=%d, want 9 and 5", got.Hang, got.HangNoSpace)
		}
	})
}

func TestEstimateReferenceCases(t *testing.T) {
	generations := []Generation{Claude, ClaudeLegacy, O200K, CL100K, Gemini}
	tests := []struct {
		text string
		want [5]int64
	}{
		{"", [5]int64{0, 0, 0, 0, 0}},
		{"hello world", [5]int64{3, 2, 2, 1, 2}},
		{" \t\n\r\n  ", [5]int64{2, 3, 2, 2, 3}},
		{" \n  \n", [5]int64{1, 2, 1, 1, 2}},
		{"你好，世界。\u3000\ufe30\uff01", [5]int64{12, 11, 9, 12, 9}},
		{"한글 かなカナ 한글\n한글\t한글\u3000한글한中글", [5]int64{23, 23, 16, 24, 14}},
		{"1234567 ١٢٣ ۱۲۳", [5]int64{7, 7, 6, 7, 11}},
		{"A a an Three medium GiganticWord parseConfig HTTPServer API É", [5]int64{29, 19, 14, 15, 14}},
		{"Café ÉCOLE Cafe\u0301 Ḁbcdef əlmnop ªµ", [5]int64{36, 30, 16, 24, 23}},
		{"Привет العربية مرحبا עברית Ελληνικά ไทย हिन्दी", [5]int64{29, 29, 14, 37, 15}},
		{"👨\u200d👩\u200d👧\u200d👦 → ∑️", [5]int64{12, 14, 7, 7, 4}},
		{"}); => \"\"\" __,, don't a.b.c —–‐", [5]int64{23, 17, 17, 18, 18}},
		{"ℂ · ，", [5]int64{4, 3, 3, 5, 3}},
		{"kinder ik akkkk bazari ek bara ko barai gehen és əlmnop aa barara sa neeee karaka rz arrrrr zsx szx", [5]int64{100, 72, 61, 72, 68}},
	}
	for _, tt := range tests {
		for i, generation := range generations {
			t.Run(fmt.Sprintf("%s/%q", generation, tt.text), func(t *testing.T) {
				got, err := Estimate(tt.text, Options{Generation: generation})
				if err != nil {
					t.Fatal(err)
				}
				if got != tt.want[i] {
					t.Fatalf("got %d, want %d", got, tt.want[i])
				}
			})
		}
	}
}

// TestPythonReferenceParity hashes 256 deterministic mixed-script cases. The
// expected digest was produced by the pinned Python reference and covers all 62
// counters plus all 5 generations (17,152 values).
func TestPythonReferenceParity(t *testing.T) {
	alphabet := []rune("abZéßİℂəḀª中かな한글ПрعבΕไहि123١۱۲ \t\n\r\u3000.,_=>\"'—–👨\u200d→∑️，。\ufe30\uff01\u0301kiszarnel")
	var state uint64 = 0x6e6f766f636162
	h := sha256.New()
	generations := []Generation{Claude, ClaudeLegacy, O200K, CL100K, Gemini}
	for range 256 {
		state = state*6364136223846793005 + 1442695040888963407
		length := int(state % 97)
		text := make([]rune, length)
		for i := range text {
			state = state*6364136223846793005 + 1442695040888963407
			text[i] = alphabet[(state>>32)%uint64(len(alphabet))]
		}
		s := string(text)
		counts, err := BucketCounts(s)
		if err != nil {
			t.Fatal(err)
		}
		values := make([]int64, 0, int(bucketCount)+len(generations))
		for _, item := range counts.Named() {
			values = append(values, item.Count)
		}
		for _, generation := range generations {
			value, err := Estimate(s, Options{Generation: generation})
			if err != nil {
				t.Fatal(err)
			}
			values = append(values, value)
		}
		for i, v := range values {
			if i > 0 {
				fmt.Fprint(h, ",")
			}
			fmt.Fprint(h, v)
		}
		fmt.Fprint(h, "\n")
	}
	const want = "ad31459f362e0bebef6de02864142dfd2b580332368ee2d132a13d9239eeac70"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("Python parity digest mismatch: got %s, want %s", got, want)
	}
}

func TestOptionsDefaultsErrorsAndCounterOrder(t *testing.T) {
	if _, err := Estimate("hello", Options{Generation: "unknown"}); err == nil {
		t.Fatal("unknown generation accepted")
	}
	got, err := Estimate("hello world", Options{})
	if err != nil || got != 3 {
		t.Fatalf("zero-value options: got %d, %v", got, err)
	}
	names := make([]string, 0, bucketCount)
	for _, item := range (Counts{}).Named() {
		names = append(names, item.Name)
	}
	wantNames := []string{
		"ws", "nl", "cjk", "kana", "hang", "cjkPunct", "num", "caps", "punct", "punctWide",
		"punctRun", "emoji", "word2", "word35", "word68", "longChars", "camel", "mark", "cyr",
		"latacc", "arb", "heb", "other", "title2", "title35", "title68", "titleChars", "acc68",
		"latChars", "latOther", "indent", "wsChars", "cjkRuns", "fullwidth", "cjkPunctStd",
		"punctRun3", "underscore", "comma", "apostrophe", "dashWide", "arbWords", "mk:^k:ge5",
		"mk:ik", "mk:ak:ge5", "mk:i$:ge6", "mk:ek", "mk:a$:plain", "mk:ko", "mk:i$:ge5:plain",
		"mk:en$", "mk:#s", "mk:#l:ge5:plain", "mk:aa", "mk:a$:ge5:plain", "mk:^sa", "mk:ne:ge5",
		"mk:^ka:ge6:plain", "mk:rz", "mk:ar:ge6:plain", "mk:zs:plain", "mk:sz:plain",
		"hangNoSpace",
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("counter order:\n got: %v\nwant: %v", names, wantNames)
	}
	if !reflect.DeepEqual(MarkerNames(), wantNames[41:61]) {
		t.Fatalf("MarkerNames() mismatch: got %v, want %v", MarkerNames(), wantNames[41:61])
	}
}

func TestInvalidUTF8Compatibility(t *testing.T) {
	tests := [][]byte{
		{0xff},
		{'h', 'e', 'l', 'l', 'o', 0xff},
		{' ', '\n', 0xff},
		{'1', '2', '3', 0xff},
		{'!', '=', 0xff},
		append([]byte("你好"), 0xff),
		append([]byte("한글"), 0xff),
	}
	for _, data := range tests {
		text := string(data)
		replaced := strings.ToValidUTF8(text, "\uFFFD")
		want, err := BucketCounts(replaced)
		if err != nil {
			t.Fatalf("replacement input %x: %v", data, err)
		}
		got, err := BucketCounts(text)
		if err != nil || got != want {
			t.Errorf("%x: got %+v, %v; want %+v, nil", data, got, err, want)
		}
		if _, err := BucketCountsStrict(text); !errors.Is(err, ErrInvalidUTF8) {
			t.Errorf("%x: strict count error = %v, want ErrInvalidUTF8", data, err)
		}
		if _, err := EstimateStrict(text, Options{}); !errors.Is(err, ErrInvalidUTF8) {
			t.Errorf("%x: strict estimate error = %v, want ErrInvalidUTF8", data, err)
		}
		wantTokens, err := Estimate(replaced, Options{})
		if err != nil {
			t.Fatalf("replacement estimate %x: %v", data, err)
		}
		gotTokens, err := Estimate(text, Options{})
		if err != nil || gotTokens != wantTokens {
			t.Errorf("%x: estimate got %d, %v; want %d, nil", data, gotTokens, err, wantTokens)
		}
	}
	if _, err := BucketCounts("valid replacement: \uFFFD"); err != nil {
		t.Fatalf("valid RuneError encoding rejected: %v", err)
	}
}

func TestEstimateCountsMatchesEstimate(t *testing.T) {
	texts := []string{
		"",
		"hello world",
		"你好，世界。",
		"Café Ελληνικά العربية עברית ไทย हिन्दी 한글 👨\u200d👩",
	}
	for _, text := range texts {
		counts, err := BucketCounts(text)
		if err != nil {
			t.Fatal(err)
		}
		for _, generation := range Generations() {
			opts := Options{Generation: generation}
			want, err := Estimate(text, opts)
			if err != nil {
				t.Fatal(err)
			}
			got, err := EstimateCounts(counts, opts)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("EstimateCounts(%q, %+v) = %d, want %d", text, opts, got, want)
			}
		}
	}
	if _, err := EstimateCounts(Counts{}, Options{Generation: "unknown"}); err == nil {
		t.Fatal("EstimateCounts accepted an unknown generation")
	}
}

func FuzzEstimate(f *testing.F) {
	for _, seed := range []string{"", "hello", "你好，世界", "Cafe\u0301", "👨\u200d👩", "العربية", "한글\n한글"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		value, err := Estimate(text, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if text == "" && value != 0 || text != "" && value < 1 {
			t.Fatalf("invalid estimate %d for %q", value, text)
		}
	})
}

var (
	benchmarkEstimate int64
	benchmarkCounts   Counts
)

func benchmarkWorkloads(b *testing.B) []struct {
	name, text string
} {
	b.Helper()
	markdown, err := os.ReadFile("tests/docs/kubernetes-api-concepts-en.md")
	if err != nil {
		b.Fatal(err)
	}
	return []struct {
		name, text string
	}{
		{"ascii-short", "hello world"},
		{"mixed-short", "package main\nfunc parseConfig() { fmt.Println(\"你好, world 👋\") }\n"},
		{"ascii-1k", strings.Repeat("The quick brown fox jumps over the lazy dog. ", 24)},
		{"cjk-4k", strings.Repeat("你好，世界。这是一段用于性能测试的中文文本。", 64)},
		{"unicode-2k", strings.Repeat("Café Ελληνικά العربية עברית ไทย हिन्दी 👨‍👩‍👧‍👦 ", 24)},
		{"markdown-81k", string(markdown)},
	}
}

func BenchmarkEstimate(b *testing.B) {
	for _, workload := range benchmarkWorkloads(b) {
		b.Run(workload.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(workload.text)))
			for b.Loop() {
				benchmarkEstimate, _ = Estimate(workload.text, Options{Generation: O200K})
			}
		})
	}
}

func BenchmarkBucketCounts(b *testing.B) {
	for _, workload := range benchmarkWorkloads(b) {
		b.Run(workload.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(workload.text)))
			for b.Loop() {
				benchmarkCounts, _ = BucketCounts(workload.text)
			}
		})
	}
}

func BenchmarkEstimateCounts(b *testing.B) {
	counts, err := BucketCounts(strings.Repeat("hello world ", 100))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		benchmarkEstimate, _ = EstimateCounts(counts, Options{Generation: O200K})
	}
}
