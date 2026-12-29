package analyzer

import sitter "github.com/tree-sitter/go-tree-sitter"

// unwrapParens returns the expression inside any surrounding parentheses, comments left aside.
func unwrapParens(n *sitter.Node) *sitter.Node {
	for n != nil && n.Kind() == "parenthesized_expression" {
		var inner *sitter.Node
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() == "comment" {
				continue
			}
			if inner != nil {
				return n
			}
			inner = c
		}
		if inner == nil {
			return n
		}
		n = inner
	}
	return n
}
