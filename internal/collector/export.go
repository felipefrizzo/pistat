package collector

// StatFields splits a /proc/<pid>/stat line into fields, correctly handling a
// comm that contains spaces or parentheses by cutting at the last ')' of the
// first parenthesized token.
//
// The returned slice starts with comm (without parentheses), then state and
// the remaining numeric fields in order.
func StatFields(data []byte) ([][]byte, error) {
	return statFields(data)
}

// ClockTicks is the host's USER_HZ.
func ClockTicks() int64 {
	return clockTicks()
}
