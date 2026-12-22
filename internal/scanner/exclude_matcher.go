package scanner

import (
	"path/filepath"
	"strings"
)

type trieNode struct {
	terminal bool
	children map[string]*trieNode
}

// PrefixTrieMatcher matches path prefixes using segment trie.
type PrefixTrieMatcher struct {
	root *trieNode
}

// NewPrefixTrieMatcher builds a prefix matcher from absolute or relative paths.
func NewPrefixTrieMatcher(paths []string) *PrefixTrieMatcher {
	m := &PrefixTrieMatcher{
		root: &trieNode{
			children: map[string]*trieNode{},
		},
	}

	for _, path := range paths {
		cleaned := filepath.Clean(path)
		if cleaned == "" || cleaned == "." {
			continue
		}
		parts := splitPathParts(cleaned)
		node := m.root
		for _, p := range parts {
			child, ok := node.children[p]
			if !ok {
				child = &trieNode{children: map[string]*trieNode{}}
				node.children[p] = child
			}
			node = child
		}
		node.terminal = true
	}
	return m
}

// Skip returns true when path belongs to an excluded prefix.
func (m *PrefixTrieMatcher) Skip(path string) bool {
	if m == nil || m.root == nil {
		return false
	}
	parts := splitPathParts(filepath.Clean(path))
	node := m.root
	for _, p := range parts {
		child, ok := node.children[p]
		if !ok {
			return false
		}
		node = child
		if node.terminal {
			return true
		}
	}
	return node.terminal
}

func (m *PrefixTrieMatcher) stateForPath(path string) *trieNode {
	if m == nil || m.root == nil {
		return nil
	}
	parts := splitPathParts(filepath.Clean(path))
	node := m.root
	for _, p := range parts {
		if node.terminal {
			return node
		}
		child, ok := node.children[p]
		if !ok {
			return nil
		}
		node = child
	}
	return node
}

func (m *PrefixTrieMatcher) nextState(parent *trieNode, segment string) (*trieNode, bool) {
	if m == nil || m.root == nil || parent == nil {
		return nil, false
	}
	child, ok := parent.children[segment]
	if !ok {
		return nil, false
	}
	return child, child.terminal
}

func splitPathParts(path string) []string {
	parts := strings.Split(path, string(filepath.Separator))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		out = append(out, p)
	}
	return out
}
