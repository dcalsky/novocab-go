#!/usr/bin/env python3
"""novocab: token-count estimation without a tokenizer.

Twenty-two character-class counters, plus a twenty-third the multilingual profile
prices, one left-to-right pass over the code points of a string, and a coefficient
table with one column per tokenizer generation.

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
           "CJK_PUNCT_COEFFICIENTS", "MULTILINGUAL_COEFFICIENTS", "PROFILES",
           "LAT_MARKERS", "GENERATIONS", "IMAGE_SPECS",
           "IMAGE_GENERATIONS", "PROVENANCE", "MULTILINGUAL_PROVENANCE",
           "IMAGE_PROVENANCE"]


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
R_HANG: list[tuple[int, int]] = [(0x3130, 0x318F), (0xAC00, 0xD7AF)]

# CJK punctuation and fullwidth forms. Priced with Han by default; the optional
# 23rd bucket splits them apart.
R_CJK_PUNCT: list[tuple[int, int]] = [
    (0x3000, 0x303F), (0xFE30, 0xFE4F), (0xFF00, 0xFFEF),
]

R_CYRILLIC: list[tuple[int, int]] = [(0x0400, 0x052F), (0x2DE0, 0x2DFF), (0xA640, 0xA69F)]
# Arabic and Hebrew are priced apart. Pooling the two abjads was measured as two
# scripts pulling opposite ways inside one coefficient: on cl100k Arabic ran +25.3%
# biased against Hebrew's -12.9%.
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
# additionally scores here.
R_LATIN_ACCENTED: list[tuple[int, int]] = [
    (0x00C0, 0x00FF), (0x0100, 0x017F), (0x0180, 0x024F), (0x1E00, 0x1EFF),
]

# Every ASCII punctuation and symbol character except U+0027 APOSTROPHE, which is
# the gap between the first two ranges. The apostrophe is excluded because it lives
# inside English words instead of between them; folding it in would make every
# contraction read as a punctuation boundary.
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


def in_ranges(cp: int, ranges: list[tuple[int, int]]) -> bool:
    for lo, hi in ranges:
        if lo <= cp <= hi:
            return True
    return False


def script_of(cp: int) -> str | None:
    """The script class that breaks a word run.

    Eight classes, not four. Greek, Thai and Devanagari share one coefficient and
    are still three distinct classes here, because a Greek run followed by a Thai
    run has to count as two words. None means Latin or uncategorised.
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
    # General category Mn only. Adding Mc was tested and is worse: Thai goes from
    # 4.7% to 16.2% error.
    return unicodedata.category(ch) == "Mn"


BUCKETS: tuple[str, ...] = (
    "ws", "nl", "cjk", "kana", "hang", "cjkPunct", "num", "caps",
    "punct", "punctWide", "punctRun", "emoji",
    "word2", "word35", "word68", "longChars", "camel", "mark",
    "cyr", "latacc", "arb", "heb", "other", "latMark",
)

# The `latMark` bucket, which the default coefficient table does not price and the
# `multilingual` profile does. Six letter patterns, each paired with the minimum word
# length at which it is allowed to fire.
#
# `^` and `$` anchor the word: `^k` is "the word starts with k", `en$` is "the word ends
# in en", and `ei` is "the pair occurs anywhere inside it". `#` stands for any letter the
# ASCII fold leaves outside a-z, which on Latin-script text is an accented letter, so `#r`
# is "an accented letter immediately followed by r".
#
# The length gates are load-bearing and not cosmetic. Ungated, `i$` fires on 8.9% of
# running Vietnamese words against a 3.6% median across the European target languages, and
# a Vietnamese chunk carries 737 Latin words. A gate at 5 code points removes 88% of the
# Vietnamese i-final words and keeps 48 to 78% of the European ones, because Vietnamese
# syllables are short and European words are not.
#
# A word scores once per pattern it carries and never twice for the same pattern, so one
# word adds at most 6. Length is code points in the run, the same length the word buckets
# are cut on, and a gate of 1 admits every word.
LAT_MARKERS: tuple[tuple[str, int], ...] = (
    ("#r", 1), ("^k", 6), ("a$", 5), ("ei", 6), ("i$", 5), ("en$", 6),
)


def _fold(cp: int) -> int:
    """Case-fold ASCII A-Z and nothing else.

    Deliberately not str.lower(). Unicode lowercasing can change a string's length
    (U+0130 lowercases to two code points) and would let an accented letter fold onto an
    ASCII one, which would make a marker fire on a word the fit never saw it fire on.
    Every code point outside A-Z is left alone and therefore matches no marker.
    """
    return cp + 32 if 0x41 <= cp <= 0x5A else cp


def bucket_counts(text: str) -> dict[str, int]:
    """One left-to-right pass over code points. Returns the raw bucket counts.

    Every code point lands in exactly one bucket, with three declared exceptions.
    `punctWide` and `punctRun` ride on top of `punct`, and `latacc` rides on top of
    the Latin word buckets. Those three surcharges are the only places a code point
    is charged twice, and estimate() accounts for all three.
    """
    b = dict.fromkeys(BUCKETS, 0)
    cps = [ord(ch) for ch in text]
    n = len(cps)
    i = 0
    while i < n:
        cp = cps[i]

        # 1. Whitespace. A run of any length is one `ws` unit; `nl` separately
        #    counts the U+000A inside that run.
        if in_ranges(cp, R_SPACE):
            j = i
            while j < n and in_ranges(cps[j], R_SPACE):
                if cps[j] == NEWLINE:
                    b["nl"] += 1
                j += 1
            b["ws"] += 1
            i = j
            continue

        sc = script_of(cp)

        # 2. CJK. One character, one unit, no runs.
        if sc == "cjk":
            if in_ranges(cp, R_KANA):
                b["kana"] += 1
            elif in_ranges(cp, R_HANG):
                b["hang"] += 1
            else:
                b["cjk"] += 1
            i += 1
            continue
        if sc == "cjkp":
            b["cjkPunct"] += 1
            i += 1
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

        # 5. Words: a maximal run of letters in one script class.
        if _is_letter(text[i]):
            j = i
            while j < n:
                q = cps[j]
                if not _is_letter(text[j]):
                    break
                if script_of(q) != sc:
                    break
                # Latin-class runs stop at U+2000. Above it lie letterlike symbols
                # and enclosed forms that are alphabetic but do not behave as word
                # characters for any tokenizer measured.
                if sc is None and q >= 0x2000:
                    break
                j += 1
            if j == i:
                # An alphabetic code point that begins no word under these rules,
                # such as U+2102 DOUBLE-STRUCK CAPITAL C. Treat it as one wide
                # punctuation character. Without this guard the pointer never moves.
                b["punct"] += 1
                b["punctWide"] += 1
                i += 1
                continue

            length = j - i
            if sc == "cyr":
                b["cyr"] += length
            elif sc == "arb":
                b["arb"] += length
            elif sc == "heb":
                b["heb"] += length
            elif sc is not None:
                b["other"] += length          # Greek, Thai, Devanagari
            else:
                # The accent surcharge is counted across the whole run and before
                # the ALL-CAPS branch, because an accented ALL-CAPS word is still an
                # accented word.
                for k in range(i, j):
                    if in_ranges(cps[k], R_LATIN_ACCENTED):
                        b["latacc"] += 1
                # `latMark`, scored here for the same reason `latacc` is: it is a
                # property of the whole run, ALL-CAPS words included. See LAT_MARKERS
                # for the six patterns and their length gates.
                has_hash_r = has_ei = False
                for k in range(i, j - 1):
                    c0 = _fold(cps[k])
                    c1 = _fold(cps[k + 1])
                    if c1 == 0x72 and not 0x61 <= c0 <= 0x7A:     # #r
                        has_hash_r = True
                    if c0 == 0x65 and c1 == 0x69:                 # ei
                        has_ei = True
                last = _fold(cps[j - 1])
                b["latMark"] += (
                    has_hash_r
                    + (length >= 6 and has_ei)
                    + (length >= 6 and _fold(cps[i]) == 0x6B)     # ^k
                    + (length >= 5 and last == 0x61)              # a$
                    + (length >= 5 and last == 0x69)              # i$
                    + (length >= 6 and _fold(cps[j - 2]) == 0x65
                       and last == 0x6E)                          # en$
                )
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
                    if length <= 2:
                        b["word2"] += 1
                    elif length <= 5:
                        b["word35"] += 1
                    elif length <= 8:
                        b["word68"] += 1
                    else:
                        b["longChars"] += length
                    # CamelCase boundaries: an uppercase letter following a cased
                    # non-uppercase one, as in parseConfig and HTTPServer.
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

        # 7. ASCII punctuation, consumed as a run. Every character in the run scores
        #    in `punct`, and the run as a whole scores 1 in `punctRun` however long
        #    it is. Every code point in R_PUNCT_RUN is below 128, so this branch
        #    never touches `punctWide`.
        if in_ranges(cp, R_PUNCT_RUN):
            j = i
            while j < n and in_ranges(cps[j], R_PUNCT_RUN):
                b["punct"] += 1
                j += 1
            b["punctRun"] += 1
            i = j
            continue

        # 8. Everything else is punctuation. Non-ASCII additionally scores the
        #    `punctWide` surcharge.
        b["punct"] += 1
        if cp >= 128:
            b["punctWide"] += 1
        i += 1
    return b


# --- coefficients -----------------------------------------------------------
#
# Fitted 2026-08-29 by non-negative least squares on 808 chunks, 2,160,395
# characters, against five tokenizers, with five-fold cross-validation grouped by
# source. One shared feature set serves all five generations; only the floats
# differ. That is measured and not assumed: per-generation feature sets were
# scored and lose on both Claude columns.
#
# A coefficient of exactly 0 is not a rounding artefact. It means the fit could
# find no use for that bucket on that generation. Exactly one lands there in this
# table: punctWide on o200k.

COEFFICIENTS: dict[str, dict[str, float]] = {
    # claude-opus-4-7, claude-opus-4-8, claude-opus-5, claude-sonnet-5,
    # claude-fable-5: measured token-identical on 81,744 tokens.
    "claude": {
        "ws": 0.15082, "nl": 0.88951, "cjk": 1.14050, "kana": 0.81266,
        "hang": 1.33051, "num": 1.64130, "caps": 0.88050, "punct": 0.30109,
        "punctWide": 0.30750, "punctRun": 0.94150, "emoji": 5.67236,
        "word2": 0.42890, "word35": 1.25169, "word68": 2.06196,
        "longChars": 0.32142, "camel": 1.81557, "mark": 1.71751,
        "cyr": 0.37246, "latacc": 1.09752, "arb": 0.73599, "heb": 0.77411,
        "other": 0.72418,
    },
    # claude-sonnet-4-5, claude-haiku-4-5: the older tokenizer family.
    "claude-legacy": {
        "ws": 0.21966, "nl": 1.09437, "cjk": 1.13777, "kana": 0.81275,
        "hang": 1.31089, "num": 1.57510, "caps": 0.39795, "punct": 0.13921,
        "punctWide": 0.24288, "punctRun": 0.97765, "emoji": 4.88216,
        "word2": 0.38281, "word35": 0.92090, "word68": 1.09653,
        "longChars": 0.11396, "camel": 1.84319, "mark": 1.73718,
        "cyr": 0.36422, "latacc": 1.12890, "arb": 0.72180, "heb": 0.76283,
        "other": 0.71339,
    },
    # OpenAI o200k_base: GPT-4o, GPT-4.1, GPT-5.x, o1/o3/o4-mini.
    "o200k": {
        "ws": 0.20807, "nl": 0.87552, "cjk": 0.85869, "kana": 0.78964,
        "hang": 0.73488, "num": 1.27501, "caps": 0.17197, "punct": 0.10887,
        "punctWide": 0.00000, "punctRun": 0.63549, "emoji": 3.90532,
        "word2": 0.91323, "word35": 0.88736, "word68": 0.82891,
        "longChars": 0.14146, "camel": 0.90845, "mark": 0.63148,
        "cyr": 0.24104, "latacc": 0.11085, "arb": 0.32115, "heb": 0.41437,
        "other": 0.37851,
    },
    # OpenAI cl100k_base: GPT-4, GPT-3.5-turbo, text-embedding-3-*.
    "cl100k": {
        "ws": 0.26741, "nl": 0.98286, "cjk": 1.29798, "kana": 1.03003,
        "hang": 1.23908, "num": 0.84841, "caps": 0.17286, "punct": 0.15759,
        "punctWide": 1.68743, "punctRun": 0.56427, "emoji": 2.47126,
        "word2": 1.11275, "word35": 0.81344, "word68": 0.59397,
        "longChars": 0.15955, "camel": 0.37484, "mark": 1.03969,
        "cyr": 0.47875, "latacc": 0.97388, "arb": 0.76789, "heb": 1.12564,
        "other": 0.99794,
    },
    # Google. The underlying artefact is the gemma3 SentencePiece model, 262,144
    # pieces, shared by every generative model the API serves and by the Gemma
    # open weights. Not gemini-embedding-*, which uses a different tokenizer.
    "gemini": {
        "ws": 0.05273, "nl": 1.42431, "cjk": 0.70727, "kana": 0.46900,
        "hang": 0.70079, "num": 2.04923, "caps": 0.25771, "punct": 0.11437,
        "punctWide": 0.07056, "punctRun": 0.87915, "emoji": 3.58867,
        "word2": 0.85964, "word35": 0.89277, "word68": 1.29285,
        "longChars": 0.09807, "camel": 1.15128, "mark": 0.20149,
        "cyr": 0.24213, "latacc": 0.09373, "arb": 0.37441, "heb": 0.51904,
        "other": 0.40764,
    },
}

GENERATIONS: tuple[str, ...] = tuple(COEFFICIENTS)

# Optional 23rd bucket: CJK punctuation and fullwidth forms priced apart from
# ideographs. Off by default because it is worth under the decision bar on all
# five generations and is negative on both OpenAI columns. Worth turning on if
# your text is dense in fullwidth punctuation.
CJK_PUNCT_COEFFICIENTS: dict[str, dict[str, float]] = {
    "claude": {"cjk": 1.00494, "cjkPunct": 2.56856},
    "claude-legacy": {"cjk": 1.01816, "cjkPunct": 2.39782},
    "o200k": {"cjk": 0.76445, "cjkPunct": 1.84569},
    "cl100k": {"cjk": 1.23216, "cjkPunct": 1.99136},
    "gemini": {"cjk": 0.56341, "cjkPunct": 2.22289},
}

# --- the multilingual profile ------------------------------------------------
#
# A second coefficient set, not a replacement. The default table above is fitted on 808
# chunks in 11 Wikipedia languages plus 7 file registers, and it under-counts continental
# European prose by about a fifth. This one is fitted on that corpus plus 288 chunks of
# German, French, Spanish, Italian, Portuguese, Czech, Polish, Turkish and Dutch
# Wikipedia, 32 per language, and it prices the 23rd bucket `latMark`.
#
# The two are the two honest points on a measured trade-off, not a better and a worse
# table. Held out, Claude 4.7+, default > multilingual:
#
#   European prose, 20,895 chunks       20.70 > 8.10    the multilingual profile wins
#   Wikipedia in 39 languages           19.50 > 10.48   the multilingual profile wins
#   the 1,287-chunk validation set      11.82 > 6.72    the multilingual profile wins
#   English Wikipedia                   10.56 > 8.17    the multilingual profile wins
#   source code                          7.77 > 7.75    even, 0.02 apart
#   the calibration corpus, out of fold  5.40 > 5.32    even, under the 0.1 noise floor
#   strings under 250 characters         7.22 > 7.07    the multilingual profile by 0.15
#
# On o200k, cl100k and Gemini the profile is a European and multilingual-Wikipedia trade
# and not a general improvement. Use it when your text is continental European prose or
# mixed-language Wikipedia-like content. Keep the default for CJK-dominant text and for
# languages the marker set does not serve, which are named in README.md under Limits.
#
# SIX FLOATS ARE DELIBERATELY NOT REFITTED and carry the default column's values exactly:
# ws, nl, punct, punctWide, punctRun and emoji. Those six are identified by the
# calibration corpus's file registers -- telegraph, JSON, markdown, source -- and the
# European extension contains no telegraph, no emoji, no JSON and almost no newlines, so
# refitting them on it moves them without evidence. Measured: letting them move costs the
# calibration corpus 0.28 MAPE points out of fold, takes four home strata past their
# noise instead of one, and drives `emoji` to 1.24 / 0.00 / 1.45 on o200k / cl100k /
# Gemini, which is outside the sanity gate this page publishes.
MULTILINGUAL_COEFFICIENTS: dict[str, dict[str, float]] = {
    "claude": {
        "ws": 0.15082, "nl": 0.88951, "cjk": 1.14310, "kana": 0.81086,
        "hang": 1.33073, "num": 1.52637, "caps": 0.82205, "punct": 0.30109,
        "punctWide": 0.30750, "punctRun": 0.94150, "emoji": 5.67236,
        "word2": 0.73601, "word35": 1.34254, "word68": 1.82737,
        "longChars": 0.34596, "camel": 0.98601, "mark": 1.71420,
        "cyr": 0.37274, "latacc": 0.92756, "arb": 0.73575, "heb": 0.77437,
        "other": 0.72405, "latMark": 3.43702,
    },
    "claude-legacy": {
        "ws": 0.21966, "nl": 1.09437, "cjk": 1.13996, "kana": 0.81084,
        "hang": 1.31086, "num": 1.47540, "caps": 0.38407, "punct": 0.13921,
        "punctWide": 0.24288, "punctRun": 0.97765, "emoji": 4.88216,
        "word2": 0.59266, "word35": 0.84269, "word68": 0.98384,
        "longChars": 0.17420, "camel": 1.05661, "mark": 1.73205,
        "cyr": 0.36438, "latacc": 1.11371, "arb": 0.72164, "heb": 0.76303,
        "other": 0.71322, "latMark": 2.70713,
    },
    "o200k": {
        "ws": 0.20807, "nl": 0.87552, "cjk": 0.85058, "kana": 0.79129,
        "hang": 0.73318, "num": 1.49297, "caps": 0.15776, "punct": 0.10887,
        "punctWide": 0.00000, "punctRun": 0.63549, "emoji": 3.90532,
        "word2": 0.50323, "word35": 0.36867, "word68": 1.69633,
        "longChars": 0.18338, "camel": 0.61205, "mark": 0.62055,
        "cyr": 0.23960, "latacc": 0.54693, "arb": 0.32059, "heb": 0.41248,
        "other": 0.37746, "latMark": 1.30142,
    },
    "cl100k": {
        "ws": 0.26741, "nl": 0.98286, "cjk": 1.29043, "kana": 1.03156,
        "hang": 1.23761, "num": 1.05524, "caps": 0.13703, "punct": 0.15759,
        "punctWide": 1.68743, "punctRun": 0.56427, "emoji": 2.47126,
        "word2": 0.67849, "word35": 0.44266, "word68": 1.30123,
        "longChars": 0.19689, "camel": 0.00000, "mark": 1.02896,
        "cyr": 0.47736, "latacc": 1.30033, "arb": 0.76736, "heb": 1.12379,
        "other": 0.99686, "latMark": 2.10752,
    },
    "gemini": {
        "ws": 0.05273, "nl": 1.42431, "cjk": 0.70238, "kana": 0.46972,
        "hang": 0.69969, "num": 2.15797, "caps": 0.21536, "punct": 0.11437,
        "punctWide": 0.07056, "punctRun": 0.87915, "emoji": 3.58867,
        "word2": 0.70466, "word35": 0.43391, "word68": 1.96863,
        "longChars": 0.15664, "camel": 0.64534, "mark": 0.19169,
        "cyr": 0.24137, "latacc": 0.44270, "arb": 0.37394, "heb": 0.51788,
        "other": 0.40679, "latMark": 1.33791,
    },
}

PROFILES: dict[str, dict[str, dict[str, float]]] = {
    "default": COEFFICIENTS,
    "multilingual": MULTILINGUAL_COEFFICIENTS,
}

# Persist this next to any stored estimate. The floats expire, and an estimate with
# no record of which coefficients produced it cannot be audited later.
PROVENANCE: dict[str, object] = {
    "fitted_on": "2026-08-29",
    "buckets": 22,
    "corpus": "808 chunks, 2,160,395 chars: 456 file content + 352 Wikipedia in 11 languages",
    "instrument": ("anthropic count_tokens; local tiktoken o200k_base and cl100k_base; "
                   "local gemma3 sentencepiece, API-verified 418/418"),
    "cv_mape": {"claude": 5.26, "claude-legacy": 5.29, "o200k": 6.31,
                "cl100k": 5.29, "gemini": 6.04},
}

MULTILINGUAL_PROVENANCE: dict[str, object] = {
    "fitted_on": "2026-08-30",
    "buckets": 23,
    "corpus": ("1,096 chunks, 2,898,907 chars: the 808-chunk calibration corpus plus 288 "
               "Wikipedia chunks in de fr es it pt cs pl tr nl, 32 per language"),
    "instrument": ("ctok fork at fix/opus-4-8-frame for both Claude columns; local "
                   "tiktoken o200k_base and cl100k_base; sha256-pinned gemma3 "
                   "sentencepiece. No token count was re-measured: every one is the "
                   "count the calibration corpus already recorded"),
    "frozen": ["ws", "nl", "punct", "punctWide", "punctRun", "emoji"],
    "markers": LAT_MARKERS,
    "cv_mape_calibration_corpus": {"claude": 5.32, "claude-legacy": 5.34, "o200k": 6.89,
                                   "cl100k": 5.67, "gemini": 6.92},
    "heldout_mape_european": {"claude": 8.10, "claude-legacy": 9.06, "o200k": 9.48,
                              "cl100k": 8.08, "gemini": 8.81},
}


def estimate(text: str, generation: str = "claude", split_cjk_punct: bool = False,
             profile: str = "default") -> int:
    """Estimated token count for `text` under one tokenizer generation.

    `profile` selects the coefficient set. "default" is the shipped table, fitted on 808
    chunks in 11 Wikipedia languages plus 7 file registers. "multilingual" adds nine
    continental European languages and prices the `latMark` bucket. It is the better table
    for continental European prose and for mixed-language encyclopedic text; the default
    stays ahead on CJK-dominant text and on the languages README.md names under Limits.
    See MULTILINGUAL_COEFFICIENTS for the measured trade.
    """
    if not text:
        return 0
    try:
        table = PROFILES[profile]
    except KeyError:
        raise ValueError(f"unknown profile: {profile}") from None
    try:
        c = table[generation]
    except KeyError:
        raise ValueError(f"unknown generation: {generation}") from None
    b = bucket_counts(text)
    total = (
        c["ws"] * b["ws"]
        + c["nl"] * b["nl"]
        + c["kana"] * b["kana"]
        + c["hang"] * b["hang"]
        + c["num"] * b["num"]
        + c["caps"] * b["caps"]
        # `punct` counts every punctuation character including the non-ASCII ones,
        # and `punctWide` counts the non-ASCII ones a second time. Subtracting
        # recovers the two disjoint classes the fit actually saw: ASCII punctuation
        # priced at c["punct"], non-ASCII priced at c["punctWide"].
        + c["punct"] * (b["punct"] - b["punctWide"])
        + c["punctWide"] * b["punctWide"]
        + c["punctRun"] * b["punctRun"]
        + c["emoji"] * b["emoji"]
        + c["word2"] * b["word2"]
        + c["word35"] * b["word35"]
        + c["word68"] * b["word68"]
        + c["longChars"] * b["longChars"]
        + c["camel"] * b["camel"]
        + c["mark"] * b["mark"]
        + c["cyr"] * b["cyr"]
        + c["latacc"] * b["latacc"]
        + c["arb"] * b["arb"]
        + c["heb"] * b["heb"]
        + c["other"] * b["other"]
        # The 23rd bucket exists only in the multilingual profile. The default table has
        # no entry for it, so the term drops out and the default profile is a pure
        # 22-bucket sum.
        + c.get("latMark", 0.0) * b["latMark"]
    )
    if split_cjk_punct:
        s = CJK_PUNCT_COEFFICIENTS[generation]
        total += s["cjk"] * b["cjk"] + s["cjkPunct"] * b["cjkPunct"]
    else:
        total += c["cjk"] * (b["cjk"] + b["cjkPunct"])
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
        "anthropic": "138/138 on real images, 437/438 on synthetic",
        "anthropic-legacy": "157/157 synthetic, not re-validated on real images",
        "gemini": "70/70 held out, 150/150 overall",
        "openai": "24/24 across six models",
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
    # already a whole number. The measurement wins: 24 of 24 probes floored.
    return patches * num // den


def estimate_image_tokens(width: int, height: int,
                          generation: str = "anthropic") -> int:
    """Exact token cost of one image of `width` x `height` pixels.

    Dimensions are the stored pixel dimensions, before any EXIF rotation is
    applied. Every generation below is transpose-invariant, so it does not
    matter which way round they are.

    Verified generations, and what each was verified against:

      anthropic            claude-opus-4-8, claude-opus-5, claude-sonnet-5,
                           claude-fable-5. 138 real images exact, 437 of 438
                           synthetic exact.
      anthropic-legacy     claude-sonnet-4-5, claude-haiku-4-5. Synthetic only,
                           157 exact; never re-validated on real images.
      gemini               gemini-3-flash-preview through gemini-3.7-flash, the
                           -latest aliases, gemini-3.1-pro-preview,
                           gemini-robotics-er-2-preview, gemini-3.5-transcribe.
                           150 probes exact, 70 of them held out.
      gemini-legacy        gemini-2.5-flash, gemma-4-*, the image and omni
                           models, deep-research-*. Flat, 34 probes.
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
    p.add_argument("--split-cjk-punct", action="store_true",
                   help="price CJK punctuation and fullwidth forms apart from ideographs")
    p.add_argument("--profile", default="default", choices=sorted(PROFILES),
                   help="coefficient set: default, or multilingual for continental "
                        "European prose and mixed-language encyclopedic text")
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
        print(estimate(text, args.generation or "claude", args.split_cjk_punct,
                       args.profile))
    except (ValueError, KeyError) as exc:
        print(f"novocab: {exc}", file=sys.stderr)
        return 2
    if args.buckets:
        for name, count in bucket_counts(text).items():
            print(f"{name}\t{count}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
