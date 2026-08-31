package novocab

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
)

func TestEstimateImageTokensReferenceExamples(t *testing.T) {
	generations := []ImageGeneration{
		ImageAnthropic, ImageAnthropicLegacy, ImageGemini, ImageGeminiLegacy,
		ImageOpenAIGPT54, ImageOpenAIGPT52, ImageOpenAIGPT41Mini,
		ImageOpenAIGPT4o, ImageOpenAIGPT51, ImageOpenAIGPT4oMini,
	}
	tests := []struct {
		width, height int64
		want          [10]int64
	}{
		{1170, 2532, [10]int64{3825, 1460, 1078, 258, 2304, 2304, 3110, 1445, 1190, 48169}},
		{2560, 1440, [10]int64{4787, 1564, 1100, 258, 2764, 2764, 3732, 1105, 910, 36835}},
		{512, 512, [10]int64{364, 365, 1089, 258, 307, 307, 414, 255, 210, 8500}},
		{1, 1, [10]int64{4, 5, 1089, 258, 1, 1, 1, 255, 210, 8500}},
	}
	for _, tt := range tests {
		for i, generation := range generations {
			got, err := EstimateImageTokens(tt.width, tt.height, generation)
			if err != nil {
				t.Fatalf("%dx%d/%s: %v", tt.width, tt.height, generation, err)
			}
			if got != tt.want[i] {
				t.Errorf("%dx%d/%s: got %d, want %d", tt.width, tt.height, generation, got, tt.want[i])
			}
		}
	}
}

func TestImageTransposeInvariant(t *testing.T) {
	dimensions := [][2]int64{{1, 999999}, {28, 29}, {512, 513}, {768, 2048}, {1170, 2532}, {5265, 4615}}
	for generation := range imageSpecs {
		for _, d := range dimensions {
			a, err := EstimateImageTokens(d[0], d[1], generation)
			if err != nil {
				t.Fatal(err)
			}
			b, err := EstimateImageTokens(d[1], d[0], generation)
			if err != nil {
				t.Fatal(err)
			}
			if a != b {
				t.Errorf("%s is not transpose invariant at %dx%d: %d != %d", generation, d[0], d[1], a, b)
			}
		}
	}
}

// TestImagePythonReferenceParity covers 512 deterministic dimensions across all
// ten concrete image generations (5,120 reference values).
func TestImagePythonReferenceParity(t *testing.T) {
	generations := []ImageGeneration{
		ImageAnthropic, ImageAnthropicLegacy, ImageGemini, ImageGeminiLegacy,
		ImageOpenAIGPT54, ImageOpenAIGPT52, ImageOpenAIGPT41Mini,
		ImageOpenAIGPT4o, ImageOpenAIGPT51, ImageOpenAIGPT4oMini,
	}
	var state uint64 = 0x696d616765
	hash := sha256.New()
	for range 512 {
		state = state*6364136223846793005 + 1442695040888963407
		width := int64(1 + state%10000)
		state = state*6364136223846793005 + 1442695040888963407
		height := int64(1 + state%10000)
		for i, generation := range generations {
			value, err := EstimateImageTokens(width, height, generation)
			if err != nil {
				t.Fatal(err)
			}
			if i > 0 {
				fmt.Fprint(hash, ",")
			}
			fmt.Fprint(hash, value)
		}
		fmt.Fprint(hash, "\n")
	}
	const want = "c46fb882507a16476f302a6c1d72892c4dfc9fe268d68b30c37de1116682c764"
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != want {
		t.Fatalf("Python image parity digest mismatch: got %s, want %s", got, want)
	}
}

func TestImageErrorsDefaultsAndAlias(t *testing.T) {
	for _, d := range [][2]int64{{0, 1}, {1, 0}, {-1, 10}} {
		if _, err := EstimateImageTokens(d[0], d[1], ImageAnthropic); !errors.Is(err, ErrInvalidDimensions) {
			t.Errorf("%v: got %v", d, err)
		}
	}
	if _, err := EstimateImageTokens(maxImageDimension+1, 1, ImageAnthropic); !errors.Is(err, ErrDimensionsTooLarge) {
		t.Fatalf("large dimensions: got %v", err)
	}
	if _, err := EstimateImageTokens(1, 1, "unknown"); err == nil {
		t.Fatal("unknown generation accepted")
	}
	defaultValue, err := EstimateImageTokens(1170, 2532, "")
	if err != nil || defaultValue != 3825 {
		t.Fatalf("default: got %d, %v", defaultValue, err)
	}
	alias, err := EstimateImageTokens(1170, 2532, ImageOpenAI)
	if err != nil || alias != 2304 {
		t.Fatalf("alias: got %d, %v", alias, err)
	}
}

func FuzzEstimateImageTokens(f *testing.F) {
	for _, seed := range [][2]int64{{1, 1}, {28, 28}, {1170, 2532}, {2560, 1440}} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, width, height int64) {
		value, err := EstimateImageTokens(width, height, ImageAnthropic)
		if width < 1 || height < 1 || width > maxImageDimension || height > maxImageDimension {
			if err == nil {
				t.Fatalf("expected error for %dx%d", width, height)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if value < 1 {
			t.Fatalf("non-positive result %d", value)
		}
	})
}
