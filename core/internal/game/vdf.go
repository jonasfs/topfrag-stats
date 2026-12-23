// Package game finds CS2 and follows it: where it's installed, its Game State
// Integration config and events, and whether it's running.
package game

import (
	"errors"
	"strings"
)

// vdf is a node of Valve's KeyValues text format (libraryfolders.vdf, GSI configs): a value, or
// children by key in file order.
type vdf struct {
	key      string
	value    string
	children []*vdf
}

func (n *vdf) child(key string) *vdf {
	for _, c := range n.children {
		if strings.EqualFold(c.key, key) {
			return c
		}
	}
	return nil
}

var errVDF = errors.New("invalid VDF")

// parseVDF reads quoted keys and values, nested braces and // comments. Unquoted tokens are
// accepted too, as Valve's own parser does.
func parseVDF(text string) (*vdf, error) {
	tokens, err := vdfTokens(text)
	if err != nil {
		return nil, err
	}
	root := &vdf{}
	stack := []*vdf{root}
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		top := stack[len(stack)-1]
		switch {
		case t == "}" && !t.quoted():
			if len(stack) == 1 {
				return nil, errVDF
			}
			stack = stack[:len(stack)-1]
		case i+1 < len(tokens) && tokens[i+1] == "{" && !tokens[i+1].quoted():
			n := &vdf{key: t.text()}
			top.children = append(top.children, n)
			stack = append(stack, n)
			i++
		case i+1 < len(tokens) && !(tokens[i+1] == "}" && !tokens[i+1].quoted()):
			top.children = append(top.children, &vdf{key: t.text(), value: tokens[i+1].text()})
			i++
		default:
			return nil, errVDF
		}
	}
	if len(stack) != 1 {
		return nil, errVDF
	}
	return root, nil
}

// token is a VDF token; quoted ones keep their quote as the first byte, so a quoted "{" isn't a
// brace.
type token string

func (t token) quoted() bool { return len(t) > 0 && t[0] == '"' }
func (t token) text() string {
	if t.quoted() {
		return string(t[1:])
	}
	return string(t)
}

func vdfTokens(s string) ([]token, error) {
	var out []token
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '{' || c == '}':
			out = append(out, token(c))
			i++
		case c == '"':
			var b strings.Builder
			b.WriteByte('"')
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
					switch s[i] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(s[i])
					}
					continue
				}
				b.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, errVDF
			}
			i++
			out = append(out, token(b.String()))
		default:
			j := i
			for j < len(s) && !strings.ContainsRune(" \t\r\n{}\"", rune(s[j])) {
				j++
			}
			out = append(out, token(s[i:j]))
			i = j
		}
	}
	return out, nil
}
