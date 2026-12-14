package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunTextFromStdin(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(nil, strings.NewReader("hello world"), &stdout, &stderr)
	if code != 0 || stdout.String() != "3\n" || stderr.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunTextFromFileWithBuckets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(path, []byte("你好，世界。"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--buckets", path}, strings.NewReader("ignored"), &stdout, &stderr)
	if code != 0 || stdout.String() != "8\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
	if len(lines) != 62 {
		t.Fatalf("expected 62 bucket lines, got %d", len(lines))
	}
	for _, want := range []string{"cjk\t4\n", "cjkPunct\t2\n", "cjkRuns\t1\n", "fullwidth\t1\n", "cjkPunctStd\t1\n", "hangNoSpace\t0\n"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("missing bucket output %q in:\n%s", want, stderr.String())
		}
	}
}

func TestRunInvalidUTF8Compatibility(t *testing.T) {
	input := []byte{'h', 'i', 0xff}
	var stdout, stderr bytes.Buffer
	code := run(nil, bytes.NewReader(input), &stdout, &stderr)
	if code != 0 || stdout.Len() == 0 || stderr.Len() != 0 {
		t.Fatalf("default: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--strict-utf8"}, bytes.NewReader(input), &stdout, &stderr)
	if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "not valid UTF-8") {
		t.Fatalf("strict: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunImageAndErrors(t *testing.T) {
	tests := []struct {
		args     []string
		wantCode int
		wantOut  string
	}{
		{[]string{"--image", "1170x2532", "-g", "openai"}, 0, "2304\n"},
		{[]string{"--image", "bad"}, 2, ""},
		{[]string{"--image", "100x100", "extra.txt"}, 2, ""},
		{[]string{"-g", "unknown"}, 2, ""},
		{[]string{"--profile", "multilingual"}, 2, ""},
		{[]string{"--split-cjk-punct"}, 2, ""},
		{[]string{"a", "b"}, 2, ""},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		code := run(tt.args, strings.NewReader("hello"), &stdout, &stderr)
		if code != tt.wantCode || stdout.String() != tt.wantOut {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", tt.args, code, stdout.String(), stderr.String())
		}
		if code != 0 && stderr.Len() == 0 {
			t.Errorf("%v: error had no diagnostic", tt.args)
		}
	}
}

func TestParseDimensions(t *testing.T) {
	w, h, err := parseDimensions("512X768")
	if err != nil || w != 512 || h != 768 {
		t.Fatalf("got %d x %d, %v", w, h, err)
	}
}

func BenchmarkRunText(b *testing.B) {
	text := strings.Repeat("The quick brown fox jumps over the lazy dog. 你好，世界。\n", 1_000)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"estimate", nil},
		{"estimate-with-buckets", []string{"--buckets"}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(text)))
			for b.Loop() {
				if code := run(tc.args, strings.NewReader(text), io.Discard, io.Discard); code != 0 {
					b.Fatalf("run returned %d", code)
				}
			}
		})
	}
}
