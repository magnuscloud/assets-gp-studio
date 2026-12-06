package assess

import (
	"fmt"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// Node is a YAML value with its line number: a mapping (Keys/Map), a
// sequence (Seq) or a scalar (Str). Readers use it instead of decoding into
// structs so every finding can point at a line.
type Node struct {
	Line int
	Keys []string // mapping keys in file order
	Map  map[string]*Node
	// KeyLine is the line of each mapping key.
	KeyLine map[string]int
	Seq     []*Node
	Str     string
	Null    bool
}

// IsMap reports whether n is a mapping.
func (n *Node) IsMap() bool { return n != nil && n.Map != nil }

// Get returns the value of key in a mapping, or nil.
func (n *Node) Get(key string) *Node {
	if n == nil || n.Map == nil {
		return nil
	}
	return n.Map[key]
}

// String returns a scalar's text ("" for other kinds and nil).
func (n *Node) String() string {
	if n == nil {
		return ""
	}
	return n.Str
}

// Strings returns a scalar as a one-element list, or a sequence's scalars.
func (n *Node) Strings() []string {
	switch {
	case n == nil || n.Null:
		return nil
	case n.Seq != nil:
		var out []string
		for _, e := range n.Seq {
			if e.Map == nil && e.Seq == nil {
				out = append(out, e.Str)
			}
		}
		return out
	case n.Map == nil:
		return []string{n.Str}
	}
	return nil
}

// StringMap returns a mapping's scalar values by key.
func (n *Node) StringMap() map[string]string {
	if n == nil || n.Map == nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range n.Map {
		if v.Map == nil && v.Seq == nil {
			out[k] = v.Str
		}
	}
	return out
}

// ParseYAML parses the first document of b into a Node tree.
func ParseYAML(b []byte) (*Node, error) {
	f, err := parser.ParseBytes(b, 0)
	if err != nil {
		return nil, err
	}
	if len(f.Docs) == 0 || f.Docs[0].Body == nil {
		return &Node{Null: true}, nil
	}
	c := &converter{anchors: map[string]*Node{}}
	return c.convert(f.Docs[0].Body, 0), nil
}

type converter struct{ anchors map[string]*Node }

func line(n ast.Node) int {
	if t := n.GetToken(); t != nil && t.Position != nil {
		return t.Position.Line
	}
	return 0
}

func (c *converter) convert(n ast.Node, depth int) *Node {
	if n == nil || depth > 100 {
		return &Node{Null: true}
	}
	switch t := n.(type) {
	case *ast.MappingNode:
		out := &Node{Line: line(t), Map: map[string]*Node{}, KeyLine: map[string]int{}}
		for _, mv := range t.Values {
			c.addPair(out, mv, depth)
		}
		if len(t.Values) > 0 {
			out.Line = line(t.Values[0].Key)
		}
		return out
	case *ast.MappingValueNode:
		out := &Node{Line: line(t.Key), Map: map[string]*Node{}, KeyLine: map[string]int{}}
		c.addPair(out, t, depth)
		return out
	case *ast.SequenceNode:
		out := &Node{Line: line(t), Seq: []*Node{}}
		for _, v := range t.Values {
			out.Seq = append(out.Seq, c.convert(v, depth+1))
		}
		return out
	case *ast.AnchorNode:
		v := c.convert(t.Value, depth+1)
		c.anchors[t.Name.String()] = v
		return v
	case *ast.AliasNode:
		if v, ok := c.anchors[t.Value.String()]; ok {
			return v
		}
		return &Node{Line: line(t), Null: true}
	case *ast.TagNode:
		return c.convert(t.Value, depth+1)
	case *ast.NullNode:
		return &Node{Line: line(t), Null: true}
	case *ast.LiteralNode:
		return &Node{Line: line(t), Str: t.Value.Value}
	case ast.ScalarNode:
		v := t.GetValue()
		if v == nil {
			return &Node{Line: line(n), Null: true}
		}
		return &Node{Line: line(n), Str: fmt.Sprint(v)}
	}
	return &Node{Line: line(n), Str: strings.TrimSpace(n.String())}
}

func (c *converter) addPair(out *Node, mv *ast.MappingValueNode, depth int) {
	key := ""
	if mv.Key != nil {
		if s, ok := mv.Key.(ast.ScalarNode); ok && s.GetValue() != nil {
			key = fmt.Sprint(s.GetValue())
		} else {
			key = strings.TrimSpace(mv.Key.String())
		}
	}
	v := c.convert(mv.Value, depth+1)
	if key == "<<" { // merge key: copy the aliased mapping's entries
		for _, k := range v.Keys {
			if _, ok := out.Map[k]; !ok {
				out.Keys = append(out.Keys, k)
				out.Map[k] = v.Map[k]
				out.KeyLine[k] = v.KeyLine[k]
			}
		}
		return
	}
	if _, ok := out.Map[key]; !ok {
		out.Keys = append(out.Keys, key)
	}
	out.Map[key] = v
	out.KeyLine[key] = line(mv.Key)
}
