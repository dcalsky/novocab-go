package novocab

import (
	"errors"
	"fmt"
	"math"
)

// ImageGeneration selects a vendor/model image-pricing formula.
type ImageGeneration string

const (
	ImageAnthropic       ImageGeneration = "anthropic"
	ImageAnthropicLegacy ImageGeneration = "anthropic-legacy"
	ImageGemini          ImageGeneration = "gemini"
	ImageGeminiLegacy    ImageGeneration = "gemini-legacy"
	ImageOpenAI          ImageGeneration = "openai"
	ImageOpenAIGPT54     ImageGeneration = "openai-gpt-5.4"
	ImageOpenAIGPT52     ImageGeneration = "openai-gpt-5.2"
	ImageOpenAIGPT41Mini ImageGeneration = "openai-gpt-4.1-mini"
	ImageOpenAIGPT4o     ImageGeneration = "openai-gpt-4o"
	ImageOpenAIGPT51     ImageGeneration = "openai-gpt-5.1"
	ImageOpenAIGPT4oMini ImageGeneration = "openai-gpt-4o-mini"
)

// ImageGenerations returns all supported names, including the OpenAI alias.
func ImageGenerations() []ImageGeneration {
	return []ImageGeneration{
		ImageAnthropic, ImageAnthropicLegacy, ImageGemini, ImageGeminiLegacy,
		ImageOpenAI, ImageOpenAIGPT54, ImageOpenAIGPT52, ImageOpenAIGPT41Mini,
		ImageOpenAIGPT4o, ImageOpenAIGPT51, ImageOpenAIGPT4oMini,
	}
}

var (
	ErrInvalidDimensions  = errors.New("novocab: width and height must be at least 1 pixel")
	ErrDimensionsTooLarge = errors.New("novocab: image dimensions are too large")
)

type imageKind uint8

const (
	imageFlat imageKind = iota
	imageAnthropic
	imageGemini
	imageOpenAIPatch
	imageOpenAITile
)

type imageSpec struct {
	kind                     imageKind
	patch, axisMax, budget   int64
	constant                 int64
	roundResize              bool
	maxDim, multNum, multDen int64
	base, tile, tokens       int64
}

var imageSpecs = map[ImageGeneration]imageSpec{
	ImageAnthropic:       {kind: imageAnthropic, patch: 28, axisMax: 92, budget: 4784, constant: 3},
	ImageAnthropicLegacy: {kind: imageAnthropic, patch: 28, axisMax: 56, budget: 1568, constant: 4, roundResize: true},
	ImageGemini:          {kind: imageGemini, budget: 1120},
	ImageGeminiLegacy:    {kind: imageFlat, tokens: 258},
	ImageOpenAIGPT54:     {kind: imageOpenAIPatch, maxDim: 2048, budget: 2500, multNum: 6, multDen: 5},
	ImageOpenAIGPT52:     {kind: imageOpenAIPatch, maxDim: 2048, budget: 6144, multNum: 6, multDen: 5},
	ImageOpenAIGPT41Mini: {kind: imageOpenAIPatch, maxDim: 2048, budget: 6144, multNum: 81, multDen: 50},
	ImageOpenAIGPT4o:     {kind: imageOpenAITile, base: 85, tile: 170},
	ImageOpenAIGPT51:     {kind: imageOpenAITile, base: 70, tile: 140},
	ImageOpenAIGPT4oMini: {kind: imageOpenAITile, base: 2833, tile: 5667},
}

const maxImageDimension int64 = math.MaxInt64 / 10000

func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

func roundHalfUp(a, b int64) int64 { return (2*a + b) / (2 * b) }

func isqrtRatio(num, den int64) int64 {
	q := num / den
	r := int64(math.Sqrt(float64(q)))
	for (r + 1) <= q/(r+1) {
		r++
	}
	for r > 0 && r > q/r {
		r--
	}
	return r
}

func anthropicTokens(w, h int64, s imageSpec) int64 {
	longEdge := s.patch * s.axisMax
	if max(w, h) > longEdge {
		big := max(w, h)
		w = max(int64(1), roundHalfUp(w*longEdge, big))
		h = max(int64(1), roundHalfUp(h*longEdge, big))
	}
	pw, ph := ceilDiv(w, s.patch), ceilDiv(h, s.patch)
	if pw <= s.axisMax && ph <= s.axisMax && pw*ph <= s.budget {
		return pw*ph + s.constant
	}
	other := func(o, k, d int64) int64 {
		if s.roundResize {
			return ceilDiv(max(int64(1), roundHalfUp(o*s.patch*k, d)), s.patch)
		}
		return ceilDiv(o*k, d)
	}
	var best int64
	for k := int64(1); k <= s.axisMax; k++ {
		if s.patch*k <= w {
			b := other(h, k, w)
			if b >= 1 && b <= s.axisMax && k*b <= s.budget {
				best = max(best, k*b)
			}
		}
		if s.patch*k <= h {
			b := other(w, k, h)
			if b >= 1 && b <= s.axisMax && k*b <= s.budget {
				best = max(best, k*b)
			}
		}
	}
	return best + s.constant
}

func geminiTokens(w, h, budget int64) int64 {
	pw := isqrtRatio(budget*w, h)
	ph := isqrtRatio(budget*h, w)
	if ph < 1 {
		return min(max(pw, int64(1)), budget)
	}
	if pw < 1 {
		return min(max(ph, int64(1)), budget)
	}
	return pw * ph
}

func openAIFit(w, h, maxDim int64) (int64, int64) {
	if max(w, h) <= maxDim {
		return w, h
	}
	if w < h {
		return max(int64(1), roundHalfUp(w*maxDim, h)), maxDim
	}
	return maxDim, max(int64(1), roundHalfUp(h*maxDim, w))
}

func openAITokens(w, h int64, s imageSpec) int64 {
	if s.kind == imageOpenAITile {
		w, h = openAIFit(w, h, 2048)
		if min(w, h) > 768 {
			if w < h {
				w, h = 768, 768*h/w
			} else {
				w, h = 768*w/h, 768
			}
		}
		tiles := ceilDiv(w, 512) * ceilDiv(h, 512)
		return s.base + tiles*s.tile
	}

	w, h = openAIFit(w, h, s.maxDim)
	if ceilDiv(w, 32)*ceilDiv(h, 32) > s.budget {
		t := math.Sqrt(float64(32*32*s.budget) / float64(w) / float64(h))
		gw := float64(w) * t / 32
		gh := float64(h) * t / 32
		t *= min(math.Floor(gw)/gw, math.Floor(gh)/gh)
		w = int64(math.Floor(float64(w) * t))
		h = int64(math.Floor(float64(h) * t))
	}
	patches := ceilDiv(w, 32) * ceilDiv(h, 32)
	return patches * s.multNum / s.multDen
}

// EstimateImageTokens returns the image token cost under the selected formula.
// A zero generation selects ImageAnthropic.
func EstimateImageTokens(width, height int64, generation ImageGeneration) (int64, error) {
	if width < 1 || height < 1 {
		return 0, ErrInvalidDimensions
	}
	if width > maxImageDimension || height > maxImageDimension {
		return 0, ErrDimensionsTooLarge
	}
	if generation == "" {
		generation = ImageAnthropic
	}
	if generation == ImageOpenAI {
		generation = ImageOpenAIGPT54
	}
	s, ok := imageSpecs[generation]
	if !ok {
		return 0, fmt.Errorf("novocab: unknown image generation %q", generation)
	}
	switch s.kind {
	case imageFlat:
		return s.tokens, nil
	case imageAnthropic:
		return anthropicTokens(width, height, s), nil
	case imageGemini:
		return geminiTokens(width, height, s.budget), nil
	default:
		return openAITokens(width, height, s), nil
	}
}
