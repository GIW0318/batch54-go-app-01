package task

import (
	"errors"
	"fmt"
	"testing"
	"time"

	impl "gsb/batch54-go-app-search-04"
)

var synonymBaseTime = time.Date(2026, 4, 8, 10, 0, 0, 0, time.UTC)

func newExpansionSet() *impl.SearchSynonymExpansion {
	s := impl.NewSearchSynonymExpansion(impl.ExpansionConfig{
		MaxDepth:     4,
		MaxResults:   50,
		MaxRelations: 1000,
	})
	s.SetNow(synonymBaseTime)
	return s
}

func mustAddRelation(t *testing.T, s *impl.SearchSynonymExpansion, from, to string) {
	t.Helper()
	if err := s.AddRelation(from, to); err != nil {
		t.Fatalf("AddRelation(%q,%q) failed: %v", from, to, err)
	}
}

func expandedWords(nodes []impl.ExpansionNode) []string {
	out := make([]string, len(nodes))
	for i, node := range nodes {
		out[i] = node.Word
	}
	return out
}

func expandedDepths(nodes []impl.ExpansionNode) []int {
	out := make([]int, len(nodes))
	for i, node := range nodes {
		out[i] = node.Depth
	}
	return out
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAddRelationValidatesWords(t *testing.T) {
	s := newExpansionSet()

	if err := s.AddRelation("  ", "b"); !errors.Is(err, impl.ErrInvalidWord) {
		t.Fatalf("blank From error = %v, want ErrInvalidWord", err)
	}
	if err := s.AddRelation("a", ""); !errors.Is(err, impl.ErrInvalidWord) {
		t.Fatalf("blank To error = %v, want ErrInvalidWord", err)
	}
	mustAddRelation(t, s, "a", "b")
	found, err := s.RelationExists("a", "b")
	if err != nil {
		t.Fatalf("RelationExists(a,b) failed: %v", err)
	}
	if !found {
		t.Fatal("RelationExists(a,b) = false after AddRelation")
	}
	if got := s.RelationCount(); got != 1 {
		t.Fatalf("RelationCount = %d, want 1", got)
	}
	if got := s.WordCount(); got != 2 {
		t.Fatalf("WordCount = %d, want 2", got)
	}
	if err := s.AddRelation("a", "b"); !errors.Is(err, impl.ErrRelationExists) {
		t.Fatalf("duplicate relation error = %v, want ErrRelationExists", err)
	}
}

func TestAddRelationEnforcesRelationLimit(t *testing.T) {
	s := impl.NewSearchSynonymExpansion(impl.ExpansionConfig{MaxDepth: 4, MaxResults: 50, MaxRelations: 2})

	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "a", "c")
	if err := s.AddRelation("b", "d"); !errors.Is(err, impl.ErrRelationLimit) {
		t.Fatalf("over limit error = %v, want ErrRelationLimit", err)
	}
	if got := s.RelationCount(); got != 2 {
		t.Fatalf("RelationCount at limit = %d, want 2", got)
	}
	if err := s.RemoveRelation("a", "b"); err != nil {
		t.Fatalf("RemoveRelation(a,b) failed: %v", err)
	}
	mustAddRelation(t, s, "b", "d")
	if got := s.RelationCount(); got != 2 {
		t.Fatalf("RelationCount after reuse = %d, want 2", got)
	}
}

func TestRemoveRelationAndLookup(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "a", "c")

	if err := s.RemoveRelation("a", "b"); err != nil {
		t.Fatalf("RemoveRelation(a,b) failed: %v", err)
	}
	found, err := s.RelationExists("a", "b")
	if err != nil {
		t.Fatalf("RelationExists(a,b) failed: %v", err)
	}
	if found {
		t.Fatal("RelationExists(a,b) = true after RemoveRelation")
	}
	if err := s.RemoveRelation("a", "b"); !errors.Is(err, impl.ErrRelationNotFound) {
		t.Fatalf("second RemoveRelation error = %v, want ErrRelationNotFound", err)
	}
	if err := s.RemoveRelation(" ", "c"); !errors.Is(err, impl.ErrInvalidWord) {
		t.Fatalf("blank RemoveRelation error = %v, want ErrInvalidWord", err)
	}
	neighbors, err := s.Outgoing("a")
	if err != nil {
		t.Fatalf("Outgoing(a) failed: %v", err)
	}
	if !equalStrings(neighbors, []string{"c"}) {
		t.Fatalf("Outgoing(a) = %v, want [c]", neighbors)
	}
}

func TestOutgoingReturnsSortedNeighbors(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "delta")
	mustAddRelation(t, s, "a", "bravo")
	mustAddRelation(t, s, "a", "charlie")

	neighbors, err := s.Outgoing("a")
	if err != nil {
		t.Fatalf("Outgoing(a) failed: %v", err)
	}
	if !equalStrings(neighbors, []string{"bravo", "charlie", "delta"}) {
		t.Fatalf("Outgoing(a) = %v, want sorted neighbors", neighbors)
	}
	empty, err := s.Outgoing("unknown")
	if err != nil {
		t.Fatalf("Outgoing(unknown) failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("Outgoing(unknown) = %v, want empty", empty)
	}
	if _, err := s.Outgoing(""); !errors.Is(err, impl.ErrInvalidWord) {
		t.Fatalf("blank Outgoing error = %v, want ErrInvalidWord", err)
	}
}

func TestExpandWithoutRelationsReturnsEmpty(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")

	result, err := s.Expand("b")
	if err != nil {
		t.Fatalf("Expand(b) failed: %v", err)
	}
	if len(result.Nodes) != 0 {
		t.Fatalf("Expand(b) nodes = %v, want none", expandedWords(result.Nodes))
	}
	if result.Reason != impl.ExpansionReasonNone {
		t.Fatalf("Expand(b) reason = %q, want empty", result.Reason)
	}
	if !equalStrings(result.Visited, []string{"b"}) {
		t.Fatalf("Expand(b) visited = %v, want [b]", result.Visited)
	}
	if _, err := s.Expand("   "); !errors.Is(err, impl.ErrInvalidWord) {
		t.Fatalf("blank Expand error = %v, want ErrInvalidWord", err)
	}
}

func TestExpandPropagatesLayerByLayer(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "c")
	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "b", "d")
	mustAddRelation(t, s, "c", "e")

	result, err := s.Expand("a")
	if err != nil {
		t.Fatalf("Expand(a) failed: %v", err)
	}
	if got := expandedWords(result.Nodes); !equalStrings(got, []string{"b", "c", "d", "e"}) {
		t.Fatalf("Expand(a) words = %v, want [b c d e]", got)
	}
	wantDepths := []int{1, 1, 2, 2}
	for i, depth := range expandedDepths(result.Nodes) {
		if depth != wantDepths[i] {
			t.Fatalf("node %q depth = %d, want %d", result.Nodes[i].Word, depth, wantDepths[i])
		}
	}
	via := map[string]string{}
	for _, node := range result.Nodes {
		via[node.Word] = node.Via
	}
	if via["d"] != "b" || via["e"] != "c" || via["b"] != "a" {
		t.Fatalf("parent words = %v, want d<-b, e<-c, b<-a", via)
	}
	if result.Reason != impl.ExpansionReasonNone {
		t.Fatalf("Expand(a) reason = %q, want empty", result.Reason)
	}
}

func TestExpandStopsAtDepthFour(t *testing.T) {
	s := newExpansionSet()
	chain := []string{"a", "b", "c", "d", "e", "f"}
	for i := 0; i+1 < len(chain); i++ {
		mustAddRelation(t, s, chain[i], chain[i+1])
	}

	result, err := s.Expand("a")
	if err != nil {
		t.Fatalf("Expand(a) failed: %v", err)
	}
	if got := expandedWords(result.Nodes); !equalStrings(got, []string{"b", "c", "d", "e"}) {
		t.Fatalf("Expand(a) words = %v, want [b c d e]", got)
	}
	for _, node := range result.Nodes {
		if node.Word == "f" {
			t.Fatal("expansion crossed the depth budget and reached f")
		}
	}
	if result.Reason != impl.ExpansionReasonDepth {
		t.Fatalf("Expand(a) reason = %q, want %q", result.Reason, impl.ExpansionReasonDepth)
	}
	if result.TruncatedAt != 4 {
		t.Fatalf("Expand(a) TruncatedAt = %d, want 4", result.TruncatedAt)
	}
}

func TestExpandMarksCycle(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "b", "c")
	mustAddRelation(t, s, "c", "a")

	result, err := s.Expand("a")
	if err != nil {
		t.Fatalf("Expand(a) failed: %v", err)
	}
	if got := expandedWords(result.Nodes); !equalStrings(got, []string{"b", "c"}) {
		t.Fatalf("Expand(a) words = %v, want [b c]", got)
	}
	if !equalStrings(result.CycleWords, []string{"a"}) {
		t.Fatalf("cycle words = %v, want [a]", result.CycleWords)
	}
	if result.Reason != impl.ExpansionReasonCycle {
		t.Fatalf("Expand(a) reason = %q, want %q", result.Reason, impl.ExpansionReasonCycle)
	}
	seen := map[string]int{}
	for _, node := range result.Nodes {
		seen[node.Word]++
	}
	if seen["a"] != 0 {
		t.Fatal("cycle root appeared again in expansion nodes")
	}
}

func TestExpandTruncatesByBudgetShallowFirst(t *testing.T) {
	s := newExpansionSet()
	firstLayer := 10
	perParent := 8
	for i := 1; i <= firstLayer; i++ {
		parent := fmt.Sprintf("p%02d", i)
		mustAddRelation(t, s, "root", parent)
		for j := 1; j <= perParent; j++ {
			mustAddRelation(t, s, parent, fmt.Sprintf("p%02dc%02d", i, j))
		}
	}

	result, err := s.Expand("root")
	if err != nil {
		t.Fatalf("Expand(root) failed: %v", err)
	}
	if len(result.Nodes) != 50 {
		t.Fatalf("Expand(root) nodes = %d, want 50", len(result.Nodes))
	}
	for i := 0; i < firstLayer; i++ {
		if result.Nodes[i].Depth != 1 {
			t.Fatalf("node %d depth = %d, want 1", i, result.Nodes[i].Depth)
		}
	}
	// 50 slots = 10 complete layer-1 words + 40 layer-2 words. Layer 2 is
	// emitted in lexicographic order, so the kept prefix is the first 40 of
	// the 80 pXXcYY words: p01c01..p05c08 (five parents x eight children).
	// p08c08 is lex rank 64 and cannot be the 40th kept word under the
	// required layer/lex ordering with exactly 50 results.
	if result.Nodes[10].Word != "p01c01" || result.Nodes[49].Word != "p05c08" {
		t.Fatalf("budget slice boundaries = %q..%q, want p01c01..p05c08 (lex prefix of truncated layer)", result.Nodes[10].Word, result.Nodes[49].Word)
	}
	for _, node := range result.Nodes {
		if node.Word == "p09c01" {
			t.Fatal("later layer word kept while budget should have cut it")
		}
	}
	if result.Reason != impl.ExpansionReasonBudget {
		t.Fatalf("Expand(root) reason = %q, want %q", result.Reason, impl.ExpansionReasonBudget)
	}
	if result.TruncatedAt != 2 {
		t.Fatalf("Expand(root) TruncatedAt = %d, want 2", result.TruncatedAt)
	}
}

func TestExpandIsDeterministicAcrossRuns(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "a", "c")
	mustAddRelation(t, s, "b", "d")
	mustAddRelation(t, s, "b", "e")
	mustAddRelation(t, s, "c", "f")

	first, err := s.Expand("a")
	if err != nil {
		t.Fatalf("first Expand(a) failed: %v", err)
	}
	second, err := s.Expand("a")
	if err != nil {
		t.Fatalf("second Expand(a) failed: %v", err)
	}
	if !equalStrings(expandedWords(first.Nodes), expandedWords(second.Nodes)) {
		t.Fatalf("expansion order changed: %v vs %v", expandedWords(first.Nodes), expandedWords(second.Nodes))
	}
	for i := range first.Nodes {
		if first.Nodes[i] != second.Nodes[i] {
			t.Fatalf("node %d changed between runs: %+v vs %+v", i, first.Nodes[i], second.Nodes[i])
		}
	}
	if first.Reason != second.Reason || first.TruncatedAt != second.TruncatedAt {
		t.Fatalf("expansion conclusions changed: %+v vs %+v", first, second)
	}
}

func TestExpandDoesNotMutateRelations(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "a", "c")

	before := s.RelationCount()
	if _, err := s.Expand("a"); err != nil {
		t.Fatalf("Expand(a) failed: %v", err)
	}
	if got := s.RelationCount(); got != before {
		t.Fatalf("RelationCount changed by Expand: got %d, want %d", got, before)
	}
	neighbors, err := s.Outgoing("a")
	if err != nil {
		t.Fatalf("Outgoing(a) failed: %v", err)
	}
	if !equalStrings(neighbors, []string{"b", "c"}) {
		t.Fatalf("Outgoing(a) = %v, want [b c]", neighbors)
	}
}

func TestTruncationReasonReportsLastExpansion(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "root", "p01")
	for j := 1; j <= 60; j++ {
		mustAddRelation(t, s, "p01", fmt.Sprintf("leaf%02d", j))
	}
	if _, err := s.Expand("root"); err != nil {
		t.Fatalf("Expand(root) failed: %v", err)
	}
	reason, err := s.TruncationReason("root")
	if err != nil {
		t.Fatalf("TruncationReason(root) failed: %v", err)
	}
	if reason != impl.ExpansionReasonBudget {
		t.Fatalf("TruncationReason(root) = %q, want %q", reason, impl.ExpansionReasonBudget)
	}
	mustAddRelation(t, s, "solo", "only")
	if _, err := s.Expand("solo"); err != nil {
		t.Fatalf("Expand(solo) failed: %v", err)
	}
	reason, err = s.TruncationReason("solo")
	if err != nil {
		t.Fatalf("TruncationReason(solo) failed: %v", err)
	}
	if reason != impl.ExpansionReasonNone {
		t.Fatalf("TruncationReason(solo) = %q, want empty", reason)
	}
	if _, err := s.TruncationReason("never-expanded"); !errors.Is(err, impl.ErrNoExpansion) {
		t.Fatalf("TruncationReason(missing) error = %v, want ErrNoExpansion", err)
	}
}

func TestSnapshotRestoreKeepsRelations(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "b", "c")

	blob, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := s.RemoveRelation("a", "b"); err != nil {
		t.Fatalf("RemoveRelation(a,b) failed: %v", err)
	}

	restored := newExpansionSet()
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	found, err := restored.RelationExists("a", "b")
	if err != nil {
		t.Fatalf("RelationExists(a,b) failed: %v", err)
	}
	if !found {
		t.Fatal("relation a->b missing after restore")
	}
	if got := restored.RelationCount(); got != 2 {
		t.Fatalf("restored RelationCount = %d, want 2", got)
	}
	result, err := restored.Expand("a")
	if err != nil {
		t.Fatalf("Expand(a) after restore failed: %v", err)
	}
	if got := expandedWords(result.Nodes); !equalStrings(got, []string{"b", "c"}) {
		t.Fatalf("restored expansion = %v, want [b c]", got)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")

	if err := s.Restore([]byte("broken-payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad Restore error = %v, want ErrBadSnapshot", err)
	}
	found, err := s.RelationExists("a", "b")
	if err != nil {
		t.Fatalf("RelationExists(a,b) failed: %v", err)
	}
	if !found {
		t.Fatal("bad Restore destroyed existing relations")
	}
}

func TestExpandReportsVisitedWords(t *testing.T) {
	s := newExpansionSet()
	mustAddRelation(t, s, "a", "b")
	mustAddRelation(t, s, "a", "c")
	mustAddRelation(t, s, "b", "d")

	result, err := s.Expand("a")
	if err != nil {
		t.Fatalf("Expand(a) failed: %v", err)
	}
	if !equalStrings(result.Visited, []string{"a", "b", "c", "d"}) {
		t.Fatalf("visited words = %v, want [a b c d]", result.Visited)
	}
	seen := map[string]bool{}
	for _, word := range result.Visited {
		if seen[word] {
			t.Fatalf("visited word %q repeated", word)
		}
		seen[word] = true
	}
}
