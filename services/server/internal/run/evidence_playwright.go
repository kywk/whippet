package run

import (
	"fmt"
	"regexp"
	"strings"
)

// derivePlaywright fixes, before anything runs, which tests and how many expect() calls a real Playwright
// entry file (tests/test.spec.ts) must execute. It only answers for the plain shape Whippet itself authors:
// top-level test("literal title", ...) calls whose bodies hold straight-line expect() calls. Anything whose
// outcome count cannot be read from the source (loops, branches, hooks, describe blocks, helper functions,
// expects outside a test body, expects in lib modules) is not independently comparable, and the caller keeps
// it on the managed recheck path. Test ids are t1..tn and assertion ids a1..ak, both in source order.
func derivePlaywright(script string, otherFiles []string) ([]ExpectedTest, bool) {
	for _, c := range otherFiles {
		if strings.Contains(c, "expect") {
			return nil, false
		}
	}
	masked := maskSource(script)
	if bannedPlaywright.MatchString(masked) {
		return nil, false
	}
	var tests []ExpectedTest
	covered := 0
	for _, loc := range testCall.FindAllStringIndex(masked, -1) {
		open := loc[1] - 1
		if depthAt(masked, loc[0]) != 0 {
			return nil, false
		}
		end := matchParen(masked, open)
		if end < 0 {
			return nil, false
		}
		// the title must be a plain string literal in the original text
		rest := strings.TrimLeft(script[loc[1]:], " \t\r\n")
		if rest == "" || (rest[0] != '\'' && rest[0] != '"') {
			return nil, false
		}
		n := len(expectCall.FindAllStringIndex(masked[open:end], -1))
		covered += n
		if n == 0 {
			return nil, false
		}
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("a%d", i+1)
		}
		tests = append(tests, ExpectedTest{ID: fmt.Sprintf("t%d", len(tests)+1), Assertions: ids})
	}
	if len(tests) == 0 || covered != len(expectCall.FindAllStringIndex(masked, -1)) {
		return nil, false
	}
	return tests, true
}

var (
	testCall = regexp.MustCompile(`\btest\s*\(`)
	// expect.extend/configure change semantics; hooks, describe, modifiers, loops, branches, helpers and
	// anything that makes the number of executed expect() calls depend on runtime values are refused.
	bannedPlaywright = regexp.MustCompile(`\btest\s*\.\s*(describe|only|skip|fixme|fail|slow|each|beforeEach|afterEach|beforeAll|afterAll|use|setTimeout|extend)\b|\.only\b|\bexpect\s*\.\s*(extend|configure)\b|\b(for|while|do|switch|try|function|eval|import\s*\()\b|\bif\s*\(|\.forEach\b|\.map\s*\(|\.filter\s*\(|\.reduce\s*\(|\?[^.]|\?\?`)
	expectCall       = regexp.MustCompile(`\bexpect\s*(?:\.\s*(?:soft|poll)\s*)?\(`)
)

// maskSource blanks comments and the inside of string/template literals, keeping offsets.
func maskSource(s string) string {
	b := []byte(s)
	for i := 0; i < len(b); {
		switch {
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			for i < len(b) && !(b[i] == '*' && i+1 < len(b) && b[i+1] == '/') {
				if b[i] != '\n' {
					b[i] = ' '
				}
				i++
			}
			for k := 0; k < 2 && i < len(b); k++ {
				b[i] = ' '
				i++
			}
		case b[i] == '\'' || b[i] == '"' || b[i] == '`':
			q := b[i]
			i++
			for i < len(b) && b[i] != q {
				if b[i] == '\\' && i+1 < len(b) {
					b[i] = ' '
					i++
				}
				if b[i] != '\n' {
					b[i] = ' '
				}
				i++
			}
			i++
		default:
			i++
		}
	}
	return string(b)
}

func depthAt(masked string, pos int) int {
	d := 0
	for i := 0; i < pos; i++ {
		switch masked[i] {
		case '(', '{', '[':
			d++
		case ')', '}', ']':
			d--
		}
	}
	return d
}

func matchParen(masked string, open int) int {
	d := 0
	for i := open; i < len(masked); i++ {
		switch masked[i] {
		case '(':
			d++
		case ')':
			d--
			if d == 0 {
				return i
			}
		}
	}
	return -1
}
