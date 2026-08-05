package collector

import "github.com/felipefrizzo/pistat/internal/procfs"

// statFields splits a /proc/<pid>/stat line into fields, correctly handling a
// comm that contains spaces or parentheses by cutting at the last ')' of the
// first parenthesized token.
func statFields(data []byte) ([][]byte, error) {
	data = procfs.TrimSpace(data)
	if len(data) == 0 {
		return nil, procfs.ErrSyntax
	}

	// Skip pid.
	_, rest := procfs.NextField(data)

	start := -1
	end := -1
	for i, c := range rest {
		if c == '(' && start < 0 {
			start = i
		}
		if c == ')' {
			end = i
		}
	}
	if start < 0 || end < 0 || end <= start {
		return nil, procfs.ErrSyntax
	}

	fields := [][]byte{rest[start+1 : end]}
	rest = rest[end+1:]

	for len(rest) > 0 {
		var field []byte
		field, rest = procfs.NextField(rest)
		if len(field) == 0 {
			break
		}
		fields = append(fields, field)
	}

	return fields, nil
}
