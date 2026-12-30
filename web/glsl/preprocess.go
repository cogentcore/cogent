// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package glsl

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// token is a token of a shader.
type token struct {
	text string
	line int

	// space is whether there is space before it, which makes the difference
	// between the macros F(x) and F (x).
	space bool

	// hide has the macros that it came from, which are not expanded again.
	hide []string
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isIdent returns whether the token is an identifier or a keyword.
func (t *token) isIdent() bool { return t.text != "" && isIdentStart(t.text[0]) }

// operators has the operators of more than one character, longest first.
var operators = []string{"<<=", ">>=", "++", "--", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||", "^^", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "##"}

// lexLine returns the tokens of a line, which has no comments.
func lexLine(s string, line int) []token {
	var toks []token
	space := false
	for i := 0; i < len(s); {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v' {
			space = true
			i++
			continue
		}
		n := 1
		switch {
		case isIdentStart(c):
			for i+n < len(s) && (isIdentStart(s[i+n]) || isDigit(s[i+n])) {
				n++
			}
		case isDigit(c) || (c == '.' && i+1 < len(s) && isDigit(s[i+1])):
			hex := strings.HasPrefix(s[i:], "0x") || strings.HasPrefix(s[i:], "0X")
			for i+n < len(s) {
				d := s[i+n]
				sign := (d == '+' || d == '-') && !hex && (s[i+n-1] == 'e' || s[i+n-1] == 'E')
				if !isIdentStart(d) && !isDigit(d) && d != '.' && !sign {
					break
				}
				n++
			}
		default:
			for _, op := range operators {
				if strings.HasPrefix(s[i:], op) {
					n = len(op)
					break
				}
			}
		}
		toks = append(toks, token{text: s[i : i+n], line: line, space: space})
		space = false
		i += n
	}
	return toks
}

// lex returns the tokens of code that is made here.
func lex(s string) []token { return lexLine(s, 0) }

// stripComments returns the source with a space for each comment, and
// with continued lines joined, keeping the number of lines.
func stripComments(src string) string {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	var b strings.Builder
	joined := 0
	for i := 0; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "\\\n"):
			joined++
			i++
		case strings.HasPrefix(src[i:], "//"):
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				end = len(src) - i - 2
			}
			joined += strings.Count(src[i:i+2+end], "\n")
			b.WriteByte(' ')
			i += end + 3
		case src[i] == '\n':
			b.WriteString(strings.Repeat("\n", joined+1))
			joined = 0
		default:
			b.WriteByte(src[i])
		}
	}
	return b.String()
}

// macro is a macro of the preprocessor.
type macro struct {
	params []string // nil if it is not like a function
	body   []token
}

// preprocessor expands a shader.
type preprocessor struct {
	macros  map[string]*macro
	version int
}

// preprocess returns the tokens of the given shader, with its directives
// done, and its version: 100 or 300.
func preprocess(src string, extensions []string) ([]token, int, error) {
	p := &preprocessor{version: 100, macros: map[string]*macro{}}
	for name, v := range map[string]string{"GL_ES": "1", "__VERSION__": "100", "GL_FRAGMENT_PRECISION_HIGH": "1"} {
		p.macros[name] = &macro{body: lex(v)}
	}
	for _, e := range extensions {
		p.macros[e] = &macro{body: lex("1")}
	}
	var out, pending []token
	flush := func() error {
		t, err := p.expand(pending)
		out = append(out, t...)
		pending = nil
		return err
	}
	// Each open #if has whether its group is active, whether one of its
	// groups has been, and whether it is within an active group.
	type cond struct{ active, done, outer bool }
	var conds []cond
	active := func() bool { return len(conds) == 0 || conds[len(conds)-1].active }
	for i, text := range strings.Split(stripComments(src), "\n") {
		line := i + 1
		trimmed := strings.TrimSpace(text)
		if !strings.HasPrefix(trimmed, "#") {
			if active() {
				pending = append(pending, lexLine(text, line)...)
			}
			continue
		}
		toks := lexLine(trimmed[1:], line)
		if len(toks) == 0 {
			continue
		}
		if err := flush(); err != nil {
			return nil, 0, err
		}
		dir, rest := toks[0].text, toks[1:]
		fail := func(msg string) error { return fmt.Errorf("ERROR: 0:%d: #%s: %s", line, dir, msg) }
		test := func() (bool, error) {
			v, err := p.condition(rest)
			if err != nil {
				return false, fail(err.Error())
			}
			return v, nil
		}
		// The conditions are followed in groups that are not active too.
		switch dir {
		case "if", "ifdef", "ifndef":
			c := cond{outer: active()}
			if c.outer {
				if dir == "if" {
					v, err := test()
					if err != nil {
						return nil, 0, err
					}
					c.active = v
				} else {
					if len(rest) == 0 {
						return nil, 0, fail("a name is missing")
					}
					c.active = (p.macros[rest[0].text] != nil) == (dir == "ifdef")
				}
			}
			c.done = c.active
			conds = append(conds, c)
			continue
		case "elif", "else", "endif":
			if len(conds) == 0 {
				return nil, 0, fail("there is no #if")
			}
			c := &conds[len(conds)-1]
			switch {
			case dir == "endif":
				conds = conds[:len(conds)-1]
			case !c.outer || c.done:
				c.active = false
			case dir == "else":
				c.active, c.done = true, true
			default:
				v, err := test()
				if err != nil {
					return nil, 0, err
				}
				c.active, c.done = v, v
			}
			continue
		}
		if !active() {
			continue
		}
		switch dir {
		case "version":
			if len(rest) > 0 && rest[0].text == "300" {
				p.version = 300
				p.macros["__VERSION__"] = &macro{body: lex("300")}
			}
		case "define":
			if len(rest) == 0 || !rest[0].isIdent() {
				return nil, 0, fail("a name is missing")
			}
			m := &macro{body: rest[1:]}
			if len(rest) > 1 && rest[1].text == "(" && !rest[1].space {
				end := slices.IndexFunc(rest, func(t token) bool { return t.text == ")" })
				if end < 0 {
					return nil, 0, fail("a ) is missing")
				}
				m.params = []string{}
				for _, t := range rest[2:end] {
					if t.text != "," {
						m.params = append(m.params, t.text)
					}
				}
				m.body = rest[end+1:]
			}
			p.macros[rest[0].text] = m
		case "undef":
			if len(rest) > 0 {
				delete(p.macros, rest[0].text)
			}
		case "error":
			return nil, 0, fail(join(rest))
		case "extension", "pragma", "line":
		default:
			return nil, 0, fail("invalid directive")
		}
	}
	if len(conds) > 0 {
		return nil, 0, fmt.Errorf("ERROR: an #endif is missing")
	}
	if err := flush(); err != nil {
		return nil, 0, err
	}
	return out, p.version, nil
}

// expand returns the tokens with the macros in them expanded.
func (p *preprocessor) expand(toks []token) ([]token, error) {
	var out []token
	// (the tokens to do are kept last first)
	todo := slices.Clone(toks)
	slices.Reverse(todo)
	for len(todo) > 0 {
		t := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if t.text == "__LINE__" {
			t.text = strconv.Itoa(t.line)
		}
		m := p.macros[t.text]
		if m == nil || slices.Contains(t.hide, t.text) {
			out = append(out, t)
			continue
		}
		var args [][]token
		if m.params != nil {
			if len(todo) == 0 || todo[len(todo)-1].text != "(" {
				out = append(out, t)
				continue
			}
			depth, i := 0, len(todo)-1
			var arg []token
		args:
			for ; ; i-- {
				if i < 0 {
					return nil, fmt.Errorf("ERROR: 0:%d: the arguments of the macro %s do not end", t.line, t.text)
				}
				switch a := todo[i]; {
				case a.text == "(":
					if depth++; depth > 1 {
						arg = append(arg, a)
					}
				case a.text == ")":
					if depth--; depth == 0 {
						break args
					}
					arg = append(arg, a)
				case a.text == "," && depth == 1:
					args = append(args, arg)
					arg = nil
				default:
					arg = append(arg, a)
				}
			}
			todo = todo[:i]
			if len(m.params) > 0 || len(arg) > 0 {
				args = append(args, arg)
			}
			if len(args) != len(m.params) {
				return nil, fmt.Errorf("ERROR: 0:%d: the macro %s has %d arguments, not %d", t.line, t.text, len(m.params), len(args))
			}
			for i, a := range args {
				var err error
				if args[i], err = p.expand(a); err != nil {
					return nil, err
				}
			}
		}
		hide := append(slices.Clone(t.hide), t.text)
		var body []token
		for _, b := range m.body {
			if i := slices.Index(m.params, b.text); i >= 0 {
				body = append(body, args[i]...)
				continue
			}
			b.line = t.line
			b.hide = hide
			body = append(body, b)
		}
		slices.Reverse(body)
		todo = append(todo, body...)
	}
	return out, nil
}

// condition returns the value of the condition of an #if.
func (p *preprocessor) condition(toks []token) (bool, error) {
	// defined comes first, as its name is not expanded.
	var expr []token
	for i := 0; i < len(toks); i++ {
		if toks[i].text != "defined" {
			expr = append(expr, toks[i])
			continue
		}
		name := ""
		if i+1 < len(toks) && toks[i+1].text != "(" {
			name = toks[i+1].text
			i++
		} else if i+3 < len(toks) {
			name = toks[i+2].text
			i += 3
		}
		v := "0"
		if p.macros[name] != nil {
			v = "1"
		}
		expr = append(expr, token{text: v})
	}
	expr, err := p.expand(expr)
	if err != nil {
		return false, err
	}
	// (names that are not defined are 0, as in C)
	v, err := evaluate(expr, func(string) (int, bool) { return 0, true })
	return v != 0, err
}

// precedence has the binary operators of constant expressions.
var precedence = map[string]int{"||": 1, "^^": 2, "&&": 3, "|": 4, "^": 5, "&": 6, "==": 7, "!=": 7, "<": 8, ">": 8, "<=": 8, ">=": 8, "<<": 9, ">>": 9, "+": 10, "-": 10, "*": 11, "/": 11, "%": 11}

// evaluate returns the value of a constant expression of integers, with
// the given function for the values of its names.
func evaluate(toks []token, value func(name string) (int, bool)) (int, error) {
	i := 0
	next := func() string {
		if i < len(toks) {
			return toks[i].text
		}
		return ""
	}
	truth := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	var binary func(min int) (int, error)
	var unary func() (int, error)
	unary = func() (int, error) {
		s := next()
		i++
		switch s {
		case "":
			return 0, fmt.Errorf("the expression is not complete")
		case "(":
			v, err := binary(1)
			if err == nil && next() != ")" {
				err = fmt.Errorf("a ) is missing")
			}
			i++
			return v, err
		case "!":
			v, err := unary()
			return truth(v == 0), err
		case "-":
			v, err := unary()
			return -v, err
		case "+":
			return unary()
		case "~":
			v, err := unary()
			return ^v, err
		}
		if isDigit(s[0]) {
			v, err := strconv.ParseInt(strings.TrimRight(s, "uU"), 0, 64)
			if err != nil {
				return 0, fmt.Errorf("%s is not an integer", s)
			}
			return int(v), nil
		}
		if isIdentStart(s[0]) {
			if v, ok := value(s); ok {
				return v, nil
			}
		}
		return 0, fmt.Errorf("%s is not constant", s)
	}
	binary = func(min int) (int, error) {
		a, err := unary()
		for err == nil {
			op := next()
			prec := precedence[op]
			if prec < min || prec == 0 {
				break
			}
			i++
			var b int
			if b, err = binary(prec + 1); err != nil {
				break
			}
			switch op {
			case "||":
				a = truth(a != 0 || b != 0)
			case "^^":
				a = truth((a != 0) != (b != 0))
			case "&&":
				a = truth(a != 0 && b != 0)
			case "|":
				a |= b
			case "^":
				a ^= b
			case "&":
				a &= b
			case "==":
				a = truth(a == b)
			case "!=":
				a = truth(a != b)
			case "<":
				a = truth(a < b)
			case ">":
				a = truth(a > b)
			case "<=":
				a = truth(a <= b)
			case ">=":
				a = truth(a >= b)
			case "<<":
				a <<= uint(b) & 63
			case ">>":
				a >>= uint(b) & 63
			case "+":
				a += b
			case "-":
				a -= b
			case "*":
				a *= b
			case "/", "%":
				if b == 0 {
					return 0, fmt.Errorf("division by zero")
				}
				if op == "/" {
					a /= b
				} else {
					a %= b
				}
			}
		}
		return a, err
	}
	v, err := binary(1)
	if err == nil && i < len(toks) {
		err = fmt.Errorf("unexpected %s", next())
	}
	return v, err
}

// join returns the code of the given tokens.
func join(toks []token) string {
	var b strings.Builder
	for i, t := range toks {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(t.text)
	}
	return b.String()
}
