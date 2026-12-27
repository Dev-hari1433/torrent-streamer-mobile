package streamserver

import (
	"strconv"
	"strings"
)

type rangeResult int

const (
	rangeNone          rangeResult = iota // serve the whole file with 200
	rangeOK                               // serve [start, end] with 206
	rangeUnsatisfiable                    // 416
)

// parseRange implements the table in CONTRACTS section 2.3 for a file of the given
// size. end is inclusive.
func parseRange(h string, size int64) (start, end int64, _ rangeResult) {
	spec, ok := strings.CutPrefix(h, "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0, 0, rangeNone
	}
	first, last, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok || (first == "" && last == "") {
		return 0, 0, rangeNone
	}
	if first == "" {
		n, ok := parsePos(last)
		switch {
		case !ok:
			return 0, 0, rangeNone
		case n == 0 || size == 0:
			return 0, 0, rangeUnsatisfiable
		}
		return max(0, size-n), size - 1, rangeOK
	}
	start, ok = parsePos(first)
	if !ok {
		return 0, 0, rangeNone
	}
	end = size - 1
	if last != "" {
		e, ok := parsePos(last)
		if !ok || e < start {
			return 0, 0, rangeNone
		}
		end = min(e, end)
	}
	if start >= size {
		return 0, 0, rangeUnsatisfiable
	}
	return start, end, rangeOK
}

func parsePos(s string) (int64, bool) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}
