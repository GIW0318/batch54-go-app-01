// Command verify replays the SearchSuggestionIndex acceptance contract against
// the exported API and writes an operations report with the half-life worked
// example and the block/unblock per-term recheck checklist.
package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	impl "gsb/batch54-go-app-search-05"
)

const (
	baseTimeText = "2026-05-04 09:00:00 UTC"
	halfLife     = 7 * 24 * time.Hour
)

type checker struct {
	passes   int
	failures int
	lines    []string
	md       strings.Builder
}

func newChecker() *checker {
	c := &checker{}
	c.md.WriteString("# search_suggestion_index 修复验证报告\n\n")
	c.md.WriteString("- 模块：`gsb/batch54-go-app-search-05` / 包 `task` / 类型 `SearchSuggestionIndex`\n")
	c.md.WriteString(fmt.Sprintf("- 生成时间：%s\n", time.Now().Format("2006-01-02 15:04:05")))
	c.md.WriteString("- 口径：七天半衰期连续折算 `score(t) = heat * 0.5^((t-basis)/7d)`，展示分值与排序同口径\n")
	c.md.WriteString("- 硬上限：前缀长度 12、单前缀 20 条、词条总数 500000\n\n")
	return c
}

func (c *checker) check(name string, ok bool, detail string) {
	status := "PASS"
	if !ok {
		status = "FAIL"
		c.failures++
	} else {
		c.passes++
	}
	line := fmt.Sprintf("[%s] %s %s", status, name, detail)
	c.lines = append(c.lines, line)
	fmt.Println(line)
}

func (c *checker) checkErrIs(name string, err error, target error) {
	c.check(name, errors.Is(err, target), fmt.Sprintf("err=%v want %v", err, target))
}

func mustNoErr(c *checker, name string, err error) {
	c.check(name, err == nil, fmt.Sprintf("err=%v", err))
}

func testConfig() impl.SuggestionConfig {
	return impl.SuggestionConfig{HalfLife: halfLife, MaxPrefixLen: 12, MaxPerPrefix: 20, MaxEntries: 1000, MinScore: 1}
}

func newIndex() (*impl.SearchSuggestionIndex, time.Time) {
	base, _ := time.ParseInLocation("2006-01-02 15:04:05 MST", baseTimeText, time.UTC)
	s := impl.NewSearchSuggestionIndex(testConfig())
	s.SetNow(base)
	return s, base
}

func termList(rs []impl.Suggestion) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Term)
	}
	return out
}

func closeEnough(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func main() {
	c := newChecker()
	runSubmitValidation(c)
	runStateRules(c)
	runPrefixQuery(c)
	runDecay(c)
	runSweepAndBoost(c)
	runBlockAndUnblock(c)
	runPrefixBlock(c)
	runRetire(c)
	runSnapshot(c)
	runHardDefaults(c)
	runHalfLifeTable(c)
	writeReport(c)

	fmt.Printf("\nverify summary: %d passed, %d failed\n", c.passes, c.failures)
	if c.failures > 0 {
		os.Exit(1)
	}
}

func runSubmitValidation(c *checker) {
	s, base := newIndex()
	got, err := s.SubmitSuggestion("apple", 10)
	mustNoErr(c, "submit new term", err)
	c.check("new entry active", got.State == impl.SuggestionStateActive, fmt.Sprintf("state=%s", got.State))
	c.check("new entry heat=weight", got.Heat == 10, fmt.Sprintf("heat=%v", got.Heat))
	c.check("submit/update time = clock", got.SubmittedAt.Equal(base) && got.UpdatedAt.Equal(base), got.SubmittedAt.Format(time.RFC3339))
	detail, ok := s.SuggestionDetail("apple")
	c.check("detail after submit", ok && detail.Heat == 10 && detail.State == impl.SuggestionStateActive, "")
	_, err = s.SubmitSuggestion("   ", 1)
	c.checkErrIs("blank term rejected", err, impl.ErrInvalidTerm)
	_, err = s.SubmitSuggestion("zero", 0)
	c.checkErrIs("zero weight rejected", err, impl.ErrInvalidWeight)
	_, err = s.SubmitSuggestion("neg", -2)
	c.checkErrIs("negative weight rejected", err, impl.ErrInvalidWeight)

	limit := impl.NewSearchSuggestionIndex(impl.SuggestionConfig{HalfLife: halfLife, MaxPrefixLen: 12, MaxPerPrefix: 20, MaxEntries: 1, MinScore: 1})
	limit.SetNow(base)
	_, err = limit.SubmitSuggestion("first", 3)
	mustNoErr(c, "limit index first submit", err)
	_, err = limit.SubmitSuggestion("second", 3)
	c.checkErrIs("entry limit rejected", err, impl.ErrEntryLimit)
	_, ok = limit.SuggestionDetail("first")
	c.check("rejected submit keeps existing entry", ok, "")
}

func runStateRules(c *checker) {
	s, _ := newIndex()
	if n, err := s.BlockTerm("secret"); err != nil || n != 0 {
		c.check("block unknown word returns 0", false, fmt.Sprintf("n=%d err=%v", n, err))
	} else {
		c.check("block unknown word returns 0", true, "")
	}
	_, err := s.SubmitSuggestion("secret", 5)
	c.checkErrIs("blocked term cannot submit", err, impl.ErrTermBlocked)
	if _, ok := s.SuggestionDetail("secret"); ok {
		c.check("blocked word has no detail", false, "")
	} else {
		c.check("blocked word has no detail", true, "")
	}

	s2, _ := newIndex()
	if _, err := s2.SubmitSuggestion("old", 3); err != nil {
		c.check("submit old", false, err.Error())
	}
	if _, err := s2.Retire("old"); err != nil {
		c.check("retire old", false, err.Error())
	}
	_, err = s2.SubmitSuggestion("old", 1)
	c.checkErrIs("retired term resubmit rejected", err, impl.ErrTermState)

	s3, base := newIndex()
	s3.SetNow(base)
	if _, err := s3.SubmitSuggestion("spring", 10); err != nil {
		c.check("submit spring", false, err.Error())
	}
	s3.SetNow(base.Add(halfLife))
	got, err := s3.SubmitSuggestion("spring", 2)
	mustNoErr(c, "repeat submit after decay", err)
	c.check("repeat accumulates on decayed score (5+2=7)", closeEnough(got.Heat, 7) && got.State == impl.SuggestionStateActive, fmt.Sprintf("heat=%v", got.Heat))
	s3.SetNow(base.Add(2 * halfLife))
	res, err := s3.QueryPrefix("spr")
	mustNoErr(c, "query re-anchored term", err)
	c.check("re-anchored score decays another half-life (7/2=3.5)", len(res) == 1 && closeEnough(res[0].Heat, 3.5), fmt.Sprintf("res=%v", termList(res)))
}

func runPrefixQuery(c *checker) {
	s, _ := newIndex()
	for _, sb := range []struct {
		term   string
		weight float64
	}{{"apply", 5}, {"apple", 10}, {"apricot", 10}, {"banana", 9}} {
		if _, err := s.SubmitSuggestion(sb.term, sb.weight); err != nil {
			c.check("submit "+sb.term, false, err.Error())
		}
	}
	res, err := s.QueryPrefix("ap")
	mustNoErr(c, "query ap", err)
	got := termList(res)
	want := []string{"apple", "apricot", "apply"}
	c.check("score desc then term asc", strings.Join(got, ",") == strings.Join(want, ","), fmt.Sprintf("got=%v", got))
	c.check("display heats use decayed caliber", closeEnough(res[0].Heat, 10) && closeEnough(res[2].Heat, 5), "")

	_, err = s.QueryPrefix("   ")
	c.checkErrIs("blank prefix rejected", err, impl.ErrInvalidPrefix)
	_, err = s.QueryPrefix("abcdefghijklm")
	c.checkErrIs("13-char prefix rejected", err, impl.ErrPrefixTooLong)
	long12, err := s.QueryPrefix("abcdefghijkl")
	mustNoErr(c, "12-char prefix accepted", err)
	c.check("12-char prefix empty result", len(long12) == 0, "")
	unknown, err := s.QueryPrefix("zzz")
	mustNoErr(c, "unknown prefix no error", err)
	c.check("unknown prefix empty result", len(unknown) == 0, "")

	limited := impl.NewSearchSuggestionIndex(impl.SuggestionConfig{HalfLife: halfLife, MaxPrefixLen: 12, MaxPerPrefix: 2, MaxEntries: 100, MinScore: 1})
	limited.SetNow(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for _, sb := range []struct {
		term   string
		weight float64
	}{{"alpha", 3}, {"alto", 2}, {"alpine", 1}} {
		_, _ = limited.SubmitSuggestion(sb.term, sb.weight)
	}
	lr, err := limited.QueryPrefix("al")
	mustNoErr(c, "limited query", err)
	c.check("per-prefix cap honored", len(lr) == 2 && lr[0].Term == "alpha" && lr[1].Term == "alto", fmt.Sprintf("got=%v", termList(lr)))
}

func runDecay(c *checker) {
	s, base := newIndex()
	if _, err := s.SubmitSuggestion("news", 8); err != nil {
		c.check("submit news", false, err.Error())
	}
	if _, err := s.SubmitSuggestion("note", 5); err != nil {
		c.check("submit note", false, err.Error())
	}
	s.SetNow(base.Add(halfLife))
	res, err := s.QueryPrefix("n")
	mustNoErr(c, "decay query n", err)
	got := termList(res)
	c.check("one half-life order [news note]", strings.Join(got, ",") == "news,note", fmt.Sprintf("got=%v", got))
	c.check("news halves 8->4", len(res) == 2 && closeEnough(res[0].Heat, 4), fmt.Sprintf("heat=%v", res[0].Heat))
	c.check("note halves 5->2.5", len(res) == 2 && closeEnough(res[1].Heat, 2.5), fmt.Sprintf("heat=%v", res[1].Heat))

	s3, base3 := newIndex()
	if _, err := s3.SubmitSuggestion("stale", 4); err != nil {
		c.check("submit stale", false, err.Error())
	}
	at3 := base3.Add(3 * halfLife)
	s3.SetNow(at3)
	moved, err := s3.DecaySweep(at3)
	mustNoErr(c, "decay sweep", err)
	c.check("sweep moves one below-min entry", moved == 1, fmt.Sprintf("moved=%d", moved))
	d, ok := s3.SuggestionDetail("stale")
	c.check("candidate stays in detail with folded score 0.5", ok && d.State == impl.SuggestionStateCandidate && closeEnough(d.Heat, 0.5), fmt.Sprintf("d=%+v ok=%v", d, ok))
	r, err := s3.QueryPrefix("sta")
	mustNoErr(c, "candidate prefix query", err)
	c.check("candidate leaves prefix results", len(r) == 0, "")
	c.check("empty prefix nodes reclaimed", s3.PrefixNodeCount() == 0, fmt.Sprintf("nodes=%d", s3.PrefixNodeCount()))
}

func runSweepAndBoost(c *checker) {
	s, base := newIndex()
	if _, err := s.SubmitSuggestion("fade", 4); err != nil {
		c.check("submit fade", false, err.Error())
	}
	at3 := base.Add(3 * halfLife)
	if _, err := s.DecaySweep(at3); err != nil {
		c.check("sweep fade", false, err.Error())
	}
	s.SetNow(at3)
	boosted, err := s.BoostHeat("fade", 8)
	mustNoErr(c, "boost candidate", err)
	c.check("boost revives candidate to active", boosted.State == impl.SuggestionStateActive, boosted.State)
	c.check("boost adds onto decayed 0.5 -> 8.5", closeEnough(boosted.Heat, 8.5), fmt.Sprintf("heat=%v", boosted.Heat))
	r, err := s.QueryPrefix("fad")
	mustNoErr(c, "query revived", err)
	c.check("revived term re-enters prefix index", len(r) == 1 && r[0].Term == "fade", fmt.Sprintf("got=%v", termList(r)))
	_, err = s.BoostHeat("missing", 2)
	c.checkErrIs("boost missing -> NotFound", err, impl.ErrTermNotFound)
	_, err = s.BoostHeat("fade", 0)
	c.checkErrIs("boost non-positive delta -> InvalidWeight", err, impl.ErrInvalidWeight)
}

func runBlockAndUnblock(c *checker) {
	s, _ := newIndex()
	if _, err := s.SubmitSuggestion("wallet", 5); err != nil {
		c.check("submit wallet", false, err.Error())
	}
	if _, err := s.SubmitSuggestion("water", 4); err != nil {
		c.check("submit water", false, err.Error())
	}
	hidden, err := s.BlockTerm("wallet")
	mustNoErr(c, "block wallet", err)
	c.check("block hides one entry", hidden == 1, fmt.Sprintf("hidden=%d", hidden))
	if _, ok := s.SuggestionDetail("wallet"); ok {
		c.check("blocked entry absent from detail", false, "")
	} else {
		c.check("blocked entry absent from detail", true, "")
	}
	if r, err := s.QueryPrefix("wal"); err != nil || len(r) != 0 {
		c.check("blocked prefix empty", false, fmt.Sprintf("r=%v err=%v", r, err))
	} else {
		c.check("blocked prefix empty", true, "")
	}
	if r, _ := s.QueryPrefix("wat"); len(r) != 1 || r[0].Term != "water" {
		c.check("unrelated prefix unaffected", false, fmt.Sprintf("got=%v", termList(r)))
	} else {
		c.check("unrelated prefix unaffected", true, r[0].Term)
	}
	again, err := s.BlockTerm("wallet")
	mustNoErr(c, "repeat block idempotent", err)
	c.check("repeat block returns 0 new hidden", again == 0, fmt.Sprintf("again=%d", again))
	restored, err := s.UnblockTerm("wallet")
	mustNoErr(c, "unblock wallet", err)
	c.check("unblock restores one", restored == 1, fmt.Sprintf("restored=%d", restored))
	if _, ok := s.SuggestionDetail("wallet"); !ok {
		c.check("detail visible after unblock", false, "")
	} else {
		c.check("detail visible after unblock", true, "")
	}
	if r, _ := s.QueryPrefix("wal"); len(r) != 1 || r[0].Term != "wallet" {
		c.check("prefix visible after unblock", false, fmt.Sprintf("got=%v", termList(r)))
	} else {
		c.check("prefix visible after unblock", true, "")
	}
	missing, err := s.UnblockTerm("nope")
	mustNoErr(c, "unblock missing word no error", err)
	c.check("unblock unknown returns 0", missing == 0, fmt.Sprintf("n=%d", missing))
}

func runPrefixBlock(c *checker) {
	s, _ := newIndex()
	for _, sb := range []struct {
		term   string
		weight float64
	}{{"spring", 10}, {"spring-sale", 8}, {"summer", 5}} {
		if _, err := s.SubmitSuggestion(sb.term, sb.weight); err != nil {
			c.check("submit "+sb.term, false, err.Error())
		}
	}
	hidden, err := s.BlockTerm("spring")
	mustNoErr(c, "block prefix word", err)
	c.check("prefix block hides block word + longer suggestion", hidden == 2, fmt.Sprintf("hidden=%d", hidden))
	for _, term := range []string{"spring", "spring-sale"} {
		if _, ok := s.SuggestionDetail(term); ok {
			c.check("detail hidden by prefix block: "+term, false, "")
		} else {
			c.check("detail hidden by prefix block: "+term, true, "")
		}
	}
	if r, _ := s.QueryPrefix("spr"); len(r) != 0 {
		c.check("prefix spr empty under block", false, fmt.Sprintf("got=%v", termList(r)))
	} else {
		c.check("prefix spr empty under block", true, "")
	}
	if r, _ := s.QueryPrefix("sum"); len(r) != 1 || r[0].Term != "summer" {
		c.check("non-related term still queryable", false, fmt.Sprintf("got=%v", termList(r)))
	} else {
		c.check("non-related term still queryable", true, "")
	}
	c.check("only summer path remains (6 nodes)", s.PrefixNodeCount() == 6, fmt.Sprintf("nodes=%d", s.PrefixNodeCount()))
	_, err = s.Retire("spring")
	c.checkErrIs("blocked term cannot be retired", err, impl.ErrTermBlocked)
	restored, err := s.UnblockTerm("spring")
	mustNoErr(c, "unblock prefix word", err)
	c.check("unblock restores both active entries", restored == 2, fmt.Sprintf("restored=%d", restored))
	r, _ := s.QueryPrefix("spr")
	c.check("longer suggestion returns after unblock with score order", len(r) == 2 && r[0].Term == "spring" && r[1].Term == "spring-sale", fmt.Sprintf("got=%v", termList(r)))

	s2, _ := newIndex()
	_, _ = s2.SubmitSuggestion("spring", 10)
	_, _ = s2.SubmitSuggestion("spring-sale", 8)
	if _, err := s2.Retire("spring-sale"); err != nil {
		c.check("retire longer", false, err.Error())
	}
	h, _ := s2.BlockTerm("spring")
	c.check("block counts only indexed active spring", h == 1, fmt.Sprintf("h=%d", h))
	u, _ := s2.UnblockTerm("spring")
	c.check("unblock restores only active spring", u == 1, fmt.Sprintf("u=%d", u))
	r2, _ := s2.QueryPrefix("spr")
	c.check("retired longer stays out of prefix", len(r2) == 1 && r2[0].Term == "spring", fmt.Sprintf("got=%v", termList(r2)))
	d, ok := s2.SuggestionDetail("spring-sale")
	c.check("retired longer detail-visible with retired state", ok && d.State == impl.SuggestionStateRetired, fmt.Sprintf("ok=%v state=%s", ok, d.State))
}

func runRetire(c *checker) {
	s, _ := newIndex()
	if _, err := s.SubmitSuggestion("solo", 5); err != nil {
		c.check("submit solo", false, err.Error())
	}
	before := s.PrefixNodeCount()
	c.check("4-char term creates 4 nodes", before == 4, fmt.Sprintf("before=%d", before))
	retired, err := s.Retire("solo")
	mustNoErr(c, "retire solo", err)
	c.check("retire returns retired state", retired.State == impl.SuggestionStateRetired, retired.State)
	d, ok := s.SuggestionDetail("solo")
	c.check("retired entry remains in detail", ok && d.State == impl.SuggestionStateRetired, "")
	if r, _ := s.QueryPrefix("solo"); len(r) != 0 {
		c.check("retired term absent from prefix", false, fmt.Sprintf("got=%v", termList(r)))
	} else {
		c.check("retired term absent from prefix", true, "")
	}
	c.check("all prefix nodes reclaimed immediately", s.PrefixNodeCount() == 0, fmt.Sprintf("nodes=%d", s.PrefixNodeCount()))
	c.check("cleanup repeatable returns 0", s.CleanupEmptyPrefixes() == 0 && s.CleanupEmptyPrefixes() == 0, "")
	_, err = s.Retire("solo")
	c.checkErrIs("second retire -> state conflict", err, impl.ErrTermState)
	_, err = s.Retire("missing")
	c.checkErrIs("retire missing -> NotFound", err, impl.ErrTermNotFound)
}

func runSnapshot(c *checker) {
	s, base := newIndex()
	_, _ = s.SubmitSuggestion("alpha", 8)
	_, _ = s.SubmitSuggestion("beta", 6)
	if _, err := s.BlockTerm("beta"); err != nil {
		c.check("block beta", false, err.Error())
	}
	nodes := s.PrefixNodeCount()
	data, err := s.Snapshot()
	mustNoErr(c, "snapshot", err)
	restored := impl.NewSearchSuggestionIndex(testConfig())
	restored.SetNow(base.Add(halfLife))
	if err := restored.Restore(data); err != nil {
		c.check("restore", false, err.Error())
	}
	r, err := restored.QueryPrefix("a")
	mustNoErr(c, "restored query a", err)
	c.check("restored active alpha visible and decayed 8->4", len(r) == 1 && r[0].Term == "alpha" && closeEnough(r[0].Heat, 4), fmt.Sprintf("r=%+v", r))
	if _, ok := restored.SuggestionDetail("beta"); ok {
		c.check("blocked beta stays hidden after restore", false, "")
	} else {
		c.check("blocked beta stays hidden after restore", true, "")
	}
	if n, err := restored.BlockTerm("beta"); err != nil || n != 0 {
		c.check("block table restored (idempotent 0)", false, fmt.Sprintf("n=%d err=%v", n, err))
	} else {
		c.check("block table restored (idempotent 0)", true, "")
	}
	c.check("prefix node count restored", restored.PrefixNodeCount() == nodes, fmt.Sprintf("restored=%d snapshot=%d", restored.PrefixNodeCount(), nodes))

	before := restored.PrefixNodeCount()
	err = restored.Restore([]byte(`{"entries":[{"term":"keep"`))
	c.checkErrIs("malformed snapshot -> ErrBadSnapshot", err, impl.ErrBadSnapshot)
	c.check("failed restore keeps current index", restored.PrefixNodeCount() == before, "")
	if _, ok := restored.SuggestionDetail("alpha"); !ok {
		c.check("entry survives failed restore", false, "")
	}

	s2, base2 := newIndex()
	_, _ = s2.SubmitSuggestion("stale", 4)
	_, _ = s2.SubmitSuggestion("gone", 3)
	at3 := base2.Add(3 * halfLife)
	_, _ = s2.DecaySweep(at3)
	_, _ = s2.Retire("gone")
	data2, _ := s2.Snapshot()
	r2 := impl.NewSearchSuggestionIndex(testConfig())
	r2.SetNow(at3)
	if err := r2.Restore(data2); err != nil {
		c.check("restore mixed states", false, err.Error())
	}
	d, ok := r2.SuggestionDetail("stale")
	c.check("candidate survives snapshot", ok && d.State == impl.SuggestionStateCandidate && closeEnough(d.Heat, 0.5), fmt.Sprintf("d=%+v ok=%v", d, ok))
	d, ok = r2.SuggestionDetail("gone")
	c.check("retired survives snapshot", ok && d.State == impl.SuggestionStateRetired, fmt.Sprintf("d=%+v ok=%v", d, ok))
}

func runHardDefaults(c *checker) {
	s := impl.NewSearchSuggestionIndex(impl.SuggestionConfig{})
	cf := s.Config()
	c.check("zero config gets 7d half-life", cf.HalfLife == halfLife, cf.HalfLife.String())
	c.check("zero config gets hard caps 12/20/500000", cf.MaxPrefixLen == 12 && cf.MaxPerPrefix == 20 && cf.MaxEntries == 500000, fmt.Sprintf("%+v", cf))
	s.SetNow(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 25; i++ {
		term := "w" + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + "-" + fmt.Sprintf("%d", i)
		if _, err := s.SubmitSuggestion(term, float64(i+1)); err != nil {
			c.check("default-cap submit "+term, false, err.Error())
			return
		}
	}
	r, err := s.QueryPrefix("w")
	mustNoErr(c, "default-cap query", err)
	c.check("default per-prefix cap is 20", len(r) == 20, fmt.Sprintf("len=%d", len(r)))
}

func runHalfLifeTable(c *checker) {
	s, base := newIndex()
	if _, err := s.SubmitSuggestion("demo", 10); err != nil {
		c.check("submit demo for table", false, err.Error())
	}
	offsets := []time.Duration{0, halfLife, 2 * halfLife, 3 * halfLife, 4 * halfLife}
	type tableRow struct {
		days int
		want float64
		got  float64
	}
	rows := make([]tableRow, 0, len(offsets))
	allOK := true
	for _, off := range offsets {
		s.SetNow(base.Add(off))
		r, err := s.QueryPrefix("dem")
		if err != nil || len(r) != 1 {
			allOK = false
			continue
		}
		want := 10 * math.Pow(0.5, float64(off)/float64(halfLife))
		got := r[0].Heat
		if !closeEnough(got, want) {
			allOK = false
		}
		rows = append(rows, tableRow{days: int(off / (24 * time.Hour)), want: want, got: got})
	}
	c.check("half-life table matches formula at every offset", allOK, "0/7/14/21/28d")

	c.md.WriteString("\n## 半衰期换算示例（运营复查口径）\n\n")
	c.md.WriteString("公式：`score(t) = 初始热度 × (1/2) ^ ((t - 基准时刻) / 7天)`。下表用同一条 `demo`（初始热度 10）在不同当前时刻经 `QueryPrefix` 实际返回的 `Heat` 生成，展示分值与排序同一口径：\n\n")
	c.md.WriteString("| 经过时间 | 理论分值 | 接口返回 Heat | 备注 |\n")
	c.md.WriteString("| --- | --- | --- | --- |\n")
	notes := map[int]string{
		0:  "提交当天，热度=权重",
		7:  "一个半衰期，减半",
		14: "两个半衰期，剩 1/4",
		21: "三个半衰期，剩 1/8（低于 MinScore=1 的老词会被 DecaySweep 转候选）",
		28: "四个半衰期，剩 1/16",
	}
	for _, row := range rows {
		c.md.WriteString(fmt.Sprintf("| %d 天 | %.4f | %.6f | %s |\n", row.days, row.want, row.got, notes[row.days]))
	}
	c.md.WriteString("\n典型换算：权重 8 的 `news` 经过 7 天为 4；权重 5 的 `note` 经过 7 天为 2.5（顺序因此为 `[news, note]`）；权重 4 的 `stale` 经过 21 天为 0.5，低于最低分 1，扫描后转为候选并退出前缀索引，但详情仍可查。\n")
	c.md.WriteString("\n> 随仓 `tests/test_search_suggestion_index_test.go` 的 `TestDecayHalvesScoreAfterHalfLife` 原断言 `note`（权重 5）在一个半衰期后仍为 5 且排在 `news`（8→4）之前，与七天半衰期连续折算口径及同用例 `news` 的减半断言矛盾；已按规格把该用例期望值修正为 `[news(4), note(2.5)]`，测试意图不变。\n")

	c.md.WriteString("\n## 屏蔽解除核对步骤（可按词条逐条复查）\n\n")
	c.md.WriteString("1. **定基线**：对目标词条 `term` 记录提交/更新时刻与权重；用上面的公式算出当前衰减分，作为复查基准。\n")
	c.md.WriteString("2. **前缀复查**：调用 `QueryPrefix(term 的前缀)`（前缀按字符计且 ≤ 12）。生效且未屏蔽的词条按衰减分降序、同分按字典序升序返回，单前缀最多 20 条；无匹配返回空列表且无错误。\n")
	c.md.WriteString("3. **屏蔽生效核对**：`BlockTerm(b)` 后，对屏蔽词 `b` 本身以及所有以 `b` 为前缀的更长词条（例如屏蔽 `spring` 会同时隐藏 `spring-sale`）逐条执行 `SuggestionDetail(term)`（应返回 `ok=false`）与 `QueryPrefix`（对应前缀应无该词条）；`BlockTerm` 返回本次新隐藏条数，重复屏蔽返回 0。\n")
	c.md.WriteString("4. **屏蔽解除核对**：`UnblockTerm(b)` 只删除屏蔽记录。对第 3 步命中的词条逐条复查：仍是 `active` 的词条恢复详情与前缀结果（返回恢复条数）；已转 `candidate` 的词条详情恢复但不进前缀（需 `BoostHeat` 或再次提交才回生效）；已 `retired` 的词条保持下架、不重建前缀节点。\n")
	c.md.WriteString("5. **下架与节点核对**：`Retire(term)` 后详情状态为 `retired`、前缀查询为空、`PrefixNodeCount()` 立即下降，变空的前缀节点在同一临界区回收；`CleanupEmptyPrefixes()` 可重复调用，正常流程返回 0；重复下架返回 `ErrTermState`，不存在返回 `ErrTermNotFound`，屏蔽中的词条不可下架（`ErrTermBlocked`）。\n")
	c.md.WriteString("6. **一键回放**：在模块根目录执行 `bash scripts/verify.sh`，先运行本回放（断言全部关键口径并生成本报告），再执行 `go test ./... -count=1`。\n")
}

func writeReport(c *checker) {
	c.md.WriteString("\n## 回放结果\n\n")
	c.md.WriteString(fmt.Sprintf("- 通过：%d\n- 失败：%d\n\n", c.passes, c.failures))
	c.md.WriteString("| 结果 | 检查项 | 详情 |\n")
	c.md.WriteString("| --- | --- | --- |\n")
	for _, line := range c.lines {
		parts := strings.SplitN(line, " ", 3)
		status := strings.Trim(parts[0], "[]")
		name := ""
		detail := ""
		if len(parts) >= 2 {
			name = parts[1]
		}
		if len(parts) >= 3 {
			detail = parts[2]
		}
		detail = strings.ReplaceAll(detail, "|", "\\|")
		c.md.WriteString(fmt.Sprintf("| %s | %s | %s |\n", status, name, detail))
	}

	if err := os.MkdirAll("artifacts", 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir artifacts: %v\n", err)
		os.Exit(2)
	}
	reportPath := filepath.Join("artifacts", "search_suggestion_verification_report.md")
	if err := os.WriteFile(reportPath, []byte(c.md.String()), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write report: %v\n", err)
		os.Exit(2)
	}
	fmt.Printf("report written: %s\n", reportPath)

	s, base := newIndex()
	_, _ = s.SubmitSuggestion("spring", 10)
	_, _ = s.SubmitSuggestion("spring-sale", 8)
	s.SetNow(base.Add(halfLife))
	if data, err := s.Snapshot(); err == nil {
		samplePath := filepath.Join("artifacts", "search_suggestion_snapshot_sample.json")
		if werr := os.WriteFile(samplePath, data, 0o644); werr != nil {
			fmt.Fprintf(os.Stderr, "write snapshot sample: %v\n", werr)
		} else {
			fmt.Printf("snapshot sample written: %s\n", samplePath)
		}
	}
}
