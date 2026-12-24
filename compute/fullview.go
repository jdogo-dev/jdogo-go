package compute

import (
	"errors"
	"strconv"
	"strings"

	jdogo "github.com/jdogo-dev/jdogo-go/v3"
)

// FormatFullPrompt builds the compute prompt with the data itself instead of the schema card:
// Instruction, the data as readable JDogo with the instruction that explains it (the AUTO data block
// of the other SDKs' query prompt, with the row count and, from 20 rows, numbered rows) and the
// question. The text is byte for byte the same as format_compute_prompt(question, data, view="full")
// in Python and formatComputePrompt(question, data, "full") in TypeScript and Java. It costs more input
// tokens than FormatPrompt; use it when the model should see the values. The error is EncodeReadable's.
func FormatFullPrompt(question string, data any) (string, error) {
	body, err := jdogo.EncodeReadable(data)
	if err != nil {
		return "", err
	}
	block := layoutCounted(instructionFor(body), body, "")
	if i := strings.Index(block, "\n\nQuestion:"); i >= 0 {
		block = block[:i]
	}
	return Instruction + "\n\n" + strings.TrimSpace(block) + "\n\nQuestion: " + Question(question), nil
}

// The prompt layout and data instruction below follow Python's jdogo/_legible.py (layout_counted,
// instruction_for), TypeScript's and Java's JDogoAI.instructionFor.

const (
	numberRowsFrom = 20
	rowNumberNote  = "Rows are numbered 1., 2., ... to help counting; the numbers are not part of the data, and answers should not quote rows."
	conciseNote    = "JDogo: '@' header (^P prefix, $S suffix), rows newline-separated, '~' null."
	dictNote       = "JDogo: '@' header (dictionary '@v1;v2' indexed 0,1..), rows newline-separated, '~' null."
	constNote      = "'col=V' means every row has value V; that column is not repeated in the rows."
)

// tableRows counts the data rows of a JDogo table payload (lines after the '@' header), or -1 when the
// payload is not a row table.
func tableRows(data string) int {
	if len(data) < 2 || data[0] != '@' || strings.HasPrefix(data, "@=") {
		return -1
	}
	nl := strings.IndexByte(data, '\n')
	if nl < 0 {
		return -1
	}
	return countLines(data[nl+1:])
}

func countLines(s string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if line != "" {
			n++
		}
	}
	return n
}

func rowsWord(n int) string {
	if n == 1 {
		return " row"
	}
	return " rows"
}

// layoutCounted is the AUTO layout: a row table's data label carries the row count, and a table of
// numberRowsFrom rows or more has numbered rows.
func layoutCounted(instruction, data, question string) string {
	rows := tableRows(data)
	head := ""
	if instruction != "" {
		head = instruction + "\n\n"
	}
	if rows < 0 {
		return head + "Data:\n" + data + "\n\nQuestion: " + question
	}
	if rows >= numberRowsFrom {
		lines := strings.Split(data, "\n")
		var b strings.Builder
		b.WriteString(lines[0])
		for i, line := range lines[1:] {
			b.WriteString("\n" + strconv.Itoa(i+1) + ". " + line)
		}
		data = b.String()
		head = rowNumberNote + "\n\n"
		if instruction != "" {
			head = instruction + " " + head
		}
	}
	return head + "Data (" + strconv.Itoa(rows) + rowsWord(rows) + "):\n" + data + "\n\nQuestion: " + question
}

func countText(rows int) string {
	if rows < 2 {
		return strconv.Itoa(rows) + rowsWord(rows)
	}
	return "all " + strconv.Itoa(rows) + " rows (the complete result; nothing was left out)"
}

// instructionFor is the plain-language instruction naming only the header features the payload uses.
func instructionFor(payload string) string {
	if payload == "" || payload[0] != '@' {
		return conciseNote
	}
	if strings.HasPrefix(payload, "@:") {
		cols := payload[2:]
		if nl := strings.IndexByte(payload, '\n'); nl >= 0 {
			cols = payload[2:nl]
		}
		rows := strings.Count(payload, "\n")
		lead := "Each row lists"
		if cols != "" {
			lead = "Each row starts with " + strings.ReplaceAll(cols, ",", ", ") + " (comma-separated), then lists"
		}
		out := "Data has " + countText(rows) + ", one per line after the '@:' header line. " + lead +
			" only the other fields it has, as name=value separated by spaces; a field not listed is missing from that row."
		if strings.Contains(payload, "=~") || strings.Contains(payload, ",~") {
			out += " '~' is null."
		}
		return out
	}
	header, body := payload[1:], ""
	if nl := strings.IndexByte(payload, '\n'); nl >= 0 {
		header, body = payload[1:nl], payload[nl+1:]
	}
	if strings.Contains(header, ";") {
		return dictNote
	}
	if strings.Contains(header, "+") {
		return conciseNote
	}
	keyed := strings.HasPrefix(header, "{}")
	if keyed {
		header = header[2:]
	}
	specs, err := parseHeader(header)
	if err != nil {
		return conciseNote
	}
	nulls := strings.HasPrefix(body, "~,") || strings.Contains(body, ",~,") || strings.Contains(body, ",~\n") ||
		strings.Contains(body, "\n~,") || strings.HasSuffix(body, ",~")
	lines := strings.Split(body, "\n")
	rows, empty := 0, false
	for _, line := range lines {
		if line != "" {
			rows++
		}
		if strings.HasPrefix(line, ",") || strings.HasSuffix(line, ",") || strings.Contains(line, ",,") {
			empty = true
		}
	}
	var cells, notes []string
	nested := describeHeader(specs, &cells, &notes, "", "")
	var out string
	if nested {
		key := ""
		if keyed {
			key = "key, "
		}
		out = "Data is a table of " + countText(rows) + ", one per line after the '@' header line. Each row's cells, in order: " +
			key + strings.Join(cells, ", ") + "."
	} else {
		out = "Data is a CSV table of " + countText(rows) + ": the first line (after '@') names the columns, then one row per line."
		if keyed {
			out += " '@{}': each row starts with its key name."
		}
	}
	for _, n := range notes {
		out += " " + n
	}
	if nulls {
		out += " '~' is null."
	}
	if empty {
		out += " An empty cell means the row does not have that field."
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// describeHeader names the cells of a row in order (flattened objects by their path) and notes each list,
// wrapped object, constant and affix column, a list or wrapped object before the lists inside it.
func describeHeader(specs []*headerSpec, cells, notes *[]string, rel, abs string) bool {
	nested := false
	for _, s := range specs {
		if s.hasConst {
			if !containsString(*notes, constNote) {
				*notes = append(*notes, constNote)
			}
			continue
		}
		if s.kind == 1 && !s.wrapped {
			nested = true
			describeHeader(s.sub, cells, notes, rel+s.name+".", abs+s.name+".")
			continue
		}
		path := abs + s.name
		name := rel + s.name
		if strings.Contains(name, ",") {
			*cells = append(*cells, `"`+name+`"`)
		} else {
			*cells = append(*cells, name)
		}
		switch {
		case s.kind == 1 || s.kind == 2:
			nested = true
			var sub, inner []string
			describeHeader(s.sub, &sub, &inner, "", path+".")
			if s.kind == 1 {
				*notes = append(*notes, path+" is written as ("+strings.Join(sub, ",")+"), left empty when missing.")
			} else {
				entry := strings.Join(sub, ",")
				if s.wrapped {
					entry = "(" + entry + ") or ~"
				}
				*notes = append(*notes, path+" is a list in [ ] with one entry per ';'; each entry is "+entry+".")
			}
			for _, n := range inner {
				if n != constNote || !containsString(*notes, n) {
					*notes = append(*notes, n)
				}
			}
		case s.prefix != nil || s.suffix != nil:
			var what string
			switch {
			case s.prefix != nil && s.suffix != nil:
				what = "starts with '" + *s.prefix + "' and ends with '" + *s.suffix + "'"
			case s.prefix != nil:
				what = "starts with '" + *s.prefix + "'"
			default:
				what = "ends with '" + *s.suffix + "'"
			}
			*notes = append(*notes, "In column "+path+" (header '"+s.raw+"'), every value "+what+"; the rows leave that part out.")
		}
	}
	return nested
}

type headerSpec struct {
	raw, name      string
	prefix, suffix *string
	hasConst       bool
	kind           int // 0 plain, 1 object, 2 list
	wrapped        bool
	sub            []*headerSpec
}

var errHeader = errors.New("bad header")

func scanHeaderValue(h string, p int, stops string) int {
	depth := 0
	for p < len(h) {
		c := h[p]
		if c == '"' {
			p++
			for p < len(h) && h[p] != '"' {
				if h[p] == '\\' {
					p++
				}
				p++
			}
			p++
			continue
		}
		switch {
		case c == '[' || c == '{' || c == '(':
			if depth == 0 && strings.IndexByte(stops, c) >= 0 {
				return p
			}
			depth++
		case c == ']' || c == '}' || c == ')':
			if depth == 0 {
				return p
			}
			depth--
		case depth == 0 && strings.IndexByte(stops, c) >= 0:
			return p
		}
		p++
	}
	return p
}

func unquoteHeader(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = strings.ReplaceAll(s[1:len(s)-1], `\"`, `"`)
		return strings.ReplaceAll(s, `\\`, `\`)
	}
	return s
}

// slice is h[a:b] with Python's clamping, for values that a scan leaves past the end.
func slice(h string, a, b int) string {
	if b > len(h) {
		b = len(h)
	}
	if a > b {
		return ""
	}
	return h[a:b]
}

func parseHeader(h string) ([]*headerSpec, error) {
	p := 0
	out, err := parseSpecs(h, &p, false)
	if err != nil {
		return nil, err
	}
	if p != len(h) {
		return nil, errHeader
	}
	return out, nil
}

func parseSpecs(h string, p *int, inner bool) ([]*headerSpec, error) {
	var out []*headerSpec
	for *p < len(h) {
		s := &headerSpec{}
		start := *p
		e := scanHeaderValue(h, *p, "{[?^$=,")
		s.name = unquoteHeader(slice(h, *p, e))
		*p = e
		switch {
		case *p < len(h) && (h[*p] == '{' || strings.HasPrefix(h[*p:], "?{")):
			s.kind = 1
			s.wrapped = h[*p] == '?'
			if s.wrapped {
				*p += 2
			} else {
				*p++
			}
			sub, err := parseSpecs(h, p, true)
			if err != nil {
				return nil, err
			}
			s.sub = sub
		case *p < len(h) && strings.HasPrefix(h[*p:], "[]"):
			s.kind = 2
			*p += 2
			if *p < len(h) && h[*p] == '?' {
				s.wrapped = true
				*p++
			}
			if *p >= len(h) || h[*p] != '{' {
				return nil, errHeader
			}
			*p++
			sub, err := parseSpecs(h, p, true)
			if err != nil {
				return nil, err
			}
			s.sub = sub
		default:
			if *p < len(h) && h[*p] == '=' {
				e = scanHeaderValue(h, *p+1, ",")
				s.hasConst = true
				*p = e
			}
			if *p < len(h) && h[*p] == '^' {
				e = scanHeaderValue(h, *p+1, "$,")
				v := unquoteHeader(slice(h, *p+1, e))
				s.prefix = &v
				*p = e
			}
			if *p < len(h) && h[*p] == '$' {
				e = scanHeaderValue(h, *p+1, ",")
				v := unquoteHeader(slice(h, *p+1, e))
				s.suffix = &v
				*p = e
			}
		}
		s.raw = slice(h, start, *p)
		out = append(out, s)
		if *p >= len(h) {
			break
		}
		c := h[*p]
		if c == ',' {
			*p++
			continue
		}
		if c == '}' && inner {
			*p++
			return out, nil
		}
		return nil, errHeader
	}
	if inner {
		return nil, errHeader
	}
	return out, nil
}
