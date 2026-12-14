# End-to-end parity corpus

`docs/` contains immutable snapshots of public technical documentation. Exact
source URLs, commits, licenses, byte sizes and SHA-256 digests are recorded in
`docs/SOURCES.json`. Kubernetes documentation is attributed to The Kubernetes
Authors and contributors under CC BY 4.0; the Go README is attributed to The Go
Authors under the repository's BSD-style license.

`reference/novocab.py` is the upstream MIT-licensed Python implementation at
commit `064026432bf5b96882b1e4c3933da0a1f1b9740f`, SHA-256
`66e125cde7d5ce0f71b6ee58486449ccfdb0f581e2abe853b060423ba5583fbe`.

Run the cross-language comparison directly:

```console
python3 tests/e2e_compare.py
```

The comparison requires Python with `unicodedata` 16.0.0 (Python 3.14), matching
the Unicode tables pinned by the Go implementation.

It is also part of the normal Go test suite:

```console
go test ./...
```

The test verifies corpus integrity, then compares all 62 raw counters (including
exact bucket ordering) and all five tokenizer generations for every document.
