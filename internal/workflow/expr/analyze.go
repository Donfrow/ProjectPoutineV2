package expr

import "slices"

// Variables lists the workflow variables an expression reads, each once, in the order they first appear. Function names
// are not variables.
func (e *Expr) Variables() []string {
	return slices.Clone(e.variables)
}

// EXP-3. The parser bounds its own stack. Also bound the finished tree,
// including left-associative operators and chains of postfix indexes.
func (e *Expr) analyze() bool {
	seen := map[string]bool{}
	var walk func(node, int) bool
	walk = func(n node, depth int) bool {
		if depth > maxDepth {
			return false
		}
		var children []node
		switch n := n.(type) {
		case *identNode:
			if !seen[n.name] {
				seen[n.name] = true
				e.variables = append(e.variables, n.name)
			}
		case *unaryNode:
			return walk(n.x, depth+1)
		case *binaryNode:
			return walk(n.l, depth+1) && walk(n.r, depth+1)
		case *indexNode:
			return walk(n.x, depth+1) && walk(n.i, depth+1)
		case *callNode:
			children = n.args
		case *listNode:
			children = n.items
		case *mapNode:
			for i := range n.keys {
				if !walk(n.keys[i], depth+1) || !walk(n.vals[i], depth+1) {
					return false
				}
			}
		}
		for _, child := range children {
			if !walk(child, depth+1) {
				return false
			}
		}
		return true
	}
	return walk(e.root, 1)
}
