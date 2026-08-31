# novocab-go

This project is a Go port of
[`wdhwg001/novocab`](https://github.com/wdhwg001/novocab).

`novocab-go` estimates text and image token counts without shipping a tokenizer
vocabulary. It is useful for fast sizing, routing, and usage estimates, but its
results are not exact billing or hard context-limit counts.

## Package usage

### Estimate text tokens

The zero-value options select the Claude generation and default coefficient
profile:

```go
tokens, err := novocab.Estimate("hello world", novocab.Options{})
if err != nil {
    return err
}
fmt.Println(tokens) // 3
```

Select a generation and profile when you need a different tokenizer estimate:

```go
tokens, err := novocab.Estimate("Guten Tag", novocab.Options{
    Generation: novocab.O200K,
    Profile:    novocab.MultilingualProfile,
})
```

### Options

`Options` accepts the following fields:

| Field | Default | Allowed values | Description |
| --- | --- | --- | --- |
| `Generation` | `Claude` | `""`, `Claude`, `ClaudeLegacy`, `O200K`, `CL100K`, `Gemini` | Selects the text-tokenizer generation. An empty value uses the default. |
| `Profile` | `DefaultProfile` | `""`, `DefaultProfile`, `MultilingualProfile` | Selects the fitted coefficient profile. An empty value uses the default. |
| `SplitCJKPunct` | `false` | `false`, `true` | When enabled, prices CJK characters and CJK punctuation separately. |

Generation constants and their string values:

| Constant | Value |
| --- | --- |
| `novocab.Claude` | `"claude"` |
| `novocab.ClaudeLegacy` | `"claude-legacy"` |
| `novocab.O200K` | `"o200k"` |
| `novocab.CL100K` | `"cl100k"` |
| `novocab.Gemini` | `"gemini"` |

Profile constants and their string values:

| Constant | Value | When to use |
| --- | --- | --- |
| `novocab.DefaultProfile` | `"default"` | General-purpose estimates. |
| `novocab.MultilingualProfile` | `"multilingual"` | Text containing substantial non-English or accented-language content. |

An empty `Generation` or `Profile` selects its default. Unknown values return an
error.

### Reuse one text scan

If you need raw counters or want to evaluate the same text with several option
sets, scan it once and reuse the result:

```go
counts, err := novocab.BucketCounts(text)
if err != nil {
    return err
}

o200kTokens, err := novocab.EstimateCounts(counts, novocab.Options{
    Generation: novocab.O200K,
})
if err != nil {
    return err
}
claudeTokens, err := novocab.EstimateCounts(counts, novocab.Options{
    Generation: novocab.Claude,
})
if err != nil {
    return err
}
```

`Estimate` and `BucketCounts` replace malformed UTF-8 sequences with U+FFFD before
counting, so byte streams with invalid UTF-8 remain usable. To reject them instead,
use `EstimateStrict`, `BucketCountsStrict`, or pass
`--strict-utf8` to the CLI; strict mode returns `ErrInvalidUTF8`.

### Estimate image tokens

```go
tokens, err := novocab.EstimateImageTokens(
    1170,
    2532,
    novocab.ImageOpenAI,
)
```

Supported image generations:

| Constant | Value |
| --- | --- |
| `novocab.ImageAnthropic` | `"anthropic"` |
| `novocab.ImageAnthropicLegacy` | `"anthropic-legacy"` |
| `novocab.ImageGemini` | `"gemini"` |
| `novocab.ImageGeminiLegacy` | `"gemini-legacy"` |
| `novocab.ImageOpenAI` | `"openai"` (alias for `ImageOpenAIGPT54`) |
| `novocab.ImageOpenAIGPT54` | `"openai-gpt-5.4"` |
| `novocab.ImageOpenAIGPT52` | `"openai-gpt-5.2"` |
| `novocab.ImageOpenAIGPT41Mini` | `"openai-gpt-4.1-mini"` |
| `novocab.ImageOpenAIGPT4o` | `"openai-gpt-4o"` |
| `novocab.ImageOpenAIGPT51` | `"openai-gpt-5.1"` |
| `novocab.ImageOpenAIGPT4oMini` | `"openai-gpt-4o-mini"` |

An empty image generation selects `ImageAnthropic`. Width and height must both
be positive.

## CLI usage

```text
go run ./cmd/novocab [flags] [file]
```

Run against a file:

```console
$ go run ./cmd/novocab README.md
```

If no file is provided, input is read from standard input:

```console
$ echo 'hello world' | go run ./cmd/novocab
3
```

Text options:

```console
$ go run ./cmd/novocab -g o200k README.md
$ go run ./cmd/novocab --profile multilingual README.md
$ go run ./cmd/novocab -g cl100k --split-cjk-punct README.md
```

Print the estimate to standard output and the raw counters to standard error:

```console
$ go run ./cmd/novocab --buckets README.md
```

Estimate an image by dimensions; image mode does not accept a file argument:

```console
$ go run ./cmd/novocab --image 1170x2532 -g openai
2304
```

Available flags:

| Flag | Description |
| --- | --- |
| `-g`, `--generation` | Text or image generation. Defaults to `claude` for text and `anthropic` for images. |
| `--profile` | Text coefficient profile: `default` or `multilingual`. |
| `--split-cjk-punct` | Price CJK punctuation separately. |
| `--buckets` | Print all raw text counters to standard error. |
| `--image WxH` | Estimate one image instead of text. |

MIT licensed, matching the upstream
[`wdhwg001/novocab`](https://github.com/wdhwg001/novocab) project.
