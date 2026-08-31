package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	novocab "github.com/dcalsky/novocab-go"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("novocab", flag.ContinueOnError)
	fs.SetOutput(stderr)
	generation := fs.String("generation", "", "text tokenizer or image generation")
	fs.StringVar(generation, "g", "", "text tokenizer or image generation (shorthand)")
	profile := fs.String("profile", "default", "coefficient profile: default or multilingual")
	splitCJK := fs.Bool("split-cjk-punct", false, "price CJK punctuation separately")
	strictUTF8 := fs.Bool("strict-utf8", false, "reject malformed UTF-8 instead of replacing it")
	buckets := fs.Bool("buckets", false, "print raw counters to stderr")
	image := fs.String("image", "", "price one image with dimensions WxH")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *image != "" {
		if fs.NArg() != 0 {
			fmt.Fprintln(stderr, "novocab: --image does not accept a file")
			return 2
		}
		width, height, err := parseDimensions(*image)
		if err != nil {
			fmt.Fprintf(stderr, "novocab: %v\n", err)
			return 2
		}
		value, err := novocab.EstimateImageTokens(width, height, novocab.ImageGeneration(*generation))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		fmt.Fprintln(stdout, value)
		return 0
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "novocab: expected at most one file")
		return 2
	}
	var data []byte
	var err error
	if fs.NArg() == 1 {
		data, err = os.ReadFile(fs.Arg(0))
	} else {
		data, err = io.ReadAll(stdin)
	}
	if err != nil {
		fmt.Fprintf(stderr, "novocab: %v\n", err)
		return 2
	}
	opts := novocab.Options{
		Generation:    novocab.Generation(*generation),
		Profile:       novocab.Profile(*profile),
		SplitCJKPunct: *splitCJK,
	}
	if *buckets {
		var counts novocab.Counts
		if *strictUTF8 {
			counts, err = novocab.BucketCountsStrict(string(data))
		} else {
			counts, err = novocab.BucketCounts(string(data))
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		value, err := novocab.EstimateCounts(counts, opts)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		fmt.Fprintln(stdout, value)
		for _, item := range counts.Named() {
			fmt.Fprintf(stderr, "%s\t%d\n", item.Name, item.Count)
		}
		return 0
	}
	var value int64
	if *strictUTF8 {
		value, err = novocab.EstimateStrict(string(data), opts)
	} else {
		value, err = novocab.Estimate(string(data), opts)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	fmt.Fprintln(stdout, value)
	return 0
}

func parseDimensions(value string) (int64, int64, error) {
	parts := strings.SplitN(strings.ToLower(value), "x", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid image dimensions %q", value)
	}
	w, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid image dimensions %q", value)
	}
	h, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid image dimensions %q", value)
	}
	return w, h, nil
}
