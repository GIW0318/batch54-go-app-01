package task

import (
	"errors"
	"math"
	"testing"
	"time"

	impl "gsb/batch54-go-app-search-05"
)

var suggestionBaseTime = time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)

const suggestionHalfLife = 7 * 24 * time.Hour

func newSuggestionIndex() *impl.SearchSuggestionIndex {
	return impl.NewSearchSuggestionIndex(impl.SuggestionConfig{
		HalfLife:     suggestionHalfLife,
		MaxPrefixLen: 12,
		MaxPerPrefix: 20,
		MaxEntries:   1000,
		MinScore:     1,
	})
}

func submitSuggestion(t *testing.T, s *impl.SearchSuggestionIndex, term string, weight float64) impl.Suggestion {
	t.Helper()
	suggestion, err := s.SubmitSuggestion(term, weight)
	if err != nil {
		t.Fatalf("SubmitSuggestion(%q,%v) failed: %v", term, weight, err)
	}
	return suggestion
}

func querySuggestionPrefix(t *testing.T, s *impl.SearchSuggestionIndex, prefix string) []impl.Suggestion {
	t.Helper()
	results, err := s.QueryPrefix(prefix)
	if err != nil {
		t.Fatalf("QueryPrefix(%q) failed: %v", prefix, err)
	}
	return results
}

func suggestionTerms(results []impl.Suggestion) []string {
	terms := make([]string, 0, len(results))
	for _, result := range results {
		terms = append(terms, result.Term)
	}
	return terms
}

func TestSubmitCreatesActiveEntry(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)

	suggestion := submitSuggestion(t, s, "apple", 10)
	if suggestion.State != impl.SuggestionStateActive {
		t.Fatalf("new suggestion state = %q, want %q", suggestion.State, impl.SuggestionStateActive)
	}
	if suggestion.Heat != 10 {
		t.Fatalf("new suggestion heat = %v, want 10", suggestion.Heat)
	}
	if !suggestion.SubmittedAt.Equal(suggestionBaseTime) {
		t.Fatalf("submit time = %v, want %v", suggestion.SubmittedAt, suggestionBaseTime)
	}
	detail, ok := s.SuggestionDetail("apple")
	if !ok {
		t.Fatal("SuggestionDetail(apple) not found after submit")
	}
	if detail.Heat != 10 || detail.State != impl.SuggestionStateActive {
		t.Fatalf("detail = %+v, want active heat 10", detail)
	}
	if _, err := s.SubmitSuggestion("  ", 1); !errors.Is(err, impl.ErrInvalidTerm) {
		t.Fatalf("blank term error = %v, want ErrInvalidTerm", err)
	}
	if _, err := s.SubmitSuggestion("zero", 0); !errors.Is(err, impl.ErrInvalidWeight) {
		t.Fatalf("zero weight error = %v, want ErrInvalidWeight", err)
	}
}

func TestEntryLimitRejected(t *testing.T) {
	s := impl.NewSearchSuggestionIndex(impl.SuggestionConfig{
		HalfLife:     suggestionHalfLife,
		MaxPrefixLen: 12,
		MaxPerPrefix: 20,
		MaxEntries:   1,
		MinScore:     1,
	})
	s.SetNow(suggestionBaseTime)

	submitSuggestion(t, s, "first", 3)
	if _, err := s.SubmitSuggestion("second", 3); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("second submit error = %v, want ErrEntryLimit", err)
	}
	if _, ok := s.SuggestionDetail("first"); !ok {
		t.Fatal("existing entry lost after rejected submit")
	}
}

func TestBlockedTermCannotBeSubmitted(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)

	hidden, err := s.BlockTerm("secret")
	if err != nil {
		t.Fatalf("BlockTerm(secret) failed: %v", err)
	}
	if hidden != 0 {
		t.Fatalf("BlockTerm(secret) hidden count = %d, want 0", hidden)
	}
	if _, err := s.SubmitSuggestion("secret", 5); !errors.Is(err, impl.ErrTermBlocked) {
		t.Fatalf("blocked submit error = %v, want ErrTermBlocked", err)
	}
	if _, ok := s.SuggestionDetail("secret"); ok {
		t.Fatal("blocked term is visible in detail")
	}
}

func TestQueryPrefixOrdersByScoreThenTerm(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "apply", 5)
	submitSuggestion(t, s, "apple", 10)
	submitSuggestion(t, s, "apricot", 10)
	submitSuggestion(t, s, "banana", 9)

	results := querySuggestionPrefix(t, s, "ap")
	if got := suggestionTerms(results); len(got) != 3 || got[0] != "apple" || got[1] != "apricot" || got[2] != "apply" {
		t.Fatalf("prefix ap terms = %v, want [apple apricot apply]", got)
	}
	if results[0].Heat != 10 || results[1].Heat != 10 || results[2].Heat != 5 {
		t.Fatalf("prefix ap heats = %v,%v,%v", results[0].Heat, results[1].Heat, results[2].Heat)
	}
	apricot := querySuggestionPrefix(t, s, "apr")
	if got := suggestionTerms(apricot); len(got) != 1 || got[0] != "apricot" {
		t.Fatalf("prefix apr terms = %v, want [apricot]", got)
	}
}

func TestQueryPrefixRespectsLimit(t *testing.T) {
	s := impl.NewSearchSuggestionIndex(impl.SuggestionConfig{
		HalfLife:     suggestionHalfLife,
		MaxPrefixLen: 12,
		MaxPerPrefix: 2,
		MaxEntries:   100,
		MinScore:     1,
	})
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "alpha", 3)
	submitSuggestion(t, s, "alto", 2)
	submitSuggestion(t, s, "alpine", 1)

	results := querySuggestionPrefix(t, s, "al")
	if len(results) != 2 {
		t.Fatalf("prefix al result count = %d, want 2", len(results))
	}
	if results[0].Term != "alpha" || results[1].Term != "alto" {
		t.Fatalf("prefix al terms = %v, want [alpha alto]", suggestionTerms(results))
	}
}

func TestQueryPrefixValidatesInput(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)

	if _, err := s.QueryPrefix("   "); !errors.Is(err, impl.ErrInvalidPrefix) {
		t.Fatalf("blank prefix error = %v, want ErrInvalidPrefix", err)
	}
	if _, err := s.QueryPrefix("abcdefghijklm"); !errors.Is(err, impl.ErrPrefixTooLong) {
		t.Fatalf("overlong prefix error = %v, want ErrPrefixTooLong", err)
	}
	results := querySuggestionPrefix(t, s, "abcdefghijkl")
	if len(results) != 0 {
		t.Fatalf("12-char prefix result count = %d, want 0", len(results))
	}
}

func TestQueryPrefixUnknownReturnsEmpty(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)

	results := querySuggestionPrefix(t, s, "zzz")
	if len(results) != 0 {
		t.Fatalf("unknown prefix result count = %d, want 0", len(results))
	}
}

func TestBlockHidesEntryAndUnblockRestores(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "wallet", 5)
	submitSuggestion(t, s, "water", 4)

	hidden, err := s.BlockTerm("wallet")
	if err != nil {
		t.Fatalf("BlockTerm(wallet) failed: %v", err)
	}
	if hidden != 1 {
		t.Fatalf("BlockTerm(wallet) hidden count = %d, want 1", hidden)
	}
	if _, ok := s.SuggestionDetail("wallet"); ok {
		t.Fatal("blocked wallet still visible in detail")
	}
	if results := querySuggestionPrefix(t, s, "wal"); len(results) != 0 {
		t.Fatalf("prefix wal result count = %d, want 0", len(results))
	}
	if results := querySuggestionPrefix(t, s, "wat"); len(results) != 1 || results[0].Term != "water" {
		t.Fatalf("prefix wat results = %v, want [water]", suggestionTerms(results))
	}

	restored, err := s.UnblockTerm("wallet")
	if err != nil {
		t.Fatalf("UnblockTerm(wallet) failed: %v", err)
	}
	if restored != 1 {
		t.Fatalf("UnblockTerm(wallet) restored count = %d, want 1", restored)
	}
	if _, ok := s.SuggestionDetail("wallet"); !ok {
		t.Fatal("wallet not visible after unblock")
	}
	if results := querySuggestionPrefix(t, s, "wal"); len(results) != 1 || results[0].Term != "wallet" {
		t.Fatalf("prefix wal after unblock = %v, want [wallet]", suggestionTerms(results))
	}
}

func TestRetireReclaimsPrefixNodes(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "solo", 5)

	before := s.PrefixNodeCount()
	if before == 0 {
		t.Fatal("prefix nodes were not created for solo")
	}
	retired, err := s.Retire("solo")
	if err != nil {
		t.Fatalf("Retire(solo) failed: %v", err)
	}
	if retired.State != impl.SuggestionStateRetired {
		t.Fatalf("retired state = %q, want %q", retired.State, impl.SuggestionStateRetired)
	}
	detail, ok := s.SuggestionDetail("solo")
	if !ok || detail.State != impl.SuggestionStateRetired {
		t.Fatalf("detail after retire = %+v ok=%v, want retired", detail, ok)
	}
	if results := querySuggestionPrefix(t, s, "solo"); len(results) != 0 {
		t.Fatalf("prefix solo after retire = %v, want empty", suggestionTerms(results))
	}
	if got := s.PrefixNodeCount(); got != 0 {
		t.Fatalf("prefix node count after retire = %d, want 0", got)
	}
	if got := s.CleanupEmptyPrefixes(); got != 0 {
		t.Fatalf("CleanupEmptyPrefixes after retire = %d, want 0", got)
	}
	if _, err := s.Retire("solo"); !errors.Is(err, impl.ErrTermState) {
		t.Fatalf("second Retire(solo) error = %v, want ErrTermState", err)
	}
	if _, err := s.Retire("missing"); !errors.Is(err, impl.ErrTermNotFound) {
		t.Fatalf("Retire(missing) error = %v, want ErrTermNotFound", err)
	}
}

func TestDecayHalvesScoreAfterHalfLife(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "news", 8)
	submitSuggestion(t, s, "note", 5)

	s.SetNow(suggestionBaseTime.Add(suggestionHalfLife))
	results := querySuggestionPrefix(t, s, "n")
	if len(results) != 2 {
		t.Fatalf("prefix n result count = %d, want 2", len(results))
	}
	if results[0].Term != "news" || results[1].Term != "note" {
		t.Fatalf("prefix n terms after one half-life = %v, want [news note]", suggestionTerms(results))
	}
	if math.Abs(results[0].Heat-4) > 1e-9 {
		t.Fatalf("news heat after one half-life = %v, want 4", results[0].Heat)
	}
	if math.Abs(results[1].Heat-2.5) > 1e-9 {
		t.Fatalf("note heat after one half-life = %v, want 2.5", results[1].Heat)
	}
}

func TestDecayBelowMinMovesToCandidate(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "stale", 4)

	s.SetNow(suggestionBaseTime.Add(3 * suggestionHalfLife))
	moved, err := s.DecaySweep(suggestionBaseTime.Add(3 * suggestionHalfLife))
	if err != nil {
		t.Fatalf("DecaySweep failed: %v", err)
	}
	if moved != 1 {
		t.Fatalf("DecaySweep transitions = %d, want 1", moved)
	}
	detail, ok := s.SuggestionDetail("stale")
	if !ok {
		t.Fatal("candidate disappeared from detail")
	}
	if detail.State != impl.SuggestionStateCandidate {
		t.Fatalf("decayed state = %q, want %q", detail.State, impl.SuggestionStateCandidate)
	}
	if math.Abs(detail.Heat-0.5) > 1e-9 {
		t.Fatalf("decayed heat = %v, want 0.5", detail.Heat)
	}
	if results := querySuggestionPrefix(t, s, "sta"); len(results) != 0 {
		t.Fatalf("candidate still in prefix results: %v", suggestionTerms(results))
	}
	if got := s.PrefixNodeCount(); got != 0 {
		t.Fatalf("prefix node count after decay = %d, want 0", got)
	}
}

func TestBoostRevivesCandidateAndValidates(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "fade", 4)

	s.SetNow(suggestionBaseTime.Add(3 * suggestionHalfLife))
	if _, err := s.DecaySweep(suggestionBaseTime.Add(3 * suggestionHalfLife)); err != nil {
		t.Fatalf("DecaySweep failed: %v", err)
	}
	boosted, err := s.BoostHeat("fade", 8)
	if err != nil {
		t.Fatalf("BoostHeat(fade) failed: %v", err)
	}
	if boosted.State != impl.SuggestionStateActive {
		t.Fatalf("boosted state = %q, want active", boosted.State)
	}
	if math.Abs(boosted.Heat-8.5) > 1e-9 {
		t.Fatalf("boosted heat = %v, want 8.5", boosted.Heat)
	}
	if results := querySuggestionPrefix(t, s, "fad"); len(results) != 1 || results[0].Term != "fade" {
		t.Fatalf("prefix fad after boost = %v, want [fade]", suggestionTerms(results))
	}
	if _, err := s.BoostHeat("missing", 2); !errors.Is(err, impl.ErrTermNotFound) {
		t.Fatalf("BoostHeat(missing) error = %v, want ErrTermNotFound", err)
	}
	if _, err := s.BoostHeat("fade", 0); !errors.Is(err, impl.ErrInvalidWeight) {
		t.Fatalf("BoostHeat(fade,0) error = %v, want ErrInvalidWeight", err)
	}
}

func TestRetiredTermCannotBeResubmitted(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "old", 3)
	if _, err := s.Retire("old"); err != nil {
		t.Fatalf("Retire(old) failed: %v", err)
	}
	if _, err := s.SubmitSuggestion("old", 1); !errors.Is(err, impl.ErrTermState) {
		t.Fatalf("resubmit retired term error = %v, want ErrTermState", err)
	}
}

func TestSnapshotRestoreKeepsHeatBlocksAndTree(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "alpha", 8)
	submitSuggestion(t, s, "beta", 6)
	if _, err := s.BlockTerm("beta"); err != nil {
		t.Fatalf("BlockTerm(beta) failed: %v", err)
	}
	nodes := s.PrefixNodeCount()

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newSuggestionIndex()
	restored.SetNow(suggestionBaseTime.Add(suggestionHalfLife))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	results := querySuggestionPrefix(t, restored, "a")
	if len(results) != 1 || results[0].Term != "alpha" {
		t.Fatalf("restored prefix a = %v, want [alpha]", suggestionTerms(results))
	}
	if math.Abs(results[0].Heat-4) > 1e-9 {
		t.Fatalf("restored alpha heat = %v, want 4", results[0].Heat)
	}
	if _, ok := restored.SuggestionDetail("beta"); ok {
		t.Fatal("restored index exposes blocked beta")
	}
	if hidden, err := restored.BlockTerm("beta"); err != nil || hidden != 0 {
		t.Fatalf("BlockTerm(beta) after restore = %d,%v, want 0,nil", hidden, err)
	}
	if got := restored.PrefixNodeCount(); got != nodes {
		t.Fatalf("restored prefix node count = %d, want %d", got, nodes)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	s := newSuggestionIndex()
	s.SetNow(suggestionBaseTime)
	submitSuggestion(t, s, "keep", 2)

	if err := s.Restore([]byte(`{"entries":[{"term":"keep"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := s.SuggestionDetail("keep"); !ok {
		t.Fatal("existing entry lost after malformed restore")
	}
}
