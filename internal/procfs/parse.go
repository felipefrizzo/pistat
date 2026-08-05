package procfs

import "errors"

// ErrSyntax is returned when a kernel file does not have the shape the caller
// expects. It is deliberately vague: the caller reports which file failed.
var ErrSyntax = errors.New("unexpected format")

// NextLine splits b at the first newline. The newline is discarded. When b
// holds no newline the whole of b is returned as the line and rest is empty.
func NextLine(b []byte) (line, rest []byte) {
	for i := range b {
		if b[i] == '\n' {
			return b[:i], b[i+1:]
		}
	}
	return b, nil
}

// NextField returns the first space- or tab-delimited field of b along with
// everything after it. Leading separators are skipped. Both results are empty
// when b holds no field.
func NextField(b []byte) (field, rest []byte) {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
		i++
	}

	start := i
	for i < len(b) && b[i] != ' ' && b[i] != '\t' {
		i++
	}

	return b[start:i], b[i:]
}

// TrimSpace removes leading and trailing spaces, tabs, newlines and carriage
// returns. Unlike bytes.TrimSpace it does not consider Unicode.
func TrimSpace(b []byte) []byte {
	start := 0
	for start < len(b) && isSpace(b[start]) {
		start++
	}

	end := len(b)
	for end > start && isSpace(b[end-1]) {
		end--
	}

	return b[start:end]
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// ParseUint parses a base-10 unsigned integer without allocating.
func ParseUint(b []byte) (uint64, error) {
	b = TrimSpace(b)
	if len(b) == 0 {
		return 0, ErrSyntax
	}

	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, ErrSyntax
		}
		n = n*10 + uint64(c-'0')
	}

	return n, nil
}

// ParseInt parses a base-10 signed integer without allocating. Thermal zones
// can legitimately report negative millidegrees.
func ParseInt(b []byte) (int64, error) {
	b = TrimSpace(b)
	if len(b) == 0 {
		return 0, ErrSyntax
	}

	negative := false
	if b[0] == '-' || b[0] == '+' {
		negative = b[0] == '-'
		b = b[1:]
	}

	n, err := ParseUint(b)
	if err != nil {
		return 0, err
	}

	if negative {
		return -int64(n), nil
	}
	return int64(n), nil
}
