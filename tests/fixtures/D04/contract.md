# D04-T: pure nickname contract

`nickname.Normalize(input string) (nickname.Normalized, error)` is a pure,
deterministic boundary. It makes no SQL, network, filesystem, callback, or
profile-creation call. Its only successful output has the NFC display spelling
and the `nickname-v1-unicode15` lookup key. The output is the zero value on
every error.

`ErrInvalidUTF8` rejects malformed byte sequences in a Go string.
`ErrInvalidLength` rejects fewer than 2 or more than 24 code points after
trimming only U+0020 at both ends and NFC. `ErrInvalidAlphabet` rejects every
remaining code point outside Unicode-15 Latin/Cyrillic letters, ASCII digits,
U+0020, U+002D, and U+005F. `ErrNotImplemented` exists only in the D04-T
declaration shell and must disappear from successful behavioral execution when
D04-C supplies the algorithm.

The normalizer has no resource-creation surface. Thus D04-K03 is expressed as
the observable boundary: rejected input has no display or key usable by S01 or
D05. Profile creation, the one-time 100-currency grant, sessions, and durable
profile writes are downstream work and are deliberately not simulated here.

Expected examples are literal data in
`server/internal/identity/nickname/testdata/documented_examples.json`, sourced
from product ACC-05/05a/05b, technical section 7.1, and accepted D-25. A
separate fixture-consistency test checks every literal post-NFC display and its
2–24-code-point length before the future normalizer is asked to satisfy it.
The pinned-table control verifies Unicode 15.0.0 script/category membership for
Latin Lu/Ll/Lt/Lm/Lo and Cyrillic Lu/Ll/Lm/Lo probes, including supplementary
Latin and later Cyrillic. It also proves NFC is not NFKC with a fullwidth Latin
letter, and the executable refusals keep digits and separators ASCII-only.
