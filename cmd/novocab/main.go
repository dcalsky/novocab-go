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
	strictUTF8 := fs.Bool("strict-utf8", false, "reject malformed UTF-8 instead of replacing it")
	buckets := fs.Bool("buckets", false, "print raw counters to stderr")
	image := fs.String("image", "", "price one image with dimensions WxH")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *image != "" {
		return runImage(*image, *generation, fs.Args(), stdout, stderr)
	}
	return runText(fs.Args(), *generation, *strictUTF8, *buckets, stdin, stdout, stderr)
}

func runImage(dimensions, generation string, posArgs []string, stdout, stderr io.Writer) int {
	if len(posArgs) != 0 {
		fmt.Fprintln(stderr, "novocab: --image does not accept a file")
		return 2
	}
	width, height, err := parseDimensions(dimensions)
	if err != nil {
		fmt.Fprintf(stderr, "novocab: %v\n", err)
		return 2
	}
	value, err := novocab.EstimateImageTokens(width, height, novocab.ImageGeneration(generation))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	fmt.Fprintln(stdout, value)
	return 0
}

func runText(posArgs []string, generation string, strictUTF8, showBuckets bool, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(posArgs) > 1 {
		fmt.Fprintln(stderr, "novocab: expected at most one file")
		return 2
	}
	data, err := readInput(posArgs, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "novocab: %v\n", err)
		return 2
	}
	opts := novocab.Options{Generation: novocab.Generation(generation)}
	text := string(data)

	if showBuckets {
		counts, err := countText(text, strictUTF8)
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

	value, err := estimateText(text, opts, strictUTF8)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	fmt.Fprintln(stdout, value)
	return 0
}

func readInput(posArgs []string, stdin io.Reader) ([]byte, error) {
	if len(posArgs) == 1 {
		return os.ReadFile(posArgs[0])
	}
	return io.ReadAll(stdin)
}

func countText(text string, strictUTF8 bool) (novocab.Counts, error) {
	if strictUTF8 {
		return novocab.BucketCountsStrict(text)
	}
	return novocab.BucketCounts(text)
}

func estimateText(text string, opts novocab.Options, strictUTF8 bool) (int64, error) {
	if strictUTF8 {
		return novocab.EstimateStrict(text, opts)
	}
	return novocab.Estimate(text, opts)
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
