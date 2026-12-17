package gostrc

import (
	"fmt"
	"sync"

	"github.com/jamieyoung5/gostrc/journal"
)

type TrieNode struct {
	children map[rune]*TrieNode
	isEnd    bool
}

// Trie implements journal.Journaled, keyed by word. Insert reports a set the first time a word is
// added. Words cannot be removed, so the trie never reports deletes.
type Trie struct {
	root *TrieNode
	lock sync.RWMutex
	hook journal.Hook[string, struct{}]
}

func NewTrie(elems []string) *Trie {
	trie := &Trie{
		root: &TrieNode{
			children: make(map[rune]*TrieNode),
			isEnd:    false,
		},
	}

	for _, elem := range elems {
		trie.Insert(elem)
	}

	return trie
}

func (t *Trie) Insert(word string) {
	t.lock.Lock()
	defer t.lock.Unlock()

	if t.insert(word) {
		t.hook.Put(word, struct{}{})
	}
}

// insert adds word to the trie, returning false if it was already there
func (t *Trie) insert(word string) bool {
	if t.root == nil {
		t.root = &TrieNode{children: make(map[rune]*TrieNode)}
	}

	currentNode := t.root
	for _, char := range word {
		if _, ok := currentNode.children[char]; !ok {
			currentNode.children[char] = &TrieNode{
				children: make(map[rune]*TrieNode),
				isEnd:    false,
			}
		}

		currentNode = currentNode.children[char]
	}

	added := !currentNode.isEnd
	currentNode.isEnd = true
	return added
}

func (t *Trie) SearchNode(subject string) (*TrieNode, bool) {
	t.lock.RLock()
	defer t.lock.RUnlock()

	currentNode := t.root
	for _, char := range subject {
		if _, exists := currentNode.children[char]; !exists {
			return nil, false
		}
		currentNode = currentNode.children[char]
	}

	return currentNode, true
}

func (t *Trie) Search(word string) bool {
	node, ok := t.SearchNode(word)
	return ok && node.isEnd
}

func (t *Trie) StartsWith(prefix string) bool {
	_, ok := t.SearchNode(prefix)
	return ok
}

// OnChange implements journal.Journaled
func (t *Trie) OnChange(f func(journal.Change[string, struct{}])) {
	t.lock.Lock()
	defer t.lock.Unlock()

	t.hook.Subscribe(f)
}

// Apply implements journal.Journaled. A set must be for a word not already in the trie.
// Deletes are not supported.
func (t *Trie) Apply(c journal.Change[string, struct{}]) error {
	t.lock.Lock()
	defer t.lock.Unlock()

	if c.Deleted {
		return fmt.Errorf("%w: trie does not support deleting %q", journal.ErrInvalidChange, c.Key)
	}
	if !t.insert(c.Key) {
		return fmt.Errorf("%w: trie set of existing word %q", journal.ErrInvalidChange, c.Key)
	}

	return nil
}
