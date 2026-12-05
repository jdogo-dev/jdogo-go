package jdogo

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Readers for older layouts. JDogo 1.x text ('|'-separated rows) and the old typed layout
// ('!JDOGO/2 @mode TYPED') must still load (spec 2.1 rule 10.3). This package reads them and never
// writes them.

const (
	typedDocMarker = "!JDOGO/2 @doc"
	typedV1Header  = "!JDOGO/2 @mode TYPED"
)

var (
	v1Object = regexp.MustCompile(`\{[^{}:"]*=`) // 1.x object literal: {key=value}
	v1Number = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
	lineEnd  = regexp.MustCompile(`\r?\n`)
)

// looksV1 reports a marker only the 1.x format writes: a '@' header with '|'-separated rows, a
// {key=value} object, or the headers '@', '@empty[]' and '@nulls[n]'.
func looksV1(text string) bool {
	s := strings.TrimLeft(text, "\uFEFF \t\r\n")
	if !strings.HasPrefix(s, "@") {
		return false
	}
	first, rest, _ := strings.Cut(s, "\n")
	first = strings.TrimSuffix(first, "\r")
	if first == "@" || strings.HasPrefix(first, "@empty[]") || strings.HasPrefix(first, "@nulls[") {
		return true
	}
	return strings.Contains(rest, "|") || v1Object.MatchString(rest)
}

type legacyReader struct {
	maxDepth      int
	maxCollection int
	maxExpansion  int64
}

func (r legacyReader) checkSize(n int) error {
	if n > r.maxCollection {
		return &LimitError{fmt.Sprintf("Collection size %d exceeds the maximum of %d", n, r.maxCollection)}
	}
	return nil
}

// nonEmptyLines splits on line endings and drops empty lines, as the 1.x readers do.
func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range lineEnd.Split(s, -1) {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// decodeV1 reads JDogo 1.x compact text.
func (r legacyReader) decodeV1(text string) (any, error) {
	s := strings.TrimSpace(text)
	switch {
	case s == "" || s == "null" || s == "~":
		return nil, nil
	case s == "@empty[]":
		return []any{}, nil
	case strings.HasPrefix(s, "@nulls[") && strings.HasSuffix(s, "]"):
		return r.nulls(s[len("@nulls[") : len(s)-1])
	case !strings.HasPrefix(s, "@"):
		return r.scalarOrList(s)
	}
	lines := nonEmptyLines(s)
	pipes := false
	for _, l := range lines[1:] {
		pipes = pipes || strings.Contains(l, "|")
	}
	if !pipes {
		if v, err := decodeDocument(s, r.maxDepth, r.maxCollection, r.maxExpansion); err == nil {
			return v, nil
		}
	}
	names := splitEscaped(lines[0][1:], ',')
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	return r.rows(names, lines[1:])
}

func (r legacyReader) nulls(count string) (any, error) {
	n, err := strconv.Atoi(strings.TrimSpace(count))
	if err != nil || n < 0 {
		return []any{}, nil
	}
	if err := r.checkSize(n); err != nil {
		return nil, err
	}
	return make([]any, n), nil
}

func (r legacyReader) scalarOrList(s string) (any, error) {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		if inner == "" {
			return []any{}, nil
		}
		parts := splitEscaped(inner, ',')
		if err := r.checkSize(len(parts)); err != nil {
			return nil, err
		}
		out := make([]any, len(parts))
		for i, p := range parts {
			v, err := r.unescape(strings.TrimSpace(p), 1)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	return r.unescape(s, 1)
}

// rows reads '|'-separated rows under the given field names: one row is an object, several a list.
func (r legacyReader) rows(names, lines []string) (any, error) {
	if err := r.checkSize(len(lines)); err != nil {
		return nil, err
	}
	out := make([]any, 0, len(lines))
	for _, line := range lines {
		if line == "null" {
			out = append(out, nil)
			continue
		}
		cells := splitEscaped(line, '|')
		item := &Object{}
		for i, name := range names {
			cell := "~"
			if i < len(cells) {
				cell = cells[i]
			}
			v, err := r.unescape(cell, 1)
			if err != nil {
				return nil, err
			}
			item.Set(name, v)
		}
		out = append(out, item)
	}
	switch len(out) {
	case 0:
		return []any{}, nil
	case 1:
		return out[0], nil
	}
	return out, nil
}

// unescape reads one 1.x cell.
func (r legacyReader) unescape(tok string, depth int) (any, error) {
	if depth > r.maxDepth {
		return nil, &LimitError{fmt.Sprintf("Maximum recursion depth exceeded: %d > %d", depth, r.maxDepth)}
	}
	switch tok {
	case "", "~", "null":
		return nil, nil
	case `""`:
		return "", nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	if v1Number.MatchString(tok) {
		if isIntegerToken(tok) {
			return integerValue(tok), nil
		}
		f, err := strconv.ParseFloat(tok, 64)
		if err != nil || math.IsInf(f, 0) {
			return nil, &SyntaxError{Msg: fmt.Sprintf("number out of range: %.40s", tok)}
		}
		return f, nil
	}
	if strings.HasPrefix(tok, "[") && strings.HasSuffix(tok, "]") {
		inner := strings.TrimSpace(tok[1 : len(tok)-1])
		out := []any{}
		if inner == "" {
			return out, nil
		}
		for _, p := range splitEscaped(inner, ',') {
			v, err := r.unescape(strings.TrimSpace(p), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	if strings.HasPrefix(tok, "{") && strings.HasSuffix(tok, "}") {
		inner := strings.TrimSpace(tok[1 : len(tok)-1])
		out := &Object{}
		if inner == "" {
			return out, nil
		}
		for _, p := range splitEscaped(inner, ',') {
			k, val, hasValue := strings.Cut(p, "=")
			if !hasValue {
				out.Set(strings.TrimSpace(p), nil)
				continue
			}
			v, err := r.unescape(strings.TrimSpace(val), depth+1)
			if err != nil {
				return nil, err
			}
			out.Set(strings.TrimSpace(k), v)
		}
		return out, nil
	}
	var b strings.Builder
	for i := 0; i < len(tok); i++ {
		if tok[i] == '\\' && i+1 < len(tok) {
			i++
			switch tok[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			default: // '\|', '\\', '\,' and any other escaped character stand for themselves
				b.WriteByte(tok[i])
			}
			continue
		}
		b.WriteByte(tok[i])
	}
	return b.String(), nil
}

// splitEscaped splits on delim outside brackets and braces, keeping backslash escapes in the parts.
func splitEscaped(s string, delim byte) []string {
	var parts []string
	start, bracket, brace := 0, 0, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case c == '[':
			bracket++
		case c == ']':
			bracket = max(0, bracket-1)
		case c == '{':
			brace++
		case c == '}':
			brace = max(0, brace-1)
		case c == delim && bracket == 0 && brace == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// ------------------------------------------------------------------ typed

// decodeTyped reads typed JDogo: '!JDOGO/2 @doc' and a document, as every SDK writes it, or the older
// '!JDOGO/2 @mode TYPED' layout.
func (r legacyReader) decodeTyped(text string) (any, error) {
	for _, marker := range []string{typedDocMarker + "\n", typedDocMarker + "\r\n"} {
		if strings.HasPrefix(text, marker) {
			return decodeDocument(text[len(marker):], r.maxDepth, r.maxCollection, r.maxExpansion)
		}
	}
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, typedV1Header) {
		s = strings.TrimSpace(s[len(typedV1Header):])
	}
	switch {
	case s == "" || s == "null" || s == "~":
		return nil, nil
	case strings.HasPrefix(s, "@list empty"):
		return []any{}, nil
	case strings.HasPrefix(s, "@list nulls"):
		_, count, _ := strings.Cut(s, "count=")
		if words := strings.Fields(count); len(words) > 0 {
			return r.nulls(words[0])
		}
		return []any{}, nil
	}
	lines := nonEmptyLines(s)
	switch {
	case strings.HasPrefix(lines[0], "@type "):
		return r.scalarOrList(strings.TrimSpace(strings.Join(lines[1:], "\n")))
	case !strings.HasPrefix(lines[0], "@fields "):
		return r.unescape(s, 1)
	}
	specs := splitEscaped(strings.TrimSpace(lines[0][len("@fields "):]), ',')
	names := make([]string, len(specs))
	for i, spec := range specs {
		name, _, _ := strings.Cut(strings.TrimSpace(spec), ":")
		names[i] = strings.TrimSpace(name)
	}
	return r.rows(names, lines[1:])
}
