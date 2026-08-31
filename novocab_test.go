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

func TestBucketCountsReferenceCases(t *testing.T) {
	tests := []struct {
		name string
		text string
		want Counts
	}{
		{"empty", "", Counts{}},
		{"whitespace-run", " \t\n\r\n  ", Counts{WS: 1, NL: 2}},
		{"cjk", "你好，世界。", Counts{CJK: 4, CJKPunct: 2}},
		{"kana-hangul", "かなカナ 한글", Counts{WS: 1, Kana: 4, Hang: 2}},
		{"digits", "1234567 ١٢٣ ۱۲۳", Counts{WS: 2, Num: 5}},
		{
			"latin-shapes",
			"a an three medium giganticword parseConfig HTTPServer API",
			Counts{WS: 7, Caps: 3, Word2: 2, Word35: 1, Word68: 1, LongChars: 33, Camel: 1},
		},
		{
			"accent-and-mark",
			"Café ÉCOLE Cafe\u0301",
			Counts{WS: 2, Caps: 5, Word35: 2, Mark: 1, LatAcc: 2},
		},
		{
			"scripts",
			"Привет العربية עברית Ελληνικά ไทย हिन्दी",
			Counts{WS: 5, Punct: 2, PunctWide: 2, Mark: 1, Cyr: 6, Arb: 7, Heb: 5, Other: 14},
		},
		{
			"emoji-and-symbols",
			"👨\u200d👩\u200d👧\u200d👦 → ∑️",
			Counts{WS: 2, Emoji: 9, Mark: 1},
		},
		{
			"punctuation-runs",
			"}); => \"\"\" don't a.b.c",
			Counts{WS: 4, Punct: 11, PunctRun: 5, Word2: 4, Word35: 1},
		},
		{
			"wide-fallback",
			"ℂ · ，",
			Counts{WS: 2, CJKPunct: 1, Punct: 2, PunctWide: 2},
		},
		{
			"latin-markers",
			"Kinderwagen arbeiten Italia spaghetti leiden kleinen",
			Counts{WS: 5, Word68: 4, LongChars: 20, LatMark: 11},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BucketCounts(tt.text)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("BucketCounts(%q)\n got: %+v\nwant: %+v", tt.text, got, tt.want)
			}
		})
	}
}

func TestEstimateReferenceCases(t *testing.T) {
	generations := []Generation{Claude, ClaudeLegacy, O200K, CL100K, Gemini}
	tests := []struct {
		text     string
		defaults [5]int64
		multi    [5]int64
		split    [5]int64
	}{
		{"", [5]int64{}, [5]int64{}, [5]int64{}},
		{"hello world", [5]int64{3, 2, 2, 2, 2}, [5]int64{3, 2, 1, 1, 1}, [5]int64{3, 2, 2, 2, 2}},
		{" \t\n\r\n  ", [5]int64{2, 2, 2, 2, 3}, [5]int64{2, 2, 2, 2, 3}, [5]int64{2, 2, 2, 2, 3}},
		{"你好，世界。", [5]int64{7, 7, 5, 8, 4}, [5]int64{7, 7, 5, 8, 4}, [5]int64{9, 9, 7, 9, 7}},
		{"1234567 ١٢٣ ۱۲۳", [5]int64{9, 8, 7, 5, 10}, [5]int64{8, 8, 8, 6, 11}, [5]int64{9, 8, 7, 5, 10}},
		{"Café ÉCOLE Cafe\u0301", [5]int64{11, 8, 4, 6, 4}, [5]int64{11, 8, 4, 6, 3}, [5]int64{11, 8, 4, 6, 4}},
		{"👨\u200d👩\u200d👧\u200d👦 → ∑️", [5]int64{53, 46, 36, 24, 33}, [5]int64{53, 46, 36, 24, 33}, [5]int64{53, 46, 36, 24, 33}},
		{"}); => \"\"\" don't a.b.c", [5]int64{12, 10, 10, 11, 10}, [5]int64{13, 11, 8, 9, 9}, [5]int64{12, 10, 10, 11, 10}},
		{"Kinderwagen arbeiten Italia spaghetti leiden kleinen", [5]int64{15, 8, 7, 7, 7}, [5]int64{53, 38, 26, 34, 26}, [5]int64{15, 8, 7, 7, 7}},
	}
	for _, tt := range tests {
		for i, generation := range generations {
			for _, tc := range []struct {
				name string
				opts Options
				want int64
			}{
				{"default", Options{Generation: generation}, tt.defaults[i]},
				{"multilingual", Options{Generation: generation, Profile: MultilingualProfile}, tt.multi[i]},
				{"split-cjk", Options{Generation: generation, SplitCJKPunct: true}, tt.split[i]},
			} {
				t.Run(fmt.Sprintf("%s/%s/%q", generation, tc.name, tt.text), func(t *testing.T) {
					got, err := Estimate(tt.text, tc.opts)
					if err != nil {
						t.Fatal(err)
					}
					if got != tc.want {
						t.Fatalf("got %d, want %d", got, tc.want)
					}
				})
			}
		}
	}
}

// TestPythonReferenceParity hashes 256 deterministic mixed-script cases. The
// expected digest was produced by the pinned Python reference and covers all 24
// counters plus every generation/profile/CJK-split combination (11,264 values).
func TestPythonReferenceParity(t *testing.T) {
	alphabet := []rune("abZéßİℂ中かな한글ПрعבΕไहि123١۱۲ \t\n.,=>\"'👨\u200d→∑️，\u0301")
	var state uint64 = 0x6e6f766f636162
	h := sha256.New()
	generations := []Generation{Claude, ClaudeLegacy, O200K, CL100K, Gemini}
	for testCase := 0; testCase < 256; testCase++ {
		state = state*6364136223846793005 + 1442695040888963407
		length := int(state % 97)
		text := make([]rune, length)
		for i := range text {
			state = state*6364136223846793005 + 1442695040888963407
			text[i] = alphabet[(state>>32)%uint64(len(alphabet))]
		}
		counts, err := BucketCounts(string(text))
		if err != nil {
			t.Fatal(err)
		}
		values := make([]int64, 0, 44)
		for _, item := range counts.Named() {
			values = append(values, item.Count)
		}
		for _, profile := range []Profile{DefaultProfile, MultilingualProfile} {
			for _, split := range []bool{false, true} {
				for _, generation := range generations {
					value, err := Estimate(string(text), Options{Generation: generation, Profile: profile, SplitCJKPunct: split})
					if err != nil {
						t.Fatal(err)
					}
					values = append(values, value)
				}
			}
		}
		for i, value := range values {
			if i > 0 {
				fmt.Fprint(h, ",")
			}
			fmt.Fprint(h, value)
		}
		fmt.Fprint(h, "\n")
	}
	const want = "110edb961cbb1296e4863dbe3ad7c6f7e0476784fa8ecc9aff1c6896679576f9"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("Python parity digest mismatch: got %s, want %s", got, want)
	}
}

// TestUnicodeClassificationParity checks every valid Unicode scalar value
// against the pinned Python 3.14 / Unicode 16.0 reference categories.
func TestUnicodeClassificationParity(t *testing.T) {
	h := sha256.New()
	for r := rune(0); r <= '\U0010FFFF'; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		counts, err := BucketCounts(string(r))
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range counts.Named() {
			h.Write([]byte{byte(item.Count)})
		}
	}
	const want = "726cd8a40781276b1e7fa862906a036863a611898eec4e7dbfe122a6441e4b36"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("Unicode classification digest mismatch: got %s, want %s", got, want)
	}
}

func TestErrorsDefaultsAndCounterOrder(t *testing.T) {
	if ReferenceCommit != "3fc5d196045ea8d742d0db4148d1b08e5fa76fad" || UnicodeVersion != "16.0.0" {
		t.Fatal("reference metadata changed unexpectedly")
	}
	if len(Generations()) != 5 || len(Profiles()) != 2 || len(ImageGenerations()) != 11 {
		t.Fatal("supported-value lists are incomplete")
	}
	if _, err := BucketCountsStrict(string([]byte{0xff})); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("strict invalid UTF-8: got %v", err)
	}
	if _, err := EstimateStrict(string([]byte{0xff}), Options{}); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("strict Estimate invalid UTF-8: got %v", err)
	}
	if _, err := Estimate("x", Options{Generation: "unknown"}); err == nil {
		t.Fatal("unknown generation accepted")
	}
	if _, err := Estimate("x", Options{Profile: "unknown"}); err == nil {
		t.Fatal("unknown profile accepted")
	}
	got, err := Estimate("hello world", Options{})
	if err != nil || got != 3 {
		t.Fatalf("zero-value options: got %d, %v", got, err)
	}
	names := make([]string, 0, 24)
	for _, item := range (Counts{}).Named() {
		names = append(names, item.Name)
	}
	wantNames := []string{"ws", "nl", "cjk", "kana", "hang", "cjkPunct", "num", "caps", "punct", "punctWide", "punctRun", "emoji", "word2", "word35", "word68", "longChars", "camel", "mark", "cyr", "latacc", "arb", "heb", "other", "latMark"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("counter order: got %v, want %v", names, wantNames)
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
		"Café Ελληνικά العربية עברית ไทย हिन्दी 👨\u200d👩",
	}
	for _, text := range texts {
		counts, err := BucketCounts(text)
		if err != nil {
			t.Fatal(err)
		}
		for _, generation := range Generations() {
			for _, profile := range Profiles() {
				for _, split := range []bool{false, true} {
					opts := Options{Generation: generation, Profile: profile, SplitCJKPunct: split}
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
		}
	}
	if _, err := EstimateCounts(Counts{}, Options{Generation: "unknown"}); err == nil {
		t.Fatal("EstimateCounts accepted an unknown generation")
	}
	if _, err := EstimateCounts(Counts{}, Options{Profile: "unknown"}); err == nil {
		t.Fatal("EstimateCounts accepted an unknown profile")
	}
}

func FuzzEstimate(f *testing.F) {
	for _, seed := range []string{"", "hello", "你好，世界", "Cafe\u0301", "👨\u200d👩", "العربية"} {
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
