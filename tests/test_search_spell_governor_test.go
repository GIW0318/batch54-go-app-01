package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-search-03"
)

var spellNow = time.Date(2026, 4, 13, 10, 30, 0, 0, time.UTC)

func newGovernor(cfg impl.SpellConfig) *impl.SearchSpellGovernor {
	g := impl.NewSearchSpellGovernor(cfg)
	g.SetNow(spellNow)
	return g
}

func addWord(t *testing.T, g *impl.SearchSpellGovernor, term string, frequency int) {
	t.Helper()
	if err := g.AddDictionaryWord(term, frequency); err != nil {
		t.Fatalf("AddDictionaryWord(%q, %d) failed: %v", term, frequency, err)
	}
}

func submitTerm(t *testing.T, g *impl.SearchSpellGovernor, term string) impl.QueryResult {
	t.Helper()
	result, err := g.SubmitQuery(term)
	if err != nil {
		t.Fatalf("SubmitQuery(%q) failed: %v", term, err)
	}
	return result
}

func TestProtectedWordRegistry(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 2, HighFrequencyTop: 100})
	if err := g.RegisterProtected("beta"); err != nil {
		t.Fatalf("RegisterProtected(beta) failed: %v", err)
	}
	if err := g.RegisterProtected("alpha"); err != nil {
		t.Fatalf("RegisterProtected(alpha) failed: %v", err)
	}
	if !g.IsProtected("alpha") || !g.IsProtected("beta") {
		t.Fatalf("protected lookup failed, words = %v", g.ProtectedWords())
	}
	words := g.ProtectedWords()
	if len(words) != 2 || words[0] != "alpha" || words[1] != "beta" {
		t.Fatalf("ProtectedWords = %v, want [alpha beta]", words)
	}
	if err := g.RegisterProtected("alpha"); !errors.Is(err, impl.ErrProtectedExists) {
		t.Fatalf("duplicate protected error = %v, want ErrProtectedExists", err)
	}
	if err := g.RegisterProtected("gamma"); !errors.Is(err, impl.ErrProtectedLimit) {
		t.Fatalf("third protected error = %v, want ErrProtectedLimit", err)
	}
	if err := g.RegisterProtected("  "); !errors.Is(err, impl.ErrInvalidTerm) {
		t.Fatalf("blank protected error = %v, want ErrInvalidTerm", err)
	}
	if err := g.RemoveProtected("alpha"); err != nil {
		t.Fatalf("RemoveProtected(alpha) failed: %v", err)
	}
	if g.IsProtected("alpha") {
		t.Fatal("alpha still protected after removal")
	}
	if err := g.RemoveProtected("alpha"); !errors.Is(err, impl.ErrProtectedNotFound) {
		t.Fatalf("second RemoveProtected error = %v, want ErrProtectedNotFound", err)
	}
}

func TestProtectedTermSkipsCandidateGeneration(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "color", 1000)
	if err := g.RegisterProtected("colr"); err != nil {
		t.Fatalf("RegisterProtected failed: %v", err)
	}

	result := submitTerm(t, g, "colr")
	if !result.Protected {
		t.Fatal("protected query marked not protected")
	}
	if result.State != impl.QueryStateProtected {
		t.Fatalf("protected query state = %q, want %q", result.State, impl.QueryStateProtected)
	}
	if len(result.Candidates) != 0 {
		t.Fatalf("protected query candidates = %+v, want none", result.Candidates)
	}
	if result.Corrected != "" || result.AutoReplaced {
		t.Fatalf("protected query corrected = %q auto = %v, want no replacement", result.Corrected, result.AutoReplaced)
	}
}

func TestHighConfidenceCandidateAutoReplaces(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "color", 1000)

	result := submitTerm(t, g, "colr")
	if len(result.Candidates) != 1 {
		t.Fatalf("candidate count = %d, want 1", len(result.Candidates))
	}
	candidate := result.Candidates[0]
	if candidate.Term != "color" || candidate.Level != impl.LevelHigh || candidate.EditDistance != 1 {
		t.Fatalf("candidate = %+v, want high-confidence color at distance 1", candidate)
	}
	if !candidate.AutoReplace || candidate.Rank != 1 {
		t.Fatalf("candidate replacement = %v rank = %d, want auto rank 1", candidate.AutoReplace, candidate.Rank)
	}
	if result.State != impl.QueryStateCorrected || result.Corrected != "color" || !result.AutoReplaced {
		t.Fatalf("query result = %+v, want auto correction to color", result)
	}
}

func TestMediumConfidenceCandidateOnlySuggests(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "colour", 1000)

	result := submitTerm(t, g, "colr")
	if len(result.Candidates) != 1 {
		t.Fatalf("candidate count = %d, want 1", len(result.Candidates))
	}
	candidate := result.Candidates[0]
	if candidate.Level != impl.LevelMedium || candidate.EditDistance != 2 {
		t.Fatalf("candidate = %+v, want medium confidence at distance 2", candidate)
	}
	if candidate.AutoReplace {
		t.Fatalf("medium candidate auto replace = true, want false")
	}
	if result.State != impl.QueryStateSuggested || result.Corrected != "" || result.AutoReplaced {
		t.Fatalf("query result = %+v, want suggestion without replacement", result)
	}
}

func TestLowConfidenceCandidateOnlyRecorded(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 1})
	addWord(t, g, "zebra", 1000)
	addWord(t, g, "cat", 5)

	result := submitTerm(t, g, "cot")
	if len(result.Candidates) != 1 {
		t.Fatalf("candidate count = %d, want 1", len(result.Candidates))
	}
	candidate := result.Candidates[0]
	if candidate.Term != "cat" || candidate.Level != impl.LevelLow || candidate.EditDistance != 1 {
		t.Fatalf("candidate = %+v, want low-confidence cat at distance 1", candidate)
	}
	if candidate.AutoReplace || candidate.Rank != 1 {
		t.Fatalf("low candidate replacement = %v rank = %d", candidate.AutoReplace, candidate.Rank)
	}
	if result.State != impl.QueryStateSuggested || result.Corrected != "" {
		t.Fatalf("query result = %+v, want suggestion only", result)
	}
}

func TestCandidateLevelOrdering(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 2})
	addWord(t, g, "cat", 100)
	addWord(t, g, "cut", 90)
	addWord(t, g, "coy", 10)
	addWord(t, g, "cart", 5)

	result := submitTerm(t, g, "cot")
	wantTerms := []string{"cat", "cut", "cart", "coy"}
	wantLevels := []string{impl.LevelHigh, impl.LevelHigh, impl.LevelMedium, impl.LevelLow}
	if len(result.Candidates) != len(wantTerms) {
		t.Fatalf("candidate count = %d, want %d (%+v)", len(result.Candidates), len(wantTerms), result.Candidates)
	}
	for i, candidate := range result.Candidates {
		if candidate.Term != wantTerms[i] {
			t.Fatalf("candidate %d term = %q, want %q", i, candidate.Term, wantTerms[i])
		}
		if candidate.Level != wantLevels[i] {
			t.Fatalf("candidate %q level = %q, want %q", candidate.Term, candidate.Level, wantLevels[i])
		}
		if candidate.Rank != i+1 {
			t.Fatalf("candidate %q rank = %d, want %d", candidate.Term, candidate.Rank, i+1)
		}
		if candidate.AutoReplace != (i == 0) {
			t.Fatalf("candidate %q auto replace = %v, want %v", candidate.Term, candidate.AutoReplace, i == 0)
		}
	}
}

func TestCandidateLimitCapsList(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 3, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "aaab", 40)
	addWord(t, g, "aaac", 30)
	addWord(t, g, "aaad", 20)
	addWord(t, g, "aaae", 10)

	result := submitTerm(t, g, "aaaa")
	if len(result.Candidates) != 3 {
		t.Fatalf("candidate count = %d, want 3", len(result.Candidates))
	}
	want := []string{"aaab", "aaac", "aaad"}
	for i, candidate := range result.Candidates {
		if candidate.Term != want[i] {
			t.Fatalf("candidate %d term = %q, want %q", i, candidate.Term, want[i])
		}
	}
	for _, candidate := range result.Candidates {
		if candidate.Term == "aaae" {
			t.Fatalf("candidate outside limit was returned: %+v", candidate)
		}
	}
}

func TestChooseCorrectionAdoptsCandidate(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "color", 1000)
	submitTerm(t, g, "colr")

	result, err := g.ChooseCorrection("colr", "color")
	if err != nil {
		t.Fatalf("ChooseCorrection failed: %v", err)
	}
	if result.State != impl.QueryStateCorrected || result.Corrected != "color" {
		t.Fatalf("chosen result = %+v, want corrected to color", result)
	}
	if result.AutoReplaced {
		t.Fatalf("explicit choice marked auto replaced")
	}
	summary, ok := g.FeedbackStats("colr")
	if !ok {
		t.Fatal("FeedbackStats(colr) missing after adoption")
	}
	if summary.Adopted != 1 || summary.Rejected != 0 {
		t.Fatalf("summary after adoption = %+v, want adopted 1", summary)
	}
	if _, err := g.ChooseCorrection("colr", "colour"); !errors.Is(err, impl.ErrCandidateNotFound) {
		t.Fatalf("ChooseCorrection(unknown candidate) error = %v, want ErrCandidateNotFound", err)
	}
}

func TestKeepOriginalRejectsTopCandidate(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "color", 1000)
	submitTerm(t, g, "colr")

	result, err := g.KeepOriginal("colr")
	if err != nil {
		t.Fatalf("KeepOriginal failed: %v", err)
	}
	if result.State != impl.QueryStateKept || result.Corrected != "" || result.AutoReplaced {
		t.Fatalf("kept result = %+v, want kept original", result)
	}
	summary, ok := g.FeedbackStats("colr")
	if !ok {
		t.Fatal("FeedbackStats(colr) missing after rejection")
	}
	if summary.Rejected != 1 || summary.Adopted != 0 {
		t.Fatalf("summary after rejection = %+v, want rejected 1", summary)
	}
	candidates, err := g.Candidates("colr")
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(candidates) != 1 || candidates[0].Rejected != 1 {
		t.Fatalf("candidate rejection count = %+v, want 1", candidates)
	}
}

func TestRejectThresholdShiftsCandidateRank(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "cat", 100)
	addWord(t, g, "cut", 90)
	submitTerm(t, g, "cot")

	for i := 0; i < 3; i++ {
		if _, err := g.RecordFeedback("cot", "cat", false); err != nil {
			t.Fatalf("RecordFeedback %d failed: %v", i, err)
		}
	}
	summary, ok := g.FeedbackStats("cot")
	if !ok || summary.Rejected != 3 {
		t.Fatalf("summary = %+v, %v; want rejected 3", summary, ok)
	}
	candidates, err := g.Candidates("cot")
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("candidate count = %d, want 2", len(candidates))
	}
	if candidates[0].Term != "cut" || candidates[0].Rank != 1 {
		t.Fatalf("first candidate = %+v, want cut at rank 1", candidates[0])
	}
	if candidates[1].Term != "cat" || candidates[1].Rank != 2 || candidates[1].RankShift != 1 {
		t.Fatalf("second candidate = %+v, want cat shifted to rank 2", candidates[1])
	}
	if candidates[1].Level != impl.LevelHigh {
		t.Fatalf("shifted candidate level = %q, want confidence level unchanged", candidates[1].Level)
	}
	chosen, err := g.ChooseCorrection("cot", "cat")
	if err != nil {
		t.Fatalf("ChooseCorrection after shift failed: %v", err)
	}
	if chosen.Corrected != "cat" || chosen.State != impl.QueryStateCorrected {
		t.Fatalf("chosen result after shift = %+v", chosen)
	}
}

func TestFeedbackWindowExcludesOldEvents(t *testing.T) {
	g := newGovernor(impl.SpellConfig{
		MaxCandidates:     8,
		MaxProtectedWords: 10,
		HighFrequencyTop:  100,
		FeedbackWindow:    30 * 24 * time.Hour,
		RejectThreshold:   3,
	})
	addWord(t, g, "cat", 100)
	addWord(t, g, "cut", 90)
	submitTerm(t, g, "cot")

	for i := 0; i < 2; i++ {
		if _, err := g.RecordFeedback("cot", "cat", false); err != nil {
			t.Fatalf("early RecordFeedback failed: %v", err)
		}
	}
	g.SetNow(spellNow.Add(31 * 24 * time.Hour))
	if _, err := g.RecordFeedback("cot", "cat", false); err != nil {
		t.Fatalf("late RecordFeedback failed: %v", err)
	}
	summary, ok := g.FeedbackStats("cot")
	if !ok {
		t.Fatal("FeedbackStats(cot) missing")
	}
	if summary.Rejected != 1 {
		t.Fatalf("in-window rejected = %d, want 1", summary.Rejected)
	}
	candidates, err := g.Candidates("cot")
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	for _, candidate := range candidates {
		if candidate.Term == "cat" {
			if candidate.Rejected != 1 || candidate.RankShift != 0 {
				t.Fatalf("cat feedback = rejected %d shift %d, want 1 and 0", candidate.Rejected, candidate.RankShift)
			}
		}
	}
	if _, err := g.RecordFeedback("cot", "cat", false); err != nil {
		t.Fatalf("second late RecordFeedback failed: %v", err)
	}
	if _, err := g.RecordFeedback("cot", "cat", false); err != nil {
		t.Fatalf("third late RecordFeedback failed: %v", err)
	}
	shifted, err := g.Candidates("cot")
	if err != nil {
		t.Fatalf("Candidates after shift failed: %v", err)
	}
	if len(shifted) != 2 || shifted[0].Term != "cut" || shifted[1].RankShift != 1 {
		t.Fatalf("candidates after three in-window rejections = %+v, want cut first and cat shifted", shifted)
	}
}

func TestFeedbackAndSelectionValidation(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "cat", 100)
	submitTerm(t, g, "cot")

	if _, err := g.RecordFeedback("cot", "dog", false); !errors.Is(err, impl.ErrCandidateNotFound) {
		t.Fatalf("RecordFeedback(unknown candidate) error = %v, want ErrCandidateNotFound", err)
	}
	if _, err := g.KeepOriginal("missing"); !errors.Is(err, impl.ErrNoCandidates) {
		t.Fatalf("KeepOriginal(missing) error = %v, want ErrNoCandidates", err)
	}
	if _, err := g.ChooseCorrection("missing", "cat"); !errors.Is(err, impl.ErrNoCandidates) {
		t.Fatalf("ChooseCorrection(missing) error = %v, want ErrNoCandidates", err)
	}
	if _, err := g.Candidates("missing"); !errors.Is(err, impl.ErrNoCandidates) {
		t.Fatalf("Candidates(missing) error = %v, want ErrNoCandidates", err)
	}
	if err := g.AddDictionaryWord("  ", 5); !errors.Is(err, impl.ErrInvalidTerm) {
		t.Fatalf("blank dictionary term error = %v, want ErrInvalidTerm", err)
	}
	if err := g.AddDictionaryWord("x", 0); !errors.Is(err, impl.ErrInvalidFrequency) {
		t.Fatalf("zero frequency error = %v, want ErrInvalidFrequency", err)
	}
	if _, err := g.SubmitQuery("  "); !errors.Is(err, impl.ErrInvalidTerm) {
		t.Fatalf("blank query error = %v, want ErrInvalidTerm", err)
	}
}

func TestNoCandidateQueryState(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "zebra", 1000)

	result := submitTerm(t, g, "qqqq")
	if result.State != impl.QueryStateNoCandidate {
		t.Fatalf("state = %q, want %q", result.State, impl.QueryStateNoCandidate)
	}
	if result.Protected || len(result.Candidates) != 0 || result.Corrected != "" {
		t.Fatalf("result = %+v, want no candidates and no correction", result)
	}
	candidates, err := g.Candidates("qqqq")
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("candidates = %+v, want empty", candidates)
	}
	if _, err := g.KeepOriginal("qqqq"); !errors.Is(err, impl.ErrNoCandidates) {
		t.Fatalf("KeepOriginal(no candidate) error = %v, want ErrNoCandidates", err)
	}
	if _, ok := g.FeedbackStats("qqqq"); ok {
		t.Fatal("FeedbackStats reported feedback for a term without any")
	}
}

func TestQueryStateTracksLatestResult(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "color", 1000)
	submitTerm(t, g, "colr")

	state, ok := g.QueryState("colr")
	if !ok {
		t.Fatal("QueryState(colr) missing after submission")
	}
	if state.State != impl.QueryStateCorrected || state.Corrected != "color" || !state.AutoReplaced {
		t.Fatalf("query state = %+v, want auto corrected color", state)
	}
	if _, err := g.ChooseCorrection("colr", "color"); err != nil {
		t.Fatalf("ChooseCorrection failed: %v", err)
	}
	state, ok = g.QueryState("colr")
	if !ok || state.State != impl.QueryStateCorrected || state.AutoReplaced {
		t.Fatalf("query state after explicit choice = %+v, %v", state, ok)
	}
	summary, ok := g.FeedbackStats("colr")
	if !ok || summary.Adopted != 1 || !summary.LastFeedbackAt.Equal(spellNow) {
		t.Fatalf("summary = %+v, %v; want one adoption at %v", summary, ok, spellNow)
	}
	if _, ok := g.QueryState("missing"); ok {
		t.Fatal("QueryState reported a missing term")
	}
}

func TestConcurrentRejectionsRankOnlyOnce(t *testing.T) {
	g := newGovernor(impl.SpellConfig{MaxCandidates: 8, MaxProtectedWords: 10, HighFrequencyTop: 100})
	addWord(t, g, "cat", 100)
	addWord(t, g, "cut", 90)
	submitTerm(t, g, "cot")

	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, errs[index] = g.RecordFeedback("cot", "cat", false)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent RecordFeedback %d failed: %v", i, err)
		}
	}
	summary, ok := g.FeedbackStats("cot")
	if !ok || summary.Rejected != 3 {
		t.Fatalf("summary = %+v, %v; want rejected 3", summary, ok)
	}
	candidates, err := g.Candidates("cot")
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(candidates) != 2 || candidates[0].Term != "cut" || candidates[1].RankShift != 1 {
		t.Fatalf("candidates = %+v, want exactly one rank shift", candidates)
	}
}
