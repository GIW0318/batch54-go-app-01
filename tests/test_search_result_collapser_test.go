package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch54-go-app-search-07"
)

func newCollapser() *impl.SearchResultCollapser {
	return impl.NewSearchResultCollapser(impl.CollapseConfig{
		MaxGroups:            6,
		MaxResultsPerGroup:   8,
		MaxReselectsPerGroup: 5,
	})
}

func submitResult(t *testing.T, c *impl.SearchResultCollapser, key, group string, score float64) {
	t.Helper()
	err := c.SubmitResult(impl.SearchDocument{Key: key, GroupKey: group, Score: score, Title: key})
	if err != nil {
		t.Fatalf("SubmitResult(%q,%q,%v) failed: %v", key, group, score, err)
	}
}

func TestSubmitResultValidatesDocument(t *testing.T) {
	c := newCollapser()

	if err := c.SubmitResult(impl.SearchDocument{Key: "  ", GroupKey: "g1", Score: 1}); !errors.Is(err, impl.ErrInvalidDocument) {
		t.Fatalf("blank key error = %v, want ErrInvalidDocument", err)
	}
	if err := c.SubmitResult(impl.SearchDocument{Key: "doc-a", GroupKey: "", Score: 1}); !errors.Is(err, impl.ErrInvalidGroupKey) {
		t.Fatalf("blank group error = %v, want ErrInvalidGroupKey", err)
	}
	if err := c.SubmitResult(impl.SearchDocument{Key: "doc-a", GroupKey: "g1", Score: math.NaN()}); !errors.Is(err, impl.ErrInvalidDocument) {
		t.Fatalf("nan score error = %v, want ErrInvalidDocument", err)
	}
	submitResult(t, c, "doc-a", "g1", 5)
	if err := c.SubmitResult(impl.SearchDocument{Key: "doc-a", GroupKey: "g1", Score: 9}); !errors.Is(err, impl.ErrDuplicateResult) {
		t.Fatalf("duplicate result error = %v, want ErrDuplicateResult", err)
	}
}

func TestGroupCountIsPreCollapseTotal(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 9)
	submitResult(t, c, "doc-b", "g1", 7)
	submitResult(t, c, "doc-c", "g1", 5)

	group, err := c.Collapse("g1")
	if err != nil {
		t.Fatalf("Collapse failed: %v", err)
	}
	if group.Count != 3 {
		t.Fatalf("collapsed count = %d, want 3", group.Count)
	}
	if !group.Collapsed {
		t.Fatal("collapsed flag = false, want true")
	}
	if group.Representative != "doc-a" {
		t.Fatalf("representative = %q, want doc-a", group.Representative)
	}
	if count, err := c.GroupCount("g1"); err != nil || count != 3 {
		t.Fatalf("GroupCount = %d, %v; want 3, nil", count, err)
	}
	if got := len(c.Results("g1")); got != 3 {
		t.Fatalf("pre-collapse results = %d, want 3", got)
	}
	groups := c.Groups()
	if len(groups) != 1 || groups[0].Count != 3 {
		t.Fatalf("Groups() = %+v, want one group with count 3", groups)
	}
}

func TestCollapseReturnsOneRepresentativePerGroup(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 9)
	submitResult(t, c, "doc-b", "g1", 8)
	submitResult(t, c, "doc-c", "g2", 7)
	submitResult(t, c, "doc-d", "g2", 6)

	groups, err := c.CollapseAll()
	if err != nil {
		t.Fatalf("CollapseAll failed: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("collapsed group count = %d, want 2", len(groups))
	}
	byKey := map[string]impl.CollapsedGroup{}
	for _, group := range groups {
		byKey[group.GroupKey] = group
	}
	if got := byKey["g1"]; got.Count != 2 || got.Representative != "doc-a" {
		t.Fatalf("group g1 = %+v, want count 2 rep doc-a", got)
	}
	if got := byKey["g2"]; got.Count != 2 || got.Representative != "doc-c" {
		t.Fatalf("group g2 = %+v, want count 2 rep doc-c", got)
	}
}

func TestTieBrokenByDocumentKey(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-b", "g1", 5)
	submitResult(t, c, "doc-a", "g1", 5)
	submitResult(t, c, "doc-d", "g2", 7)
	submitResult(t, c, "doc-c", "g2", 7)

	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse(g1) failed: %v", err)
	}
	rep, err := c.Representative("g1")
	if err != nil {
		t.Fatalf("Representative(g1) failed: %v", err)
	}
	if rep.Key != "doc-a" {
		t.Fatalf("tied representative = %q, want doc-a", rep.Key)
	}
	if _, err := c.Collapse("g2"); err != nil {
		t.Fatalf("Collapse(g2) failed: %v", err)
	}
	rep, err = c.Representative("g2")
	if err != nil {
		t.Fatalf("Representative(g2) failed: %v", err)
	}
	if rep.Key != "doc-c" {
		t.Fatalf("tied representative = %q, want doc-c", rep.Key)
	}
}

func TestRepresentativeFollowsScoreOrder(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-low", "g1", 3)
	submitResult(t, c, "doc-mid", "g1", 7)
	submitResult(t, c, "doc-high", "g1", 9)

	group, err := c.Collapse("g1")
	if err != nil {
		t.Fatalf("Collapse failed: %v", err)
	}
	if group.Representative != "doc-high" {
		t.Fatalf("representative = %q, want doc-high", group.Representative)
	}
	rep, err := c.Representative("g1")
	if err != nil {
		t.Fatalf("Representative failed: %v", err)
	}
	if rep.Key != "doc-high" || rep.Score != 9 {
		t.Fatalf("representative document = %+v, want doc-high with score 9", rep)
	}
}

func TestDeleteRepresentativeReselectsNext(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 10)
	submitResult(t, c, "doc-b", "g1", 8)
	submitResult(t, c, "doc-c", "g1", 6)
	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse failed: %v", err)
	}

	if err := c.DeleteResult("doc-a"); err != nil {
		t.Fatalf("DeleteResult(doc-a) failed: %v", err)
	}
	rep, err := c.Representative("g1")
	if err != nil {
		t.Fatalf("Representative after delete failed: %v", err)
	}
	if rep.Key != "doc-b" {
		t.Fatalf("representative after delete = %q, want doc-b", rep.Key)
	}
	count, err := c.GroupCount("g1")
	if err != nil || count != 2 {
		t.Fatalf("GroupCount after delete = %d, %v; want 2, nil", count, err)
	}
	groups := c.Groups()
	if len(groups) != 1 || groups[0].GroupKey != "g1" || groups[0].Count != 2 {
		t.Fatalf("Groups after delete = %+v, want g1 with count 2", groups)
	}
}

func TestDeleteNonRepresentativeKeepsRepresentativeAndCount(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 10)
	submitResult(t, c, "doc-b", "g1", 8)
	submitResult(t, c, "doc-c", "g1", 6)
	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse failed: %v", err)
	}

	if err := c.DeleteResult("doc-c"); err != nil {
		t.Fatalf("DeleteResult(doc-c) failed: %v", err)
	}
	rep, err := c.Representative("g1")
	if err != nil {
		t.Fatalf("Representative failed: %v", err)
	}
	if rep.Key != "doc-a" {
		t.Fatalf("representative = %q, want doc-a", rep.Key)
	}
	if count, err := c.GroupCount("g1"); err != nil || count != 2 {
		t.Fatalf("GroupCount = %d, %v; want 2, nil", count, err)
	}
	if err := c.DeleteResult("doc-zzz"); !errors.Is(err, impl.ErrResultNotFound) {
		t.Fatalf("DeleteResult(unknown) error = %v, want ErrResultNotFound", err)
	}
}

func TestReselectKeepsCountAndIdentity(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 10)
	submitResult(t, c, "doc-b", "g1", 8)
	submitResult(t, c, "doc-c", "g1", 6)
	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse failed: %v", err)
	}

	first, err := c.Reselect("g1")
	if err != nil {
		t.Fatalf("Reselect failed: %v", err)
	}
	second, err := c.Reselect("g1")
	if err != nil {
		t.Fatalf("second Reselect failed: %v", err)
	}
	for _, group := range []impl.CollapsedGroup{first, second} {
		if group.GroupKey != "g1" || group.Count != 3 || !group.Collapsed {
			t.Fatalf("reselect result = %+v, want g1 count 3 collapsed", group)
		}
		if group.Representative != "doc-a" {
			t.Fatalf("reselect representative = %q, want doc-a", group.Representative)
		}
	}
}

func TestReselectLimitEnforced(t *testing.T) {
	c := impl.NewSearchResultCollapser(impl.CollapseConfig{
		MaxGroups:            4,
		MaxResultsPerGroup:   8,
		MaxReselectsPerGroup: 2,
	})
	submitResult(t, c, "doc-a", "g1", 10)
	submitResult(t, c, "doc-b", "g1", 8)
	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse failed: %v", err)
	}
	if _, err := c.Reselect("g1"); err != nil {
		t.Fatalf("first Reselect failed: %v", err)
	}
	if _, err := c.Reselect("g1"); err != nil {
		t.Fatalf("second Reselect failed: %v", err)
	}
	if _, err := c.Reselect("g1"); !errors.Is(err, impl.ErrReselectLimit) {
		t.Fatalf("third Reselect error = %v, want ErrReselectLimit", err)
	}
	rep, err := c.Representative("g1")
	if err != nil {
		t.Fatalf("Representative failed: %v", err)
	}
	if rep.Key != "doc-a" {
		t.Fatalf("representative after limit = %q, want doc-a", rep.Key)
	}
	if count, err := c.GroupCount("g1"); err != nil || count != 2 {
		t.Fatalf("GroupCount after limit = %d, %v; want 2, nil", count, err)
	}
}

func TestExpandReturnsAllResultsInOrder(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-b", "g1", 9)
	submitResult(t, c, "doc-a", "g1", 9)
	submitResult(t, c, "doc-c", "g1", 4)
	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse failed: %v", err)
	}

	expanded, err := c.Expand("g1")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if len(expanded) != 3 {
		t.Fatalf("expanded result count = %d, want 3", len(expanded))
	}
	wantOrder := []string{"doc-a", "doc-b", "doc-c"}
	for i, want := range wantOrder {
		if expanded[i].Key != want {
			t.Fatalf("expanded[%d] = %q, want %q", i, expanded[i].Key, want)
		}
	}
	if count, err := c.GroupCount("g1"); err != nil || count != 3 {
		t.Fatalf("GroupCount after expand = %d, %v; want 3, nil", count, err)
	}
	if group, err := c.Collapse("g1"); err != nil || group.Count != 3 {
		t.Fatalf("re-Collapse = %+v, %v; want count 3", group, err)
	}
}

func TestUnknownGroupLookups(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 5)

	if _, err := c.GroupCount("g-x"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("GroupCount(unknown) error = %v, want ErrGroupNotFound", err)
	}
	if _, err := c.Representative("g-x"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("Representative(unknown) error = %v, want ErrGroupNotFound", err)
	}
	if _, err := c.Collapse("g-x"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("Collapse(unknown) error = %v, want ErrGroupNotFound", err)
	}
	if _, err := c.Expand("g-x"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("Expand(unknown) error = %v, want ErrGroupNotFound", err)
	}
	if _, err := c.Explain("g-x"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("Explain(unknown) error = %v, want ErrGroupNotFound", err)
	}
	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse(g1) failed: %v", err)
	}
}

func TestGroupCapacityLimit(t *testing.T) {
	c := impl.NewSearchResultCollapser(impl.CollapseConfig{
		MaxGroups:            2,
		MaxResultsPerGroup:   8,
		MaxReselectsPerGroup: 5,
	})
	submitResult(t, c, "doc-a", "g1", 9)
	submitResult(t, c, "doc-b", "g2", 8)

	err := c.SubmitResult(impl.SearchDocument{Key: "doc-c", GroupKey: "g3", Score: 7})
	if !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("third group error = %v, want ErrGroupLimit", err)
	}
	if _, err := c.GroupCount("g3"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("rejected group lookup error = %v, want ErrGroupNotFound", err)
	}
	if count, err := c.GroupCount("g1"); err != nil || count != 1 {
		t.Fatalf("GroupCount(g1) = %d, %v; want 1, nil", count, err)
	}
}

func TestGroupSizeLimit(t *testing.T) {
	c := impl.NewSearchResultCollapser(impl.CollapseConfig{
		MaxGroups:            4,
		MaxResultsPerGroup:   2,
		MaxReselectsPerGroup: 5,
	})
	submitResult(t, c, "doc-a", "g1", 9)
	submitResult(t, c, "doc-b", "g1", 8)

	err := c.SubmitResult(impl.SearchDocument{Key: "doc-c", GroupKey: "g1", Score: 7})
	if !errors.Is(err, impl.ErrGroupFull) {
		t.Fatalf("third result error = %v, want ErrGroupFull", err)
	}
	if count, err := c.GroupCount("g1"); err != nil || count != 2 {
		t.Fatalf("GroupCount after full rejection = %d, %v; want 2, nil", count, err)
	}
}

func TestSnapshotRestoreKeepsGroupsRepresentativesAndCount(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 10)
	submitResult(t, c, "doc-b", "g1", 8)
	submitResult(t, c, "doc-c", "g2", 6)
	if _, err := c.Collapse("g1"); err != nil {
		t.Fatalf("Collapse(g1) failed: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCollapser()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if count, err := restored.GroupCount("g1"); err != nil || count != 2 {
		t.Fatalf("restored GroupCount(g1) = %d, %v; want 2, nil", count, err)
	}
	if rep, err := restored.Representative("g1"); err != nil || rep.Key != "doc-a" {
		t.Fatalf("restored representative = %+v, %v; want doc-a", rep, err)
	}
	if count, err := restored.GroupCount("g2"); err != nil || count != 1 {
		t.Fatalf("restored GroupCount(g2) = %d, %v; want 1, nil", count, err)
	}
	if err := restored.DeleteResult("doc-a"); err != nil {
		t.Fatalf("DeleteResult after restore failed: %v", err)
	}
	if rep, err := restored.Representative("g1"); err != nil || rep.Key != "doc-b" {
		t.Fatalf("restored representative after delete = %+v, %v; want doc-b", rep, err)
	}

	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if count, err := restored.GroupCount("g1"); err != nil || count != 1 {
		t.Fatalf("GroupCount after malformed restore = %d, %v; want 1, nil", count, err)
	}
}

func TestSetGroupKeyMovesResultAndCounts(t *testing.T) {
	c := newCollapser()
	submitResult(t, c, "doc-a", "g1", 10)
	submitResult(t, c, "doc-b", "g1", 8)
	submitResult(t, c, "doc-c", "g2", 6)

	if err := c.SetGroupKey("doc-b", "g2"); err != nil {
		t.Fatalf("SetGroupKey failed: %v", err)
	}
	if count, err := c.GroupCount("g1"); err != nil || count != 1 {
		t.Fatalf("GroupCount(g1) = %d, %v; want 1, nil", count, err)
	}
	if count, err := c.GroupCount("g2"); err != nil || count != 2 {
		t.Fatalf("GroupCount(g2) = %d, %v; want 2, nil", count, err)
	}
	if rep, err := c.Representative("g2"); err != nil || rep.Key != "doc-b" {
		t.Fatalf("g2 representative = %+v, %v; want doc-b", rep, err)
	}
	if err := c.SetGroupKey("doc-zzz", "g2"); !errors.Is(err, impl.ErrResultNotFound) {
		t.Fatalf("SetGroupKey(unknown) error = %v, want ErrResultNotFound", err)
	}
	if err := c.SetGroupKey("doc-a", "  "); !errors.Is(err, impl.ErrInvalidGroupKey) {
		t.Fatalf("SetGroupKey(blank) error = %v, want ErrInvalidGroupKey", err)
	}
}
