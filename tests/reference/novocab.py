#!/usr/bin/env python3
"""novocab: token-count estimation without a tokenizer.

One left-to-right pass over the code points of a string fills 62 counters, and a
coefficient table with one column per tokenizer generation prices them. The CJK
punctuation counter is priced at the Han rate, so each column holds 61 floats.

    tokens = max(1, round(sum(count[bucket] * coefficient[bucket])))

No dependencies, no vocabulary file, no network, no cold start. The counting rules
below are the definitions the coefficients were fitted against, so a port that
changes one of them is scoring against floats that no longer describe it. README.md
states every rule in prose and carries the accuracy tables.

Character classes are written as explicit code-point ranges and never as literal
characters. That is not cosmetic. The CJK class contains U+F900, which NFC-normalizes
to U+8C48; any pipeline that normalized a literal form of the class would silently
widen it by 10,368 code points, the Private Use Area included. Hex ranges cannot rot
that way. Classes are also spelled out instead of delegated to str.isspace(),
str.isdigit() or a regex shorthand, because those disagree across languages:
str.isdigit() is true for U+00B2 SUPERSCRIPT TWO and for circled digits, and
JavaScript's \\s matches U+FEFF where str.isspace() does not.
"""

import argparse
import math
import sys
import unicodedata

__all__ = ["bucket_counts", "estimate", "estimate_image_tokens", "COEFFICIENTS",
           "MARKERS", "GENERATIONS", "IMAGE_SPECS",
           "IMAGE_GENERATIONS", "PROVENANCE", "IMAGE_PROVENANCE"]


# --- code-point classes -----------------------------------------------------

# CJK, in the wide sense: Han, kana, Hangul, bopomofo, Yi, compatibility ideographs
# and the astral Han extensions. R_KANA and R_HANG carve out of this list; whatever
# is left over is Han proper. The three lists partition R_CJK exactly.
R_CJK: list[tuple[int, int]] = [
    (0x2E80, 0x2EFF), (0x3040, 0x309F), (0x30A0, 0x30FF), (0x3100, 0x312F),
    (0x3130, 0x318F), (0x31F0, 0x31FF), (0x3400, 0x4DBF), (0x4E00, 0x9FFF),
    (0xA000, 0xA4CF), (0xAC00, 0xD7AF), (0xF900, 0xFAFF), (0x20000, 0x2FA1F),
]
R_KANA: list[tuple[int, int]] = [(0x3040, 0x30FF), (0x31F0, 0x31FF)]
# Hangul compatibility Jamo and Hangul syllables. Conjoining Jamo (U+1100-11FF) are not
# in this class; they are letters below U+2000 and so fall to the Latin-class word rule.
R_HANG: list[tuple[int, int]] = [(0x3130, 0x318F), (0xAC00, 0xD7AF)]

# CJK punctuation and fullwidth forms. Counted in their own `cjkPunct` counter and
# priced at the Han rate: estimate() charges `cjk + cjkPunct` with the one `cjk` float.
# U+3000 IDEOGRAPHIC SPACE is also in R_SPACE, and the whitespace rule runs first.
R_CJK_PUNCT: list[tuple[int, int]] = [
    (0x3000, 0x303F), (0xFE30, 0xFE4F), (0xFF00, 0xFFEF),
]

R_CYRILLIC: list[tuple[int, int]] = [(0x0400, 0x052F), (0x2DE0, 0x2DFF), (0xA640, 0xA69F)]
# Arabic and Hebrew are separate classes with separate prices.
R_ARABIC: list[tuple[int, int]] = [
    (0x0600, 0x06FF), (0x0750, 0x077F), (0x08A0, 0x08FF),
    (0xFB50, 0xFDFF), (0xFE70, 0xFEFF),
]
R_HEBREW: list[tuple[int, int]] = [(0x0590, 0x05FF), (0xFB1D, 0xFB4F)]
R_GREEK: list[tuple[int, int]] = [(0x0370, 0x03FF), (0x1F00, 0x1FFF)]
R_THAI: list[tuple[int, int]] = [(0x0E00, 0x0E7F)]
R_DEVANAGARI: list[tuple[int, int]] = [(0x0900, 0x097F), (0xA8E0, 0xA8FF)]

# Latin letters outside ASCII, counted as a surcharge: an accented letter still
# belongs to its word and still counts toward that word's length bin, and it
# additionally scores in `latacc`.
R_LATIN_ACCENTED: list[tuple[int, int]] = [
    (0x00C0, 0x00FF), (0x0100, 0x017F), (0x0180, 0x024F), (0x1E00, 0x1EFF),
]

# Every ASCII punctuation and symbol character except U+0027 APOSTROPHE, which is
# the gap between the first two ranges. The apostrophe lives inside English words
# instead of between them, so it is priced on its own (`apostrophe`) and never
# joins or breaks a punctuation run.
R_PUNCT_RUN: list[tuple[int, int]] = [
    (0x0021, 0x0026), (0x0028, 0x002F), (0x003A, 0x0040),
    (0x005B, 0x0060), (0x007B, 0x007E),
]

R_SYMBOL: list[tuple[int, int]] = [
    (0x2190, 0x21FF), (0x2200, 0x22FF), (0x2300, 0x23FF), (0x2460, 0x24FF),
    (0x2500, 0x25FF), (0x2600, 0x27BF), (0x2900, 0x297F), (0x2B00, 0x2BFF),
]
# This range already contains regional indicators and skin-tone modifiers.
R_EMOJI: list[tuple[int, int]] = [(0x1F000, 0x1FAFF)]
R_VARIATION: list[tuple[int, int]] = [(0xFE00, 0xFE0F), (0xE0100, 0xE01EF)]

R_SPACE: list[tuple[int, int]] = [
    (0x0009, 0x000D), (0x0020, 0x0020), (0x0085, 0x0085), (0x00A0, 0x00A0),
    (0x1680, 0x1680), (0x2000, 0x200A), (0x2028, 0x2029), (0x202F, 0x202F),
    (0x205F, 0x205F), (0x3000, 0x3000),
]
R_DIGIT: list[tuple[int, int]] = [(0x0030, 0x0039), (0x0660, 0x0669), (0x06F0, 0x06F9)]

ZWJ = 0x200D
NEWLINE = 0x000A
# The R_SPACE code points that break a line. Every other R_SPACE code point is a
# horizontal space, which is what `hangNoSpace` looks for before a Hangul run.
_LINE_BREAKS = (0x0A, 0x0B, 0x0C, 0x0D, 0x85, 0x2028, 0x2029)


def in_ranges(cp: int, ranges: list[tuple[int, int]]) -> bool:
    for lo, hi in ranges:
        if lo <= cp <= hi:
            return True
    return False


def script_of(cp: int) -> str | None:
    """The script class that breaks a word run.

    Eight classes. Greek, Thai and Devanagari share one coefficient and are still
    three distinct classes here, because a Greek run followed by a Thai run has to
    count as two words. None means Latin or uncategorised.
    """
    if in_ranges(cp, R_CJK):
        return "cjk"
    if in_ranges(cp, R_CJK_PUNCT):
        return "cjkp"
    if in_ranges(cp, R_CYRILLIC):
        return "cyr"
    if in_ranges(cp, R_GREEK):
        return "grk"
    if in_ranges(cp, R_ARABIC):
        return "arb"
    if in_ranges(cp, R_HEBREW):
        return "heb"
    if in_ranges(cp, R_THAI):
        return "tha"
    if in_ranges(cp, R_DEVANAGARI):
        return "dev"
    return None


def _is_letter(ch: str) -> bool:
    return unicodedata.category(ch)[0] == "L"


def _is_upper(ch: str) -> bool:
    return unicodedata.category(ch) == "Lu"


def _is_mark(ch: str) -> bool:
    # General category Mn only. Spacing marks (Mc) are not marks here; they fall
    # through to the later rules like any other code point of their category.
    return unicodedata.category(ch) == "Mn"


def _after_space(cps: list[int], j: int) -> bool:
    """True when the code point before index j is a horizontal space: in R_SPACE and
    not a line break. The start of the text is not a space."""
    if j == 0:
        return False
    cp = cps[j - 1]
    return cp not in _LINE_BREAKS and in_ranges(cp, R_SPACE)


# The buckets, in the order bucket_counts() returns them. Every bucket except
# `cjkPunct` has its own float in each column of COEFFICIENTS; `cjkPunct` is priced
# with the `cjk` float.
#
#   ws nl wsChars indent        whitespace runs, newlines in them, their code points,
#                               runs that carry on past their last newline
#   cjk kana hang               Han, kana and Hangul code points
#   cjkPunct fullwidth          CJK punctuation code points; the U+FF00-FFEF and the
#   cjkPunctStd                 U+3000-303F subsets of them
#   cjkRuns                     maximal runs of CJK and CJK punctuation code points
#   hangNoSpace                 maximal Hangul runs not preceded by a horizontal space
#   mark                        combining marks (general category Mn)
#   num                         digit groups of at most three
#   cyr arb heb other           letters of Cyrillic, Arabic, Hebrew, and Greek/Thai/
#                               Devanagari words
#   arbWords                    Arabic words
#   latChars latacc latOther    letters of Latin-class words; the accented ones; the
#                               ones at or above U+0250 outside the accented ranges
#   caps                        letters of ALL-CAPS Latin words
#   word2 word35 word68         Latin words of 1-2, 3-5 and 6-8 letters, not ALL-CAPS
#   longChars                   letters of Latin words of 9 or more, not ALL-CAPS
#   title2 title35 title68      the same words when the first letter is uppercase
#   titleChars
#   acc68                       6-8 letter words carrying an accented letter
#   camel                       lowercase-to-uppercase boundaries inside a word
#   mk:*                        letter markers, one bucket each (MARKERS)
#   emoji                       emoji, symbols, ZWJ and variation selectors
#   punct punctWide             punctuation code points; the ones at or above U+0080
#   punctRun punctRun3          ASCII punctuation runs; the runs of three or more
#   underscore comma            U+005F and U+002C inside those runs
#   apostrophe dashWide         U+0027; U+2010-2015
BUCKETS: tuple[str, ...] = (
    'ws', 'nl', 'cjk', 'kana', 'hang', 'cjkPunct', 'num', 'caps', 'punct', 'punctWide',
    'punctRun', 'emoji', 'word2', 'word35', 'word68', 'longChars', 'camel', 'mark', 'cyr',
    'latacc', 'arb', 'heb', 'other', 'title2', 'title35', 'title68', 'titleChars', 'acc68',
    'latChars', 'latOther', 'indent', 'wsChars', 'cjkRuns', 'fullwidth', 'cjkPunctStd',
    'punctRun3', 'underscore', 'comma', 'apostrophe', 'dashWide', 'arbWords', 'mk:^k:ge5',
    'mk:ik', 'mk:ak:ge5', 'mk:i$:ge6', 'mk:ek', 'mk:a$:plain', 'mk:ko', 'mk:i$:ge5:plain',
    'mk:en$', 'mk:#s', 'mk:#l:ge5:plain', 'mk:aa', 'mk:a$:ge5:plain', 'mk:^sa', 'mk:ne:ge5',
    'mk:^ka:ge6:plain', 'mk:rz', 'mk:ar:ge6:plain', 'mk:zs:plain', 'mk:sz:plain',
    'hangNoSpace',
)

# Letter markers. Each entry is (bucket, pattern, minimum word length, unaccented words only).
# A Latin-class word run, ALL-CAPS included, is folded to a-z with every other letter written
# as `#`; `^` and `$` anchor the word. A word scores 1 in a marker's bucket when the pattern
# occurs in "^" + folded + "$", the word is at least the minimum length in code points, and,
# for an unaccented-only marker, no code point of the word is in R_LATIN_ACCENTED. A word can
# score in several markers, and at most once in each.
MARKERS: tuple[tuple[str, str, int, bool], ...] = (
    ('mk:^k:ge5', '^k', 5, False),
    ('mk:ik', 'ik', 1, False),
    ('mk:ak:ge5', 'ak', 5, False),
    ('mk:i$:ge6', 'i$', 6, False),
    ('mk:ek', 'ek', 1, False),
    ('mk:a$:plain', 'a$', 1, True),
    ('mk:ko', 'ko', 1, False),
    ('mk:i$:ge5:plain', 'i$', 5, True),
    ('mk:en$', 'en$', 1, False),
    ('mk:#s', '#s', 1, False),
    ('mk:#l:ge5:plain', '#l', 5, True),
    ('mk:aa', 'aa', 1, False),
    ('mk:a$:ge5:plain', 'a$', 5, True),
    ('mk:^sa', '^sa', 1, False),
    ('mk:ne:ge5', 'ne', 5, False),
    ('mk:^ka:ge6:plain', '^ka', 6, True),
    ('mk:rz', 'rz', 1, False),
    ('mk:ar:ge6:plain', 'ar', 6, True),
    ('mk:zs:plain', 'zs', 1, True),
    ('mk:sz:plain', 'sz', 1, True),
)


def _fold(cp: int) -> str:
    """ASCII A-Z folded to a-z; every other letter is `#`."""
    if 0x41 <= cp <= 0x5A:
        cp += 32
    return chr(cp) if 0x61 <= cp <= 0x7A else "#"


def bucket_counts(text: str) -> dict[str, int]:
    """One left-to-right pass over code points. Returns the raw bucket counts.

    At each position the first rule that matches consumes one code point or one run,
    and the pass moves on past it. Several buckets are surcharges: they count code
    points or runs that another bucket already prices, and the fit priced each one
    as the extra cost on top of the others."""
    b = dict.fromkeys(BUCKETS, 0)
    cps = [ord(ch) for ch in text]
    n = len(cps)
    i = 0
    while i < n:
        cp = cps[i]

        # 1. Whitespace, consumed as a run. One `ws` per run, `nl` per U+000A in it,
        #    `wsChars` per code point, and `indent` when the run contains a U+000A and
        #    carries on past the last one.
        if in_ranges(cp, R_SPACE):
            j = i
            last_nl = -1
            while j < n and in_ranges(cps[j], R_SPACE):
                if cps[j] == NEWLINE:
                    b["nl"] += 1
                    last_nl = j
                j += 1
            b["ws"] += 1
            b["wsChars"] += j - i
            if 0 <= last_nl < j - 1:
                b["indent"] += 1
            i = j
            continue

        sc = script_of(cp)

        # 2. CJK, consumed as a run of CJK and CJK punctuation code points. One character,
        #    one unit in `kana`, `hang`, `cjk` or `cjkPunct`, and one `cjkRuns` per run.
        #    The first code point of every maximal Hangul run also scores `hangNoSpace`
        #    unless a horizontal space comes right before it.
        if sc == "cjk" or sc == "cjkp":
            j = i
            while j < n and not in_ranges(cps[j], R_SPACE):
                q = cps[j]
                s2 = script_of(q)
                if s2 == "cjk":
                    if in_ranges(q, R_KANA):
                        b["kana"] += 1
                    elif in_ranges(q, R_HANG):
                        b["hang"] += 1
                        if (j == 0 or not in_ranges(cps[j - 1], R_HANG)) \
                                and not _after_space(cps, j):
                            b["hangNoSpace"] += 1
                    else:
                        b["cjk"] += 1
                elif s2 == "cjkp":
                    b["cjkPunct"] += 1
                    if 0xFF00 <= q <= 0xFFEF:
                        b["fullwidth"] += 1
                    elif 0x3000 <= q <= 0x303F:
                        b["cjkPunctStd"] += 1
                else:
                    break
                j += 1
            b["cjkRuns"] += 1
            i = j
            continue

        # 3. Combining marks stand alone and never count toward a word's length.
        if _is_mark(text[i]):
            b["mark"] += 1
            i += 1
            continue

        # 4. Digits chunk in groups of at most three.
        if in_ranges(cp, R_DIGIT):
            j = i
            while j < n and in_ranges(cps[j], R_DIGIT):
                j += 1
            b["num"] += -(-(j - i) // 3)
            i = j
            continue

        # 5. Words: a maximal run of letters in one script class. A Latin-class run also
        #    stops at a code point at or above U+2000; if that leaves the run empty, the
        #    code point is one wide punctuation character.
        if _is_letter(text[i]):
            j = i
            while j < n:
                q = cps[j]
                if not _is_letter(text[j]):
                    break
                if script_of(q) != sc:
                    break
                if sc is None and q >= 0x2000:
                    break
                j += 1
            if j == i:
                b["punct"] += 1
                b["punctWide"] += 1
                i += 1
                continue

            length = j - i
            if sc == "cyr":
                b["cyr"] += length
            elif sc == "arb":
                b["arb"] += length
                b["arbWords"] += 1
            elif sc == "heb":
                b["heb"] += length
            elif sc is not None:
                b["other"] += length          # Greek, Thai, Devanagari
            else:
                # A Latin-class word. The surcharges below apply to every such word,
                # ALL-CAPS included: accented letters, letters at or above U+0250
                # outside the accented ranges, the letter count and the markers.
                acc = 0
                for k in range(i, j):
                    if in_ranges(cps[k], R_LATIN_ACCENTED):
                        acc += 1
                    elif cps[k] >= 0x0250:
                        b["latOther"] += 1
                b["latacc"] += acc
                b["latChars"] += length
                folded = "^" + "".join(_fold(cps[k]) for k in range(i, j)) + "$"
                for name, pat, minlen, plain in MARKERS:
                    if length >= minlen and not (plain and acc) and pat in folded:
                        b[name] += 1
                # ALL-CAPS: at least two letters, at least one cased, every cased one
                # uppercase. Otherwise the word goes to one length bin, with a title-case
                # surcharge when its first letter is uppercase.
                cased = 0
                upper = 0
                for k in range(i, j):
                    ch = text[k]
                    if ch.lower() != ch.upper():
                        cased += 1
                        if _is_upper(ch):
                            upper += 1
                if length >= 2 and cased > 0 and cased == upper:
                    b["caps"] += length
                else:
                    title = _is_upper(text[i])
                    if length <= 2:
                        b["word2"] += 1
                        if title:
                            b["title2"] += 1
                    elif length <= 5:
                        b["word35"] += 1
                        if title:
                            b["title35"] += 1
                    elif length <= 8:
                        b["word68"] += 1
                        if title:
                            b["title68"] += 1
                        if acc:
                            b["acc68"] += 1
                    else:
                        b["longChars"] += length
                        if title:
                            b["titleChars"] += length
                    for k in range(i + 1, j):
                        cur = text[k]
                        prv = text[k - 1]
                        if _is_upper(cur) and prv.lower() != prv.upper() and not _is_upper(prv):
                            b["camel"] += 1
            i = j
            continue

        # 6. Symbols and emoji share one coefficient.
        if cp == ZWJ or in_ranges(cp, R_VARIATION) or in_ranges(cp, R_EMOJI) \
                or in_ranges(cp, R_SYMBOL):
            b["emoji"] += 1
            i += 1
            continue

        # 7. ASCII punctuation, consumed as a run. One `punct` per code point, one
        #    `punctRun` per run, `punctRun3` when the run has three or more code points.
        if in_ranges(cp, R_PUNCT_RUN):
            j = i
            while j < n and in_ranges(cps[j], R_PUNCT_RUN):
                b["punct"] += 1
                if cps[j] == 0x5F:
                    b["underscore"] += 1
                elif cps[j] == 0x2C:
                    b["comma"] += 1
                j += 1
            b["punctRun"] += 1
            if j - i >= 3:
                b["punctRun3"] += 1
            i = j
            continue

        # 8. Everything else is punctuation. At or above U+0080 it is also wide.
        b["punct"] += 1
        if cp >= 128:
            b["punctWide"] += 1
            if 0x2010 <= cp <= 0x2015:
                b["dashWide"] += 1
        elif cp == 0x27:
            b["apostrophe"] += 1
        i += 1
    return b


# --- coefficients -----------------------------------------------------------
#
# Fitted 2026-09-27 by non-negative least squares (Lawson-Hanson active set, no
# intercept) on 69,648 chunks and 146,320,832 characters: 808 calibration chunks of
# source code, JSON, technical Markdown and prose in 12 languages, 45,629 Wikipedia
# chunks in 29 languages, and 23,211 chunks of published source code. Every true count
# comes from an offline tokenizer: ctok for the two Claude columns, tiktoken for o200k
# and cl100k, the gemma3 SentencePiece model for gemini. Each column has its own row weights:
# (1 / true count) ** p within a block of rows, each block scaled to a fixed share of
# the total (PROVENANCE["weights"]).
#
# `hang` and `hangNoSpace` of the o200k, cl100k and gemini columns come from a second
# stage fitted on the 1,707 of those chunks that contain Hangul, with the column's
# other 59 prices held at their first-stage values (PROVENANCE["hangul_stage"]). The
# two Claude columns take `hang` from the first stage and price `hangNoSpace` at 0.
#
# Five decimal places make every implementation agree bit for bit. They are not five
# significant digits; README.md gives each float's bootstrap standard error.
#
# estimate() sums the terms in the order of each column below. Keep that order in a
# port: a total that lands exactly on .5 rounds to the even neighbour, and a different
# summation order can move it off the boundary.

COEFFICIENTS: dict[str, dict[str, float]] = {
    'claude': {
        'ws': 0.11348, 'nl': 0.48790, 'cjk': 1.08669, 'kana': 0.77593, 'hang': 1.10345,
        'num': 1.33328, 'caps': 0.68524, 'punct': 0.18834, 'punctWide': 0.37180,
        'punctRun': 0.93446, 'emoji': 1.09175, 'word2': 0.85408, 'word35': 0.81459,
        'word68': 1.00346, 'longChars': 0.21416, 'camel': 1.24676, 'mark': 1.59375,
        'cyr': 0.41770, 'latacc': 0.94857, 'arb': 0.62708, 'heb': 0.77702, 'other': 0.74146,
        'title2': 0.68346, 'title35': 1.09174, 'title68': 1.23368, 'titleChars': 0.14419,
        'mk:^k:ge5': 0.59918, 'mk:ik': 2.17489, 'mk:ak:ge5': 2.72113, 'mk:i$:ge6': 0.00000,
        'mk:ek': 0.71555, 'mk:a$:plain': 0.00000, 'indent': 0.76520, 'acc68': 0.72654,
        'mk:ko': 0.25725, 'dashWide': 1.47718, 'mk:i$:ge5:plain': 3.08825, 'cjkRuns': 0.64207,
        'mk:en$': 2.79575, 'mk:#s': 0.00000, 'punctRun3': 0.59501, 'mk:#l:ge5:plain': 14.50232,
        'latChars': 0.07006, 'underscore': 0.23854, 'mk:aa': 4.34797,
        'mk:a$:ge5:plain': 2.13775, 'mk:^sa': 2.99183, 'mk:ne:ge5': 0.75554,
        'mk:^ka:ge6:plain': 4.57584, 'fullwidth': 0.77492, 'comma': 0.22387,
        'apostrophe': 0.63835, 'wsChars': 0.06118, 'mk:rz': 4.35071, 'cjkPunctStd': 0.43979,
        'mk:ar:ge6:plain': 0.39517, 'mk:zs:plain': 14.12831, 'latOther': 2.12780,
        'mk:sz:plain': 0.00000, 'arbWords': 0.56722,
        'hangNoSpace': 0.00000,
    },
    'claude-legacy': {
        'ws': 0.11300, 'nl': 0.57763, 'cjk': 1.12016, 'kana': 0.78319, 'hang': 1.15106,
        'num': 1.34987, 'caps': 0.17351, 'punct': 0.06934, 'punctWide': 0.50113,
        'punctRun': 0.95805, 'emoji': 1.40037, 'word2': 0.72130, 'word35': 0.45559,
        'word68': 0.29530, 'longChars': 0.07481, 'camel': 0.55826, 'mark': 1.49908,
        'cyr': 0.44059, 'latacc': 1.10234, 'arb': 0.62827, 'heb': 0.78812, 'other': 0.75061,
        'title2': 0.26790, 'title35': 0.49613, 'title68': 0.57509, 'titleChars': 0.10689,
        'mk:^k:ge5': 0.90266, 'mk:ik': 1.72017, 'mk:ak:ge5': 2.57722, 'mk:i$:ge6': 0.00000,
        'mk:ek': 0.63899, 'mk:a$:plain': 0.05467, 'indent': 1.08810, 'acc68': 0.50827,
        'mk:ko': 0.47134, 'dashWide': 0.79668, 'mk:i$:ge5:plain': 2.22267, 'cjkRuns': 0.51090,
        'mk:en$': 1.98726, 'mk:#s': 0.00000, 'punctRun3': 0.23358, 'mk:#l:ge5:plain': 13.79551,
        'latChars': 0.08145, 'underscore': 0.08520, 'mk:aa': 2.07190,
        'mk:a$:ge5:plain': 1.42813, 'mk:^sa': 2.05996, 'mk:ne:ge5': 0.74814,
        'mk:^ka:ge6:plain': 3.77208, 'fullwidth': 0.38526, 'comma': 0.10314,
        'apostrophe': 0.65022, 'wsChars': 0.06615, 'mk:rz': 2.10163, 'cjkPunctStd': 0.29782,
        'mk:ar:ge6:plain': 0.48263, 'mk:zs:plain': 1.40536, 'latOther': 3.31747,
        'mk:sz:plain': 0.00000, 'arbWords': 0.58149,
        'hangNoSpace': 0.00000,
    },
    'o200k': {
        'ws': 0.34358, 'nl': 0.45161, 'cjk': 0.82890, 'kana': 0.74088, 'hang': 0.64480,
        'num': 1.04480, 'caps': 0.04141, 'punct': 0.00000, 'punctWide': 0.13630,
        'punctRun': 0.88509, 'emoji': 0.69587, 'word2': 0.50315, 'word35': 0.17313,
        'word68': 0.03078, 'longChars': 0.01369, 'camel': 0.22882, 'mark': 0.47935,
        'cyr': 0.25154, 'latacc': 0.26434, 'arb': 0.13411, 'heb': 0.37436, 'other': 0.35190,
        'title2': 0.19868, 'title35': 0.14187, 'title68': 0.11700, 'titleChars': 0.05872,
        'mk:^k:ge5': 0.71631, 'mk:ik': 1.45316, 'mk:ak:ge5': 0.98102, 'mk:i$:ge6': 0.27580,
        'mk:ek': 2.00436, 'mk:a$:plain': 0.14541, 'indent': 0.44325, 'acc68': 1.77488,
        'mk:ko': 1.66799, 'dashWide': 1.38662, 'mk:i$:ge5:plain': 1.70345, 'cjkRuns': 0.00000,
        'mk:en$': 0.77182, 'mk:#s': 1.86572, 'punctRun3': 0.47380, 'mk:#l:ge5:plain': 4.98245,
        'latChars': 0.09467, 'underscore': 0.00000, 'mk:aa': 0.53432,
        'mk:a$:ge5:plain': 0.84998, 'mk:^sa': 0.30860, 'mk:ne:ge5': 0.32358,
        'mk:^ka:ge6:plain': 2.81650, 'fullwidth': 0.93362, 'comma': 0.18421,
        'apostrophe': 0.26959, 'wsChars': 0.01871, 'mk:rz': 2.23883, 'cjkPunctStd': 0.43897,
        'mk:ar:ge6:plain': 0.33374, 'mk:zs:plain': 6.70646, 'latOther': 2.22737,
        'mk:sz:plain': 2.15175, 'arbWords': 0.80798,
        'hangNoSpace': 0.79129,
    },
    'cl100k': {
        'ws': 0.48690, 'nl': 0.49843, 'cjk': 1.31560, 'kana': 0.95173, 'hang': 1.16344,
        'num': 1.13883, 'caps': 0.00489, 'punct': 0.00000, 'punctWide': 1.22231,
        'punctRun': 0.83240, 'emoji': 0.51514, 'word2': 0.54566, 'word35': 0.15089,
        'word68': 0.00000, 'longChars': 0.07702, 'camel': 0.05776, 'mark': 1.21142,
        'cyr': 0.50001, 'latacc': 1.10909, 'arb': 0.67783, 'heb': 1.07295, 'other': 0.96465,
        'title2': 0.00290, 'title35': 0.15234, 'title68': 0.00000, 'titleChars': 0.04074,
        'mk:^k:ge5': 1.01973, 'mk:ik': 1.68965, 'mk:ak:ge5': 1.45413, 'mk:i$:ge6': 0.78294,
        'mk:ek': 1.90121, 'mk:a$:plain': 0.43201, 'indent': 0.74230, 'acc68': 1.40504,
        'mk:ko': 1.97795, 'dashWide': 0.11021, 'mk:i$:ge5:plain': 2.36279, 'cjkRuns': 0.00000,
        'mk:en$': 1.64837, 'mk:#s': 0.20344, 'punctRun3': 0.53996, 'mk:#l:ge5:plain': 10.44445,
        'latChars': 0.05509, 'underscore': 0.00000, 'mk:aa': 3.45918,
        'mk:a$:ge5:plain': 1.56308, 'mk:^sa': 1.17914, 'mk:ne:ge5': 0.21382,
        'mk:^ka:ge6:plain': 2.97896, 'fullwidth': 0.53640, 'comma': 0.42464,
        'apostrophe': 0.14877, 'wsChars': 0.00000, 'mk:rz': 1.79485, 'cjkPunctStd': 0.39194,
        'mk:ar:ge6:plain': 0.14486, 'mk:zs:plain': 4.64554, 'latOther': 2.53540,
        'mk:sz:plain': 0.98928, 'arbWords': 0.25295,
        'hangNoSpace': 0.82169,
    },
    'gemini': {
        'ws': 0.14403, 'nl': 0.77466, 'cjk': 0.64330, 'kana': 0.43174, 'hang': 0.66300,
        'num': 2.16533, 'caps': 0.13131, 'punct': 0.04979, 'punctWide': 0.10384,
        'punctRun': 0.96071, 'emoji': 0.40797, 'word2': 0.77579, 'word35': 0.61973,
        'word68': 0.57800, 'longChars': 0.09083, 'camel': 0.70234, 'mark': 0.07909,
        'cyr': 0.28850, 'latacc': 0.11857, 'arb': 0.18877, 'heb': 0.49677, 'other': 0.40494,
        'title2': 0.12728, 'title35': 0.08823, 'title68': 0.00000, 'titleChars': 0.03159,
        'mk:^k:ge5': 0.65795, 'mk:ik': 1.23781, 'mk:ak:ge5': 1.02724, 'mk:i$:ge6': 0.67860,
        'mk:ek': 1.34009, 'mk:a$:plain': 0.26652, 'indent': 0.74767, 'acc68': 2.00385,
        'mk:ko': 2.39254, 'dashWide': 1.51938, 'mk:i$:ge5:plain': 1.29880, 'cjkRuns': 0.00000,
        'mk:en$': 1.28897, 'mk:#s': 1.79849, 'punctRun3': 0.07572, 'mk:#l:ge5:plain': 13.43466,
        'latChars': 0.03135, 'underscore': 0.20517, 'mk:aa': 1.52123,
        'mk:a$:ge5:plain': 0.68869, 'mk:^sa': 0.89778, 'mk:ne:ge5': 0.00000,
        'mk:^ka:ge6:plain': 2.11375, 'fullwidth': 1.39800, 'comma': 0.25980,
        'apostrophe': 0.34843, 'wsChars': 0.02348, 'mk:rz': 1.52799, 'cjkPunctStd': 0.88173,
        'mk:ar:ge6:plain': 0.09944, 'mk:zs:plain': 8.64541, 'latOther': 1.54281,
        'mk:sz:plain': 1.50796, 'arbWords': 0.84403,
        'hangNoSpace': 0.53070,
    },
}

GENERATIONS: tuple[str, ...] = tuple(COEFFICIENTS)

PROVENANCE: dict[str, object] = {
    "fitted_on": "2026-09-27",
    "priced_counters": 61,
    "solver": "non-negative least squares, Lawson-Hanson active set, no intercept",
    "corpus": {"chunks": 69648, "characters": 146320832, "calibration": 808,
               "wikipedia": 45629, "wikipedia_languages": 29, "source_code": 23211},
    "blocks": {"cal": "the 808 calibration chunks", "code": "published source code",
               "en": "English and Simple English Wikipedia", "zh": "Chinese Wikipedia",
               "euro": "German, French, Spanish, Italian, Portuguese, Czech, Polish and "
                       "Turkish Wikipedia",
               "hu": "Hungarian Wikipedia",
               "latin": "Catalan, Cebuano, Basque, Malay, Dutch, Norwegian, "
                        "Serbo-Croatian, Uzbek and Vietnamese Wikipedia",
               "nonlatin": "Arabic, Egyptian Arabic, Chechen, Greek, Hebrew, Japanese, "
                           "Korean and Russian Wikipedia"},
    "row_weight": "(1 / true count) ** p within a block; each block scaled so its total "
                  "weight is its share divided by the sum of the shares",
    "weights": {
        "claude": {"p": 1.5, "shares": {"cal": 2.0, "code": 2.0, "en": 0.25, "zh": 0.25, "euro": 1.0, "hu": 0.125, "latin": 0.125, "nonlatin": 0.5}},
        "claude-legacy": {"p": 2.0, "shares": {"cal": 2.0, "code": 0.5, "en": 1.0, "zh": 0.25, "euro": 2.0, "hu": 0.25, "latin": 0.5, "nonlatin": 0.5}},
        "o200k": {"p": 2.0, "shares": {"cal": 1.0, "code": 1.0, "en": 4.0, "zh": 2.0, "euro": 0.5, "hu": 0.125, "latin": 1.0, "nonlatin": 0.125}},
        "cl100k": {"p": 1.5, "shares": {"cal": 2.0, "code": 1.0, "en": 1.0, "zh": 1.0, "euro": 0.25, "hu": 1.0, "latin": 0.5, "nonlatin": 1.0}},
        "gemini": {"p": 1.5, "shares": {"cal": 1.0, "code": 4.0, "en": 2.0, "zh": 1.0, "euro": 0.5, "hu": 1.0, "latin": 0.5, "nonlatin": 1.0}},
    },
    "hangul_stage": {
        "rows": "the 1,707 fitting chunks that contain a code point of R_HANG",
        "groups": ["Korean Wikipedia", "calibration Korean Wikipedia",
                   "calibration Korean plaintext extracts", "source code",
                   "other-language Wikipedia", "other calibration chunks"],
        "group_weight": "each group's share split evenly over its rows; share 1, or "
                        "korean_wikipedia_share for Korean Wikipedia",
        "fit": {"claude": None, "claude-legacy": None,
                "o200k": {"korean_wikipedia_share": 1, "loss": "squared relative error"},
                "cl100k": {"korean_wikipedia_share": 4, "loss": "absolute relative error"},
                "gemini": {"korean_wikipedia_share": 4, "loss": "absolute relative error"}},
    },
    "markers": MARKERS,
}


def estimate(text: str, generation: str = "claude") -> int:
    """Estimated token count for `text` under one tokenizer generation."""
    if not text:
        return 0
    try:
        c = COEFFICIENTS[generation]
    except KeyError:
        raise ValueError(f"unknown generation: {generation}") from None
    b = bucket_counts(text)
    total = 0.0
    for name, coef in c.items():
        if name == "punct":
            total += coef * (b["punct"] - b["punctWide"])
        elif name == "cjk":
            total += coef * (b["cjk"] + b["cjkPunct"])
        else:
            total += coef * b[name]
    return max(1, round(total))


# --- images -----------------------------------------------------------------
#
# Image pricing is geometry. Measured 2026-08-29 against count_tokens
# (Anthropic), countTokens (Gemini) and usage.prompt_tokens (OpenAI). Payload
# bytes, codec, colour depth, alpha, EXIF orientation and GIF frame count moved
# no vendor's count by a single token, so none of them appears below. A 12 kB
# blank PNG and a 7 MB noise PNG of the same dimensions cost the same.
#
# These are exact formulas, not fitted ones. There are no floats to expire here,
# only constants that a vendor can change.
#
# The three shapes do not resemble each other:
#
#   Anthropic  a 28 px patch grid, capped per axis and again by a total patch
#              budget. Price grows with area until a cap binds, then saturates.
#   Gemini     a fixed token budget spent on an aspect-preserving grid. Price
#              does not depend on pixel dimensions at all, only on aspect ratio.
#              A 1x1 image and an 8000x8000 image both cost 1089 tokens.
#   OpenAI     either a 32 px patch grid times a per-model multiplier, or a
#              512 px tile count plus a base constant, depending on the model.

IMAGE_SPECS: dict[str, dict[str, object]] = {
    # --- Anthropic -----------------------------------------------------------
    # Family A, the gen-5 vision stack: claude-opus-4-8, claude-opus-5,
    # claude-sonnet-5, claude-fable-5. Byte-identical across all four.
    # 92 patches per axis is a 2576 px long edge; 4784 patches is one 2560x1440
    # frame, which is also the most expensive image possible at 4787 tokens.
    "anthropic": {"kind": "anthropic", "patch": 28, "axis_max": 92,
                  "budget": 4784, "const": 3, "round_resize": False},
    # Family B, the gen-4.5 vision stack: claude-sonnet-4-5, claude-haiku-4-5.
    # Same patch, smaller caps, different constant. Ceiling 1572 tokens.
    "anthropic-legacy": {"kind": "anthropic", "patch": 28, "axis_max": 56,
                         "budget": 1568, "const": 4, "round_resize": True},

    # --- Google --------------------------------------------------------------
    # Gemini 3.x, which defaults to MEDIA_RESOLUTION_HIGH. The budget is 1120
    # patches, and 280 / 560 / 1120 are the LOW / MEDIUM / HIGH ladder.
    "gemini": {"kind": "gemini", "budget": 1120},
    # Gemini 2.5, which defaults to MEDIA_RESOLUTION_MEDIUM and charges one flat
    # 258-token tile for any image at all, up to 8000x8000. Under an explicit
    # MEDIA_RESOLUTION_HIGH the same models tile at 258 tokens per tile instead.
    "gemini-legacy": {"kind": "flat", "tokens": 258},

    # --- OpenAI --------------------------------------------------------------
    # Patch models. `multiplier` is exact as a fraction because the API floors
    # the product, so a float would round the wrong way on knife-edge counts.
    # gpt-5.4, gpt-5.4-mini, gpt-5.4-nano at their default detail=high.
    "openai-gpt-5.4": {"kind": "openai-patch", "max_dim": 2048, "budget": 2500,
                       "mult": (6, 5)},
    # gpt-5.2, whose detail=low and detail=high share one profile.
    "openai-gpt-5.2": {"kind": "openai-patch", "max_dim": 2048, "budget": 6144,
                       "mult": (6, 5)},
    # gpt-4.1-mini, same profile as gpt-5.2 with a larger multiplier.
    "openai-gpt-4.1-mini": {"kind": "openai-patch", "max_dim": 2048,
                            "budget": 6144, "mult": (81, 50)},
    # Tile models. detail=low costs `base` alone, whatever the dimensions.
    "openai-gpt-4o": {"kind": "openai-tile", "base": 85, "tile": 170},
    "openai-gpt-5.1": {"kind": "openai-tile", "base": 70, "tile": 140},
    # The base and tile constants already contain gpt-4o-mini's famous ~33x
    # markup. Do not apply it a second time.
    "openai-gpt-4o-mini": {"kind": "openai-tile", "base": 2833, "tile": 5667},
}
IMAGE_SPECS["openai"] = IMAGE_SPECS["openai-gpt-5.4"]

IMAGE_GENERATIONS: tuple[str, ...] = tuple(IMAGE_SPECS)

IMAGE_PROVENANCE: dict[str, object] = {
    "measured_on": "2026-08-29",
    "instrument": ("anthropic /v1/messages/count_tokens; google "
                   "generativelanguage countTokens IMAGE modality; openai "
                   "chat/completions usage.prompt_tokens, marker-subtracted"),
    "exact_rate": {
        "anthropic": "136/136 on real images, 551/552 on synthetic",
        "anthropic-legacy": "186/186 synthetic, not validated on real images",
        "gemini": "275/275 across 13 model ids, 70/70 held out",
        "gemini-legacy": "60/60 across 9 model ids",
        "openai": "23/23 across six models",
    },
}


def _ceil_div(a: int, b: int) -> int:
    return -(-a // b)


def _round_half_up(a: int, b: int) -> int:
    """round(a / b) for positive integers, halves going up. No float involved."""
    return (2 * a + b) // (2 * b)


def _isqrt_of_ratio(num: int, den: int) -> int:
    """floor(sqrt(num / den)) for positive integers, computed exactly.

    k * k <= num / den is equivalent to k * k <= num // den because k * k is an
    integer, so integer floor division loses nothing here.
    """
    return math.isqrt(num // den)


def _anthropic_tokens(w: int, h: int, s: dict[str, object]) -> int:
    patch: int = s["patch"]          # type: ignore[assignment]
    axis_max: int = s["axis_max"]    # type: ignore[assignment]
    budget: int = s["budget"]        # type: ignore[assignment]
    const: int = s["const"]          # type: ignore[assignment]
    long_edge = patch * axis_max     # 2576 px on family A, 1568 px on family B

    # Stage 1: a hard long-edge resize, both dimensions rounded to whole pixels.
    if max(w, h) > long_edge:
        big = max(w, h)
        w = max(1, _round_half_up(w * long_edge, big))
        h = max(1, _round_half_up(h * long_edge, big))

    # Stage 2: the patch grid, if it fits the total budget.
    pw = _ceil_div(w, patch)
    ph = _ceil_div(h, patch)
    if pw <= axis_max and ph <= axis_max and pw * ph <= budget:
        return pw * ph + const

    # Over budget: the largest aspect-preserving downscale that still fits.
    # Because patch counts are step functions of the scale, the best scale
    # always snaps one axis exactly onto a multiple of the patch size, so trying
    # each snap in turn is enough.
    def other(o: int, k: int, d: int) -> int:
        if s["round_resize"]:
            return _ceil_div(max(1, _round_half_up(o * patch * k, d)), patch)
        return _ceil_div(o * k, d)

    best = 0
    for k in range(1, axis_max + 1):
        if patch * k <= w:
            b = other(h, k, w)
            if 1 <= b <= axis_max and k * b <= budget:
                best = max(best, k * b)
        if patch * k <= h:
            b = other(w, k, h)
            if 1 <= b <= axis_max and k * b <= budget:
                best = max(best, k * b)
    return best + const


def _gemini_tokens(w: int, h: int, budget: int) -> int:
    """A fixed budget spent on the aspect-preserving grid that comes closest.

    The grid is floor(sqrt(budget * w / h)) by floor(sqrt(budget * h / w)),
    which is the integer patch grid of the image rescaled so its area is exactly
    `budget` patches. Note what is absent: w and h enter only as a ratio, so the
    original pixel dimensions never appear in the price.
    """
    pw = _isqrt_of_ratio(budget * w, h)
    ph = _isqrt_of_ratio(budget * h, w)
    # An extreme aspect ratio can floor one axis to zero. One patch is the floor,
    # and the other axis then absorbs whatever is left of the budget.
    if ph < 1:
        return min(max(pw, 1), budget)
    if pw < 1:
        return min(max(ph, 1), budget)
    return pw * ph


def _openai_fit(w: int, h: int, max_dim: int) -> tuple[int, int]:
    """Scale down so neither side exceeds max_dim. Smaller images are untouched."""
    if max(w, h) <= max_dim:
        return w, h
    if w < h:
        return max(1, _round_half_up(w * max_dim, h)), max_dim
    return max_dim, max(1, _round_half_up(h * max_dim, w))


def _openai_tokens(w: int, h: int, s: dict[str, object]) -> int:
    if s["kind"] == "openai-tile":
        # Fit a 2048 px square, then bring the shortest side down to 768 px,
        # then count the 512 px tiles that cover the result.
        w, h = _openai_fit(w, h, 2048)
        if min(w, h) > 768:
            if w < h:
                w, h = 768, (768 * h) // w
            else:
                w, h = (768 * w) // h, 768
        tiles = _ceil_div(w, 512) * _ceil_div(h, 512)
        return s["base"] + tiles * s["tile"]           # type: ignore[operator]

    max_dim: int = s["max_dim"]      # type: ignore[assignment]
    budget: int = s["budget"]        # type: ignore[assignment]
    num, den = s["mult"]             # type: ignore[misc]
    w, h = _openai_fit(w, h, max_dim)
    if _ceil_div(w, 32) * _ceil_div(h, 32) > budget:
        # Shrink proportionally, then pull the scale back down far enough that
        # the grid still fits once the dimensions are truncated to whole pixels.
        t = math.sqrt(32 * 32 * budget / w / h)
        gw = w * t / 32
        gh = h * t / 32
        t *= min(math.floor(gw) / gw, math.floor(gh) / gh)
        w = math.floor(w * t)
        h = math.floor(h * t)
    patches = _ceil_div(w, 32) * _ceil_div(h, 32)
    # The API floors this product. The published rule says round up, and the
    # published worked examples are one token high wherever the product is not
    # already a whole number. The measurement wins: 23 of 23 probes match the floor.
    return patches * num // den


def estimate_image_tokens(width: int, height: int,
                          generation: str = "anthropic") -> int:
    """Exact token cost of one image of `width` x `height` pixels.

    Dimensions are the stored pixel dimensions, before any EXIF rotation is
    applied. Every generation below is transpose-invariant, so it does not
    matter which way round they are.

    Verified generations, and what each was verified against:

      anthropic            claude-opus-4-8, claude-opus-5, claude-sonnet-5,
                           claude-fable-5. 136 real images exact, 551 of 552
                           synthetic exact.
      anthropic-legacy     claude-sonnet-4-5, claude-haiku-4-5. Synthetic only,
                           186 exact; never validated on real images.
      gemini               gemini-3-flash-preview through gemini-3.7-flash, the
                           -latest aliases, gemini-3.1-pro-preview,
                           gemini-robotics-er-2-preview, gemini-3.5-transcribe.
                           275 probes exact, plus 70 of 70 held out.
      gemini-legacy        gemini-2.5-flash, gemma-4-*, the image and omni
                           models, deep-research-*. Flat, 60 probes.
      openai-gpt-5.4       verified on gpt-5.4-nano, 12 probes. gpt-5.4 and
                           gpt-5.4-mini share the documented profile and were
                           not probed.
      openai-gpt-5.2       verified on gpt-5.2, 2 probes.
      openai-gpt-4.1-mini  verified, 3 probes.
      openai-gpt-4o        verified, 3 probes. gpt-4.1 shares the constants and
                           was not probed.
      openai-gpt-5.1       verified, 2 probes. gpt-5 shares the constants and is
                           deprecated.
      openai-gpt-4o-mini   verified, 1 probe.
      openai               an alias for openai-gpt-5.4.

    Documented but not covered here, because no live measurement backs them:
    gpt-5.5 and the gpt-5.6 family, whose default detail carries a 10000-patch
    budget or none at all; the -pro models, which no vendor table lists; and
    every non-default `detail` level except gpt-5.4 detail=low, which was probed
    and does cost more than detail=high.
    """
    if width < 1 or height < 1:
        raise ValueError("width and height must be at least 1 pixel")
    try:
        spec = IMAGE_SPECS[generation]
    except KeyError:
        raise ValueError(f"unknown image generation: {generation}") from None
    kind = spec["kind"]
    if kind == "flat":
        return spec["tokens"]                          # type: ignore[return-value]
    if kind == "anthropic":
        return _anthropic_tokens(width, height, spec)
    if kind == "gemini":
        return _gemini_tokens(width, height, spec["budget"])  # type: ignore[arg-type]
    return _openai_tokens(width, height, spec)


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(description="Estimate a token count without a tokenizer.")
    p.add_argument("file", nargs="?", help="file to read; omit to read stdin")
    p.add_argument("-g", "--generation", default=None,
                   help="tokenizer generation, default claude (" + ", ".join(GENERATIONS)
                        + "); with --image, a vision stack, default anthropic ("
                        + ", ".join(IMAGE_GENERATIONS) + ")")
    p.add_argument("--image", metavar="WxH",
                   help="price one image of these pixel dimensions and exit; "
                        "reads no text and takes no file")
    p.add_argument("--buckets", action="store_true",
                   help="also print the raw bucket counts, one per line")
    args = p.parse_args(argv)

    if args.image:
        try:
            width, height = (int(v) for v in args.image.lower().split("x", 1))
            print(estimate_image_tokens(width, height,
                                        args.generation or "anthropic"))
        except ValueError as exc:
            print(f"novocab: {exc}", file=sys.stderr)
            return 2
        return 0

    if args.file:
        with open(args.file, encoding="utf-8") as fh:
            text = fh.read()
    else:
        text = sys.stdin.read()

    try:
        print(estimate(text, args.generation or "claude"))
    except (ValueError, KeyError) as exc:
        print(f"novocab: {exc}", file=sys.stderr)
        return 2
    if args.buckets:
        for name, count in bucket_counts(text).items():
            print(f"{name}\t{count}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
