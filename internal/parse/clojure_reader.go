package parse

import "unicode/utf8"

// A small Clojure reader. Clojure has no grammar-level notion of a function
// (defn is a macro, so a tree-sitter grammar would hand back the same lists
// and symbols), and the syntax is regular enough that reading it directly
// needs no new dependency. The reader never fails: unbalanced input yields
// the forms read so far.

type cljKind uint8

const (
	cljList cljKind = iota
	cljVector
	cljMap
	cljSet
	cljSymbol
	cljKeyword
	cljString
	cljOther // numbers, characters, regexes, ##Inf
)

type cljForm struct {
	kind cljKind
	// text is the token for symbols, keywords and numbers, and the unescaped
	// body of a string.
	text string
	kids []*cljForm
	// prefix is the reader macro in front of the form: ' ` ~ ~@ @ #' #( #? #?@.
	prefix  string
	meta    []*cljForm // ^meta forms, outermost first
	line    int        // 1-based start line
	endLine int
}

type cljReader struct {
	src   []byte
	pos   int
	line  int
	depth int
}

const cljMaxDepth = 2000

func readClojure(src []byte) []*cljForm {
	r := &cljReader{src: src, line: 1}
	var out []*cljForm
	for {
		r.skipSpace()
		if r.pos >= len(r.src) {
			return out
		}
		if isCljCloser(r.src[r.pos]) {
			r.pos++ // stray closer at top level
			continue
		}
		f := r.readForm()
		if f != nil {
			out = append(out, f)
		}
	}
}

func isCljCloser(c byte) bool { return c == ')' || c == ']' || c == '}' }

func isCljTerminator(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\f', ',', '(', ')', '[', ']', '{', '}', '"', ';':
		return true
	}
	return false
}

func (r *cljReader) skipSpace() {
	for r.pos < len(r.src) {
		c := r.src[r.pos]
		switch {
		case c == '\n':
			r.line++
			r.pos++
		case c == ' ' || c == '\t' || c == '\r' || c == ',' || c == '\f':
			r.pos++
		case c == ';':
			for r.pos < len(r.src) && r.src[r.pos] != '\n' {
				r.pos++
			}
		default:
			return
		}
	}
}

// readForm reads one form at r.pos (after whitespace). It returns nil at EOF,
// at a closing delimiter (left unconsumed), or for a form read only to be
// discarded with nothing after it.
func (r *cljReader) readForm() *cljForm {
	r.skipSpace()
	if r.pos >= len(r.src) || isCljCloser(r.src[r.pos]) {
		return nil
	}
	if r.depth > cljMaxDepth {
		r.pos = len(r.src)
		return nil
	}
	r.depth++
	defer func() { r.depth-- }()

	start := r.line
	c := r.src[r.pos]
	switch c {
	case '(':
		r.pos++
		return r.readSeq(cljList, ')', start)
	case '[':
		r.pos++
		return r.readSeq(cljVector, ']', start)
	case '{':
		r.pos++
		return r.readSeq(cljMap, '}', start)
	case '"':
		r.pos++
		return r.readString(cljString, start)
	case '\\':
		r.readChar()
		return &cljForm{kind: cljOther, line: start, endLine: r.line}
	case '\'', '`', '@':
		r.pos++
		return r.prefixed(string(c))
	case '~':
		r.pos++
		if r.pos < len(r.src) && r.src[r.pos] == '@' {
			r.pos++
			return r.prefixed("~@")
		}
		return r.prefixed("~")
	case '^':
		r.pos++
		return r.withMeta()
	case '#':
		return r.readDispatch(start)
	}
	tok := r.readToken()
	f := &cljForm{text: tok, line: start, endLine: r.line}
	switch {
	case len(tok) > 0 && tok[0] == ':':
		f.kind = cljKeyword
	case isCljNumber(tok):
		f.kind = cljOther
	default:
		f.kind = cljSymbol
	}
	return f
}

func (r *cljReader) prefixed(prefix string) *cljForm {
	f := r.readForm()
	if f == nil {
		return nil
	}
	if f.prefix == "" {
		f.prefix = prefix
	}
	return f
}

func (r *cljReader) withMeta() *cljForm {
	m := r.readForm()
	f := r.readForm()
	if f == nil {
		return nil
	}
	if m != nil {
		f.meta = append([]*cljForm{m}, f.meta...)
	}
	return f
}

func (r *cljReader) readDispatch(start int) *cljForm {
	r.pos++ // '#'
	if r.pos >= len(r.src) {
		return nil
	}
	c := r.src[r.pos]
	switch c {
	case '{':
		r.pos++
		return r.readSeq(cljSet, '}', start)
	case '(':
		r.pos++
		f := r.readSeq(cljList, ')', start)
		f.prefix = "#("
		return f
	case '"':
		r.pos++
		return r.readString(cljOther, start)
	case '_':
		r.pos++
		r.readForm() // discarded
		return r.readForm()
	case '\'':
		r.pos++
		return r.prefixed("#'")
	case '?':
		r.pos++
		prefix := "#?"
		if r.pos < len(r.src) && r.src[r.pos] == '@' {
			r.pos++
			prefix = "#?@"
		}
		f := r.readForm()
		if f != nil {
			f.prefix = prefix
		}
		return f
	case '^':
		r.pos++
		return r.withMeta()
	case '=':
		r.pos++
		return r.readForm()
	case '#':
		r.pos++
		r.readToken()
		return &cljForm{kind: cljOther, line: start, endLine: r.line}
	case ':':
		// Namespaced map #:ns{...}: the keys belong to ns; the map is what counts.
		r.readToken()
		return r.readForm()
	}
	// Tagged literal (#inst "...", #uuid "...", #js {...}): keep the value.
	r.readToken()
	return r.readForm()
}

func (r *cljReader) readSeq(kind cljKind, _ byte, start int) *cljForm {
	f := &cljForm{kind: kind, line: start}
	for {
		r.skipSpace()
		if r.pos >= len(r.src) {
			break
		}
		// A mismatched closer still ends the sequence, so one typo does not
		// swallow the rest of the file.
		if isCljCloser(r.src[r.pos]) {
			r.pos++
			break
		}
		if k := r.readForm(); k != nil {
			f.kids = append(f.kids, k)
		}
	}
	f.endLine = r.line
	return f
}

func (r *cljReader) readString(kind cljKind, start int) *cljForm {
	var buf []byte
	for r.pos < len(r.src) {
		c := r.src[r.pos]
		if c == '"' {
			r.pos++
			break
		}
		if c == '\n' {
			r.line++
		}
		if c == '\\' && r.pos+1 < len(r.src) {
			next := r.src[r.pos+1]
			if next == '\n' {
				r.line++
			}
			if kind == cljString {
				switch next {
				case 'n':
					buf = append(buf, '\n')
				case 't':
					buf = append(buf, '\t')
				default:
					buf = append(buf, next)
				}
			}
			r.pos += 2
			continue
		}
		if kind == cljString {
			buf = append(buf, c)
		}
		r.pos++
	}
	return &cljForm{kind: kind, text: string(buf), line: start, endLine: r.line}
}

// readChar consumes a character literal: \a \( \newline \u00e9 \o377.
func (r *cljReader) readChar() {
	r.pos++ // '\\'
	if r.pos >= len(r.src) {
		return
	}
	ch, size := utf8.DecodeRune(r.src[r.pos:])
	if ch == '\n' {
		r.line++
	}
	r.pos += size
	if !isASCIILetter(ch) {
		return
	}
	for r.pos < len(r.src) && !isCljTerminator(r.src[r.pos]) {
		r.pos++
	}
}

func isASCIILetter(ch rune) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

func (r *cljReader) readToken() string {
	start := r.pos
	for r.pos < len(r.src) && !isCljTerminator(r.src[r.pos]) {
		r.pos++
	}
	return string(r.src[start:r.pos])
}

func isCljNumber(tok string) bool {
	if tok == "" {
		return false
	}
	c := tok[0]
	if c >= '0' && c <= '9' {
		return true
	}
	return (c == '+' || c == '-') && len(tok) > 1 && tok[1] >= '0' && tok[1] <= '9'
}
