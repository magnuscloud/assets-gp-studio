package jenkins

import (
	"strings"
)

// A small reader for the part of Groovy that Jenkinsfiles use: names, calls
// with arguments, closures (blocks) and string literals. It does not
// evaluate Groovy; it finds stages, their directives and the steps in them.

type tokKind int

const (
	tIdent tokKind = iota
	tString
	tPunct
	tOther
)

type token struct {
	kind  tokKind
	text  string // ident name, string content, punctuation
	quote string // ', ", ''', """ for strings
	line  int
}

func lex(src string) []token {
	var out []token
	line := 1
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "//"):
			for i < n && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return out
			}
			line += strings.Count(src[i:i+2+end+2], "\n")
			i += 2 + end + 2
		case strings.HasPrefix(src[i:], `"""`) || strings.HasPrefix(src[i:], `'''`):
			q := src[i : i+3]
			start := line
			j := i + 3
			for j < n && !strings.HasPrefix(src[j:], q) {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j > n {
				j = n
			}
			body := src[i+3 : j]
			line += strings.Count(body, "\n")
			out = append(out, token{tString, unescape(body), q, start})
			i = j + 3
		case c == '"' || c == '\'':
			q := string(c)
			j := i + 1
			for j < n && src[j] != c && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j > n {
				j = n
			}
			out = append(out, token{tString, unescape(src[i+1 : j]), q, line})
			i = j + 1
		case isIdentStart(c):
			j := i + 1
			for j < n && isIdentPart(src[j]) {
				j++
			}
			out = append(out, token{tIdent, src[i:j], "", line})
			i = j
		case strings.ContainsRune("{}()[],:;.=@", rune(c)):
			out = append(out, token{tPunct, string(c), "", line})
			i++
		default:
			out = append(out, token{tOther, string(c), "", line})
			i++
		}
	}
	return out
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isIdentPart(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// unescape undoes Groovy string escapes that matter to the shell text.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '\\', '\'', '"', '$':
				b.WriteByte(s[i+1])
				i++
				continue
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case '\n':
				i++ // line continuation inside a Groovy string
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// call is one statement: a name, its arguments and its closure.
type call struct {
	name  string
	args  []token
	block []*call
	line  int
}

// str is the first string argument, or the value of the named argument key.
func (c *call) str(key string) string {
	if key != "" {
		for i := 0; i+2 < len(c.args); i++ {
			if c.args[i].kind == tIdent && c.args[i].text == key && c.args[i+1].text == ":" && c.args[i+2].kind == tString {
				return c.args[i+2].text
			}
		}
		return ""
	}
	for _, t := range c.args {
		if t.kind == tString {
			return t.text
		}
	}
	return ""
}

// argText is the arguments as written, roughly.
func (c *call) argText() string {
	var b strings.Builder
	for _, t := range c.args {
		if t.kind == tString {
			b.WriteString(t.quote + t.text + t.quote)
		} else {
			b.WriteString(t.text)
		}
		if t.kind != tPunct {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

func (c *call) child(name string) *call {
	for _, x := range c.block {
		if x.name == name {
			return x
		}
	}
	return nil
}

type parser struct {
	t []token
	i int
}

// parse reads statements until the end or a closing brace.
func (p *parser) block(depth int) []*call {
	var out []*call
	for p.i < len(p.t) {
		t := p.t[p.i]
		switch {
		case t.kind == tPunct && t.text == "}":
			p.i++
			return out
		case t.kind == tPunct && t.text == "{":
			p.i++
			if depth < 60 {
				out = append(out, &call{name: "", block: p.block(depth + 1), line: t.line})
			}
		case t.kind == tPunct && t.text == "@":
			// annotation: @Library('x@ref') _
			p.i++
			if p.i < len(p.t) && p.t[p.i].kind == tIdent {
				c := &call{name: "@" + p.t[p.i].text, line: p.t[p.i].line}
				p.i++
				if p.i < len(p.t) && p.t[p.i].text == "(" {
					c.args = p.parens()
				}
				out = append(out, c)
			}
		case t.kind == tIdent && (p.i == 0 || p.t[p.i-1].text != "."):
			out = append(out, p.statement(depth))
		case t.kind == tPunct && t.text == "(":
			p.parens() // a parenthesised expression; calls inside are not steps
		default:
			p.i++
		}
	}
	return out
}

func (p *parser) statement(depth int) *call {
	t := p.t[p.i]
	c := &call{name: t.text, line: t.line}
	p.i++
	// dotted names: docker.image, env.X
	for p.i+1 < len(p.t) && p.t[p.i].text == "." && p.t[p.i+1].kind == tIdent {
		c.name += "." + p.t[p.i+1].text
		p.i += 2
	}
	if p.i < len(p.t) && p.t[p.i].text == "(" {
		c.args = p.parens()
	} else {
		// command syntax: sh 'x', branch 'main', image 'x', submitter 'a,b'
		for p.i < len(p.t) && p.t[p.i].line == t.line && p.t[p.i].text != "{" && p.t[p.i].text != "}" && p.t[p.i].text != ";" {
			if p.t[p.i].text == "(" {
				c.args = append(c.args, p.parens()...)
				continue
			}
			if p.t[p.i].kind == tPunct && p.t[p.i].text == "=" && p.i+1 < len(p.t) && p.t[p.i+1].kind == tIdent {
				// x = call(...): the right-hand side is a statement of its own
				c.args = append(c.args, p.t[p.i])
				p.i++
				break
			}
			c.args = append(c.args, p.t[p.i])
			p.i++
		}
	}
	if p.i < len(p.t) && p.t[p.i].text == "{" {
		p.i++
		if depth < 60 {
			c.block = p.block(depth + 1)
		}
	}
	return c
}

// parens returns the tokens inside balanced parentheses (p.i at "(").
func (p *parser) parens() []token {
	depth := 0
	var out []token
	for p.i < len(p.t) {
		t := p.t[p.i]
		p.i++
		if t.kind == tPunct && t.text == "(" {
			depth++
			if depth == 1 {
				continue
			}
		}
		if t.kind == tPunct && t.text == ")" {
			depth--
			if depth == 0 {
				return out
			}
		}
		out = append(out, t)
	}
	return out
}

func parse(src string) []*call {
	p := &parser{t: lex(src)}
	var out []*call
	for p.i < len(p.t) {
		out = append(out, p.block(0)...)
	}
	return out
}
