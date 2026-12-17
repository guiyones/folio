package pdf

// cp1252High maps the 27 characters CP1252 places in 0x80–0x9F, which are
// the only WinAnsi codes that do not match their Unicode code point.
var cp1252High = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87,
	'ˆ': 0x88, '‰': 0x89, 'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E,
	'‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97,
	'˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// toWinAnsi converts UTF-8 text to WinAnsi (CP1252), one byte per character.
// Anything the encoding cannot represent, control characters and invalid
// UTF-8 included, becomes '?'.
func toWinAnsi(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		out = append(out, winAnsiByte(r))
	}
	return out
}

// winAnsiByte returns the WinAnsi code of one character, or '?'.
func winAnsiByte(r rune) byte {
	switch {
	case r >= 0x20 && r <= 0x7E, r >= 0xA0 && r <= 0xFF:
		return byte(r)
	}
	if b, ok := cp1252High[r]; ok {
		return b
	}
	return '?'
}
