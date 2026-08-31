# End-to-end parity corpus

`docs/` contains immutable snapshots of public technical documentation. Exact
source URLs, commits, licenses, byte sizes and SHA-256 digests are recorded in
`docs/SOURCES.json`. Kubernetes documentation is attributed to The Kubernetes
Authors and contributors under CC BY 4.0; the Go README is attributed to The Go
Authors under the repository's BSD-style license.

`reference/novocab.py` is the upstream MIT-licensed Python implementation at
commit `3fc5d196045ea8d742d0db4148d1b08e5fa76fad`, SHA-256
`41dcf7afcd06afc25feadf334e41d7a80c2fa1d9ed52d0933229758c93a29fc1`.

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

The test verifies corpus integrity, then compares all 24 raw counters and all
20 combinations of five tokenizer generations, two coefficient profiles and
the CJK-punctuation split switch for every document.
