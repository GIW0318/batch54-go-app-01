package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	impl "gsb/batch54-go-app-search-01"
)

const hardConfig = `FacetConfig{MaxFacets: 32, MaxValuesPerFacet: 500, RetainedVersions: 5}`

type checker struct {
	failures int
	passes   int
	md       strings.Builder
	log      strings.Builder
}

func newChecker() *checker {
	c := &checker{}
	c.md.WriteString("# search_facet_planner 修复验证报告\n\n")
	c.md.WriteString(fmt.Sprintf("- 生成时间：%s\n", time.Now().Format("2006-01-02 15:04:05")))
	c.md.WriteString("- 模块：`gsb/batch54-go-app-search-01` / 包 `task` / 类型 `SearchFacetPlanner`\n")
	c.md.WriteString("- 生产硬上限：分面 32、每面取值 500、保留计数版本 5（本报告全程使用 " + hardConfig + "）\n\n")
	return c
}

func (c *checker) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	fmt.Println(line)
	c.log.WriteString(line + "\n")
}

func (c *checker) check(name string, ok bool, detail string) {
	if ok {
		c.passes++
		c.logf("  [PASS] %s %s", name, detail)
	} else {
		c.failures++
		c.logf("  [FAIL] %s %s", name, detail)
	}
}

func (c *checker) checkErrIs(name string, err error, target error) {
	c.check(name, errors.Is(err, target), fmt.Sprintf("err=%v want %v", err, target))
}

func (c *checker) h2(title string) {
	c.md.WriteString("\n## " + title + "\n\n")
}

func (c *checker) mdLine(line string) { c.md.WriteString(line + "\n") }
func (c *checker) mdPara(line string) { c.md.WriteString(line + "\n\n") }

func must(err error, context string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %s: %v\n", context, err)
		os.Exit(2)
	}
}

func rangeIDs(pattern string, lo, hi int) []string {
	ids := make([]string, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		ids = append(ids, fmt.Sprintf(pattern, i))
	}
	return ids
}

func countAt(counts impl.FacetCounts, facet, value string) (int, bool) {
	for _, e := range counts.Entries {
		if e.Facet == facet && e.Value == value {
			return e.Count, true
		}
	}
	return 0, false
}

func entryOrder(counts impl.FacetCounts) []string {
	out := make([]string, 0, len(counts.Entries))
	for _, e := range counts.Entries {
		out = append(out, e.Facet+"/"+e.Value)
	}
	return out
}

// buildScaleCatalog mirrors the operations story at the hard-limit scale:
// brand 甲 carries 320 items (the reported 320 baseline), 乙 260 with an
// 80-item overlap on 甲 plus 180 unique items, 丙 120, and one zero-membership
// value 空值. Every product P0001..P0500 carries at least one brand value.
func buildScaleCatalog() *impl.SearchFacetPlanner {
	p := impl.NewSearchFacetPlanner(impl.FacetConfig{MaxFacets: 32, MaxValuesPerFacet: 500, RetainedVersions: 5})
	_, err := p.RegisterFacet(impl.FacetSpec{Name: "brand", Values: []impl.FacetValue{
		{Value: "甲", ItemIDs: rangeIDs("P%04d", 1, 320)},
		{Value: "乙", ItemIDs: append(rangeIDs("P%04d", 1, 80), rangeIDs("P%04d", 321, 500)...)},
		{Value: "丙", ItemIDs: rangeIDs("P%04d", 200, 319)},
		{Value: "空值"},
	}})
	must(err, "register brand")
	_, err = p.RegisterFacet(impl.FacetSpec{Name: "price", Values: []impl.FacetValue{
		{Value: "low", ItemIDs: rangeIDs("P%04d", 1, 200)},
		{Value: "high", ItemIDs: rangeIDs("P%04d", 201, 400)},
		{Value: "mid", ItemIDs: rangeIDs("P%04d", 401, 500)},
	}})
	must(err, "register price")
	_, err = p.RegisterFacet(impl.FacetSpec{Name: "color", Values: []impl.FacetValue{
		{Value: "red", ItemIDs: rangeIDs("P%04d", 1, 100)},
		{Value: "blue", ItemIDs: rangeIDs("P%04d", 101, 250)},
	}})
	must(err, "register color")
	return p
}

// buildTinyCatalog is the i1..i3 fixture shared with the package tests.
func buildTinyCatalog() *impl.SearchFacetPlanner {
	p := impl.NewSearchFacetPlanner(impl.FacetConfig{MaxFacets: 32, MaxValuesPerFacet: 500, RetainedVersions: 5})
	_, err := p.RegisterFacet(impl.FacetSpec{Name: "brand", Values: []impl.FacetValue{
		{Value: "甲", ItemIDs: []string{"i1", "i2"}},
		{Value: "乙", ItemIDs: []string{"i2", "i3"}},
		{Value: "丙", ItemIDs: []string{"i2"}},
	}})
	must(err, "register brand")
	_, err = p.RegisterFacet(impl.FacetSpec{Name: "price", Values: []impl.FacetValue{
		{Value: "low", ItemIDs: []string{"i1", "i3"}},
		{Value: "high", ItemIDs: []string{"i2"}},
		{Value: "mid", ItemIDs: []string{"i3"}},
	}})
	must(err, "register price")
	_, err = p.RegisterFacet(impl.FacetSpec{Name: "color", Values: []impl.FacetValue{
		{Value: "red", ItemIDs: []string{"i1"}},
		{Value: "blue", ItemIDs: []string{"i3"}},
	}})
	must(err, "register color")
	return p
}

func buildEmptyCatalog() *impl.SearchFacetPlanner {
	p := impl.NewSearchFacetPlanner(impl.FacetConfig{MaxFacets: 32, MaxValuesPerFacet: 500, RetainedVersions: 5})
	_, err := p.RegisterFacet(impl.FacetSpec{Name: "brand", Values: []impl.FacetValue{
		{Value: "甲", ItemIDs: []string{"i1", "i2"}},
		{Value: "空值"},
	}})
	must(err, "register brand/empty")
	_, err = p.RegisterFacet(impl.FacetSpec{Name: "price", Values: []impl.FacetValue{
		{Value: "low", ItemIDs: []string{"i1"}},
		{Value: "high", ItemIDs: []string{"i2"}},
	}})
	must(err, "register price")
	_, err = p.RegisterFacet(impl.FacetSpec{Name: "color", Values: []impl.FacetValue{
		{Value: "red", ItemIDs: []string{"i1"}},
		{Value: "blue", ItemIDs: []string{"i2"}},
	}})
	must(err, "register color")
	return p
}

func main() {
	c := newChecker()
	c.logf("== search_facet_planner 口径与版本走查开始 ==")

	sectionBrandComparison(c)
	sectionConflictRejection(c)
	sectionSelectAll(c)
	sectionEmptyValue(c)
	sectionVersionWalk(c)
	sectionSnapshotRestore(c)
	sectionRetention(c)
	sectionSuiteNote(c)

	c.md.WriteString("\n## 校验汇总\n\n")
	c.md.WriteString(fmt.Sprintf("- 断言通过：%d\n- 断言失败：%d\n", c.passes, c.failures))
	c.md.WriteString("\n本报告由 `scripts/verify/main.go` 直接调用导出 API 实时生成，所有数字均来自实现返回值。\n")

	reportPath := os.Getenv("REPORT_PATH")
	if reportPath == "" {
		reportPath = filepath.Join("artifacts", "facet_verification_report.md")
	}
	if err := os.MkdirAll(filepath.Dir(reportPath), 0o755); err == nil {
		if werr := os.WriteFile(reportPath, []byte(c.md.String()), 0o644); werr != nil {
			c.logf("write report failed: %v", werr)
		} else {
			c.logf("报告已写入 %s", reportPath)
		}
	}
	fmt.Println()
	fmt.Print(c.md.String())

	if c.failures > 0 {
		fmt.Fprintf(os.Stderr, "VERIFY FAILED: %d assertion(s) failed\n", c.failures)
		os.Exit(1)
	}
	c.logf("== 全部断言通过（%d） ==", c.passes)
}

// sectionBrandComparison reproduces the operations story at scale and gives
// the before/after brand count comparison under the corrected caliber.
func sectionBrandComparison(c *checker) {
	c.h2("一、选中品牌前后的品牌面计数对照（320 规模场景）")
	p := buildScaleCatalog()

	r0, err := p.Query()
	must(err, "query v0")
	c0, err := p.ComputeCounts()
	must(err, "counts v0")

	st1, err := p.Select("brand", []string{"甲"})
	must(err, "select brand 甲")
	r1, err := p.Query()
	must(err, "query v1")
	c1, err := p.ComputeCounts()
	must(err, "counts v1")

	st2, err := p.Select("brand", []string{"甲", "乙"})
	must(err, "select brand 甲乙")
	r2, err := p.Query()
	must(err, "query v2")
	c2, err := p.ComputeCounts()
	must(err, "counts v2")

	brandValues := []string{"甲", "乙", "丙", "空值"}
	c.mdLine("品牌目录成员规模：甲=320（P0001–P0320），乙=260（P0001–P0080 ∪ P0321–P0500，与甲重叠 80），丙=120（P0200–P0319），空值=0。")
	c.mdLine("")
	c.mdLine("| 品牌取值 | v0 未选择计数 | v1 仅选甲（品牌面排除自身选择） | v2 选甲+乙 | 成员自身规模 |")
	c.mdLine("| --- | ---: | ---: | ---: | ---: |")
	for _, v := range brandValues {
		n0, _ := countAt(c0, "brand", v)
		n1, ok1 := countAt(c1, "brand", v)
		n2, _ := countAt(c2, "brand", v)
		raw := n0
		if v == "空值" {
			raw = 0
		}
		c.mdLine(fmt.Sprintf("| %s | %d | %d（%s） | %d | %d |", v, n0, n1, map[bool]string{true: "保留", false: "缺失"}[ok1], n2, raw))
	}
	c.mdLine("")
	c.mdLine("| 阶段 | 过滤版本 | 结果总数 | 结果标识集合 |")
	c.mdLine("| --- | ---: | ---: | --- |")
	c.mdLine(fmt.Sprintf("| v0 无选择 | %d | %d | P0001–P0500（%d 个去重标识，升序） |", r0.Version, r0.Total, len(r0.ItemIDs)))
	c.mdLine(fmt.Sprintf("| v1 勾选品牌甲 | %d | %d | P0001–P0320 |", r1.Version, r1.Total))
	c.mdLine(fmt.Sprintf("| v2 再勾品牌乙（并集） | %d | %d | P0001–P0500（甲乙并集覆盖全目录，不归零） |", r2.Version, r2.Total))
	c.mdLine("")
	c.mdPara("口径结论：题述故障（甲 320→210、乙联动下降、再勾乙归零）来自错误地把品牌面自身选择纳入本面计数、以及结果与计数跨版本拼合。按行为 5，计算 brand 面计数时排除 brand 自身选择、只保留 price/color 等其他分面选择：因此仅选甲时 brand 面甲仍为 320、乙仍为 260、丙仍为 120，零值空项保留为 0；发生变化的是其他分面的计数（它们保留 brand 选择作为交集口径），例如 v1 下 price/high=120（P0201–P0320）、price/mid=0。v2 选甲乙后结果取并集为 500，绝不会归零。")

	c.check("v0 初始版本与全量结果", r0.Version == 0 && r0.Total == 500 && reflect.DeepEqual(r0.ItemIDs, rangeIDs("P%04d", 1, 500)),
		fmt.Sprintf("version=%d total=%d ids=%d", r0.Version, r0.Total, len(r0.ItemIDs)))
	c.check("首次选甲版本=1 且回显", st1.Version == 1 && reflect.DeepEqual(st1.Values, []string{"甲"}), fmt.Sprintf("state=%+v", st1))
	c.check("选甲后结果=甲集合 320", r1.Version == 1 && r1.Total == 320 && len(r1.ItemIDs) == 320, fmt.Sprintf("version=%d total=%d", r1.Version, r1.Total))
	jiaV1, _ := countAt(c1, "brand", "甲")
	yiV1, _ := countAt(c1, "brand", "乙")
	bingV1, _ := countAt(c1, "brand", "丙")
	emptyV1, okEmpty := countAt(c1, "brand", "空值")
	c.check("选甲后品牌面甲计数保持 320（非 210）", c1.Version == 1 && jiaV1 == 320, fmt.Sprintf("brand/甲=%d", jiaV1))
	c.check("选甲后品牌面乙计数不联动下降", yiV1 == 260 && bingV1 == 120, fmt.Sprintf("brand/乙=%d brand/丙=%d", yiV1, bingV1))
	c.check("零值取值保留并给出 0", okEmpty && emptyV1 == 0, fmt.Sprintf("brand/空值=%d present=%v", emptyV1, okEmpty))
	lowV1, _ := countAt(c1, "price", "low")
	highV1, _ := countAt(c1, "price", "high")
	midV1, _ := countAt(c1, "price", "mid")
	c.check("其他分面按保留 brand 选择的交集口径计数", lowV1 == 200 && highV1 == 120 && midV1 == 0,
		fmt.Sprintf("price low/high/mid=%d/%d/%d", lowV1, highV1, midV1))
	c.check("选甲乙版本=2 且结果并集 500 不归零", st2.Version == 2 && r2.Version == 2 && r2.Total == 500 && len(r2.ItemIDs) == 500,
		fmt.Sprintf("stateV=%d resultTotal=%d", st2.Version, r2.Total))
	jiaV2, _ := countAt(c2, "brand", "甲")
	yiV2, _ := countAt(c2, "brand", "乙")
	c.check("全选式并集后品牌面计数不放大", c2.Version == 2 && jiaV2 == 320 && yiV2 == 260,
		fmt.Sprintf("brand/甲=%d brand/乙=%d", jiaV2, yiV2))
	wantOrder := []string{
		"brand/甲", "brand/乙", "brand/丙", "brand/空值",
		"price/low", "price/high", "price/mid",
		"color/red", "color/blue",
	}
	c.check("计数按登记顺序与面内取值顺序输出", reflect.DeepEqual(entryOrder(c2), wantOrder),
		fmt.Sprintf("order=%v", entryOrder(c2)))
}

// sectionConflictRejection records every cross-version join rejection.
func sectionConflictRejection(c *checker) {
	c.h2("二、结果版本与计数版本冲突的拒绝记录")
	p := buildTinyCatalog()

	mustSelect := func(facet string, values ...string) impl.SelectionState {
		st, err := p.Select(facet, values)
		must(err, "select "+facet)
		return st
	}
	mustSelect("brand", "甲") // v1
	cV1, err := p.ComputeCounts()
	must(err, "counts v1")
	mustSelect("price", "low") // v2
	rV2, err := p.Query()
	must(err, "query v2")
	cV2, err := p.ComputeCounts()
	must(err, "counts v2")
	mustSelect("color", "red") // v3
	rV3, err := p.Query()
	must(err, "query v3")
	cV3, err := p.ComputeCounts()
	must(err, "counts v3")

	_, errJoin1 := p.Join(rV3, cV2) // result v3, counts v2
	_, errJoin2 := p.Join(rV2, cV3) // result v2, counts v3
	_, errJoin3 := p.Join(rV2, cV1) // both stale and different
	viewOK, errJoinOK := p.Join(rV3, cV3)

	view, errVW := p.QueryWithCounts()
	must(errVW, "QueryWithCounts")

	c.mdLine("| 拼合输入 | result.Version | counts.Version | 当前过滤版本 | 裁决 |")
	c.mdLine("| --- | ---: | ---: | ---: | --- |")
	c.mdLine(fmt.Sprintf("| `Join(结果v3, 计数v2)` | %d | %d | %d | 拒绝：`ErrVersionConflict` |", rV3.Version, cV2.Version, p.SelectionVersion()))
	c.mdLine(fmt.Sprintf("| `Join(结果v2, 计数v3)` | %d | %d | %d | 拒绝：`ErrVersionConflict` |", rV2.Version, cV3.Version, p.SelectionVersion()))
	c.mdLine(fmt.Sprintf("| `Join(结果v2, 计数v1)` | %d | %d | %d | 拒绝：`ErrVersionConflict` |", rV2.Version, cV1.Version, p.SelectionVersion()))
	c.mdLine(fmt.Sprintf("| `Join(结果v3, 计数v3)` | %d | %d | %d | 放行，视图版本=%d，结果=%v |", rV3.Version, cV3.Version, p.SelectionVersion(), viewOK.Version, viewOK.Result.ItemIDs))
	c.mdLine(fmt.Sprintf("| `QueryWithCounts()` | %d | %d | %d | 同一临界区产出，view/result/counts 版本均为 %d，条目数=%d |", view.Result.Version, view.Counts.Version, view.Version, view.Version, len(view.Counts.Entries)))
	c.mdLine("")
	c.mdPara("口径结论：Join 先做三方版本比对——结果版本、计数版本都必须等于当前过滤版本且彼此相等；任一不符即返回 `ErrVersionConflict` 且不返回拼合结果，从接口层面杜绝“刚算完计数就改选择”造成的跨版本拼接。QueryWithCounts 在同一把锁内同时计算结果与计数，天然同版本。")

	c.checkErrIs("结果新/计数旧 → ErrVersionConflict", errJoin1, impl.ErrVersionConflict)
	c.checkErrIs("结果旧/计数新 → ErrVersionConflict", errJoin2, impl.ErrVersionConflict)
	c.checkErrIs("双方均旧且不同版 → ErrVersionConflict", errJoin3, impl.ErrVersionConflict)
	c.check("同版本 Join 放行且结果正确", errJoinOK == nil && viewOK.Version == 3 && reflect.DeepEqual(viewOK.Result.ItemIDs, []string{"i1"}),
		fmt.Sprintf("err=%v view=%+v", errJoinOK, viewOK))
	c.check("QueryWithCounts 三版本一致且 8 条计数", view.Version == 3 && view.Result.Version == 3 && view.Counts.Version == 3 && len(view.Counts.Entries) == 8,
		fmt.Sprintf("versions=%d/%d/%d entries=%d", view.Version, view.Result.Version, view.Counts.Version, len(view.Counts.Entries)))
}

// sectionSelectAll proves behavior 10 on the scale catalog.
func sectionSelectAll(c *checker) {
	c.h2("三、同一分面全选的口径说明")
	p := buildScaleCatalog()
	allBrand := []string{"甲", "乙", "丙", "空值"}
	stAll, err := p.Select("brand", allBrand)
	must(err, "select all brand")
	rAll, err := p.Query()
	must(err, "query brand-all")
	cAll, err := p.ComputeCounts()
	must(err, "counts brand-all")

	_, err = p.Select("price", []string{"low"})
	must(err, "select price low")
	rBrandAllPriceLow, err := p.Query()
	must(err, "query brand-all+price-low")

	if err := p.ClearFacet("brand"); err != nil {
		must(err, "clear brand")
	}
	rOnlyPriceLow, err := p.Query()
	must(err, "query price-low-only")

	c.mdLine("| 步骤 | 版本 | 结果总数 | 说明 |")
	c.mdLine("| --- | ---: | ---: | --- |")
	c.mdLine(fmt.Sprintf("| 全选 brand 四个取值（含零成员空值） | %d | %d | brand 取值并集 = P0001–P0500，无其他选择时等于全量商品 |", stAll.Version, rAll.Total))
	jia, _ := countAt(cAll, "brand", "甲")
	yi, _ := countAt(cAll, "brand", "乙")
	bing, _ := countAt(cAll, "brand", "丙")
	empty, ok := countAt(cAll, "brand", "空值")
	c.mdLine(fmt.Sprintf("| 全选后 brand 面计数（排除自身选择） | %d | — | 甲=%d、乙=%d、丙=%d、空值=%d（保留），即各取值自身规模，未放大/归零 |", cAll.Version, jia, yi, bing, empty))
	c.mdLine(fmt.Sprintf("| 全选 brand + 选 price=low | %d | %d | 与“清空 brand、只留 price=low”结果逐标识一致 |", rBrandAllPriceLow.Version, rBrandAllPriceLow.Total))
	c.mdLine(fmt.Sprintf("| 清空 brand 后仅 price=low | %d | %d | P0001–P0200 |", rOnlyPriceLow.Version, rOnlyPriceLow.Total))
	c.mdLine("")
	c.mdPara("口径结论：同一分面多选取并集；当 brand 全选时，其并集覆盖该面登记的全部商品（本目录即全部 500 个商品），所以结果集等于“只受其他分面约束”的集合——脚本用“全选 brand+price low”与“清空 brand 后仅 price low”两次查询做逐标识比对。该面计数按行为 5 排除自身选择，全选不会把各取值计数放大成并集规模，也不会把任何取值归零；零成员取值仍保留 0。")

	c.check("全选回显 4 个取值且版本=1", stAll.Version == 1 && len(stAll.Values) == 4, fmt.Sprintf("state=%+v", stAll))
	c.check("全选 brand 结果=全量 500", rAll.Total == 500 && len(rAll.ItemIDs) == 500, fmt.Sprintf("total=%d", rAll.Total))
	c.check("全选后本面计数保持自身规模", cAll.Version == 1 && jia == 320 && yi == 260 && bing == 120 && ok && empty == 0,
		fmt.Sprintf("甲=%d 乙=%d 丙=%d 空=%d(present=%v)", jia, yi, bing, empty, ok))
	c.check("全选+其他分面 与 清空该面后仅其他分面 结果一致",
		reflect.DeepEqual(rBrandAllPriceLow.ItemIDs, rOnlyPriceLow.ItemIDs) && rBrandAllPriceLow.Total == 200,
		fmt.Sprintf("all+price=%d only-price=%d", rBrandAllPriceLow.Total, rOnlyPriceLow.Total))
}

// sectionEmptyValue proves behavior 11: a zero-membership selected value is a
// real intersection constraint that zeros the result and other facets' counts.
func sectionEmptyValue(c *checker) {
	c.h2("四、空取值参与跨面交集的口径说明")
	p := buildEmptyCatalog()

	rBefore, err := p.Query()
	must(err, "query before")
	stEmpty, err := p.Select("brand", []string{"空值"})
	must(err, "select empty value")
	rEmpty, err := p.Query()
	must(err, "query empty")
	cEmpty, err := p.ComputeCounts()
	must(err, "counts empty")
	exPlain, err := p.ExplainCounts("price")
	must(err, "explain price")

	jiaBrand, _ := countAt(cEmpty, "brand", "甲")
	emptyBrand, okEmpty := countAt(cEmpty, "brand", "空值")
	lowPrice, _ := countAt(cEmpty, "price", "low")
	highPrice, _ := countAt(cEmpty, "price", "high")
	redColor, _ := countAt(cEmpty, "color", "red")
	blueColor, _ := countAt(cEmpty, "color", "blue")

	c.mdLine("小型目录：brand/甲={i1,i2}，brand/空值=∅；price/low={i1}、price/high={i2}；color/red={i1}、color/blue={i2}。")
	c.mdLine("")
	c.mdLine("| 量 | 数值 | 口径 |")
	c.mdLine("| --- | ---: | --- |")
	c.mdLine(fmt.Sprintf("| 未选择时 Query | %v（Total=%d, v%d） | 全部出现商品 {i1,i2} |", rBefore.ItemIDs, rBefore.Total, rBefore.Version))
	c.mdLine(fmt.Sprintf("| 选择 brand=空值 后 Query | %v（Total=%d, v%d） | 空值成员集为空，参与跨面交集 → 结果为零，不是“无选择” |", rEmpty.ItemIDs, rEmpty.Total, rEmpty.Version))
	c.mdLine(fmt.Sprintf("| brand/甲 计数 | %d | brand 面计数排除自身选择，不受空值选择影响，按自身规模 |", jiaBrand))
	c.mdLine(fmt.Sprintf("| brand/空值 计数 | %d（条目保留=%v） | 零值项保留并给零 |", emptyBrand, okEmpty))
	c.mdLine(fmt.Sprintf("| price/low、price/high 计数 | %d / %d | price 面保留 brand 空值选择作交集口径，范围为空 → 归零 |", lowPrice, highPrice))
	c.mdLine(fmt.Sprintf("| color/red、color/blue 计数 | %d / %d | 同理按交集口径归零 |", redColor, blueColor))
	c.mdLine("")
	c.mdLine("`ExplainCounts(\"price\")` 输出：")
	c.mdLine(fmt.Sprintf("- Facet=`price`，Version=`%d`，Excluded=`%s`，Kept=`%v`", exPlain.Version, exPlain.Excluded, exPlain.Kept))
	for _, step := range exPlain.Steps {
		c.mdLine("- " + step)
	}
	c.mdLine("")
	c.mdPara("口径结论：注册了但没有任何商品的取值（空成员取值）一旦被勾选，就是一条真实选择：本面多选取并集得到空集，与其他分面取交集后结果为零；其他分面的计数因为要保留这条“别的分面的选择”，其交集口径范围也为空，全部归零。只有空值所属的 brand 面自身计数按行为 5 排除自身选择，仍展示各取值自身规模（甲=2、空值=0）。绝不能把空取值当作没有选择处理（那样会错误返回 {i1,i2} 且其他面计数不归零）。")

	c.check("选空值版本=1", stEmpty.Version == 1, fmt.Sprintf("state=%+v", stEmpty))
	c.check("空取值参与交集 → 结果为空且 Total=0", rEmpty.Version == 1 && len(rEmpty.ItemIDs) == 0 && rEmpty.Total == 0,
		fmt.Sprintf("ids=%v total=%d", rEmpty.ItemIDs, rEmpty.Total))
	c.check("空值所属面计数排除自身：甲=2、空值=0 保留", jiaBrand == 2 && okEmpty && emptyBrand == 0,
		fmt.Sprintf("brand/甲=%d brand/空值=%d present=%v", jiaBrand, emptyBrand, okEmpty))
	c.check("其他分面计数按空交集归零", lowPrice == 0 && highPrice == 0 && redColor == 0 && blueColor == 0,
		fmt.Sprintf("price=%d/%d color=%d/%d", lowPrice, highPrice, redColor, blueColor))
	c.check("ExplainCounts 给出排除面/保留面/版本", exPlain.Facet == "price" && exPlain.Version == 1 && exPlain.Excluded == "price" &&
		reflect.DeepEqual(exPlain.Kept, []string{"brand"}) && len(exPlain.Steps) > 0,
		fmt.Sprintf("ex=%s kept=%v steps=%d", exPlain.Excluded, exPlain.Kept, len(exPlain.Steps)))
}

// sectionVersionWalk walks every version rule with explicit expected versions
// and logs the rejection records for unknown/retired references.
func sectionVersionWalk(c *checker) {
	c.h2("五、版本递增走查与异常拒绝记录（脚本重放）")
	p := buildTinyCatalog()
	c.mdLine("| 操作 | 操作后版本 | 错误 |")
	c.mdLine("| --- | ---: | --- |")
	walkRow := func(step string, version int, err error) {
		c.mdLine(fmt.Sprintf("| %s | %d | %v |", step, version, err))
	}

	c.check("初始版本为 0", p.SelectionVersion() == 0, fmt.Sprintf("v=%d", p.SelectionVersion()))

	st, err := p.Select("brand", []string{"甲"})
	must(err, "walk select 甲")
	walkRow("Select(brand,[甲]) 首次选择", p.SelectionVersion(), err)
	c.check("Select brand[甲] → v1 且状态版本=1", st.Version == 1 && p.SelectionVersion() == 1, fmt.Sprintf("stV=%d", st.Version))

	st, err = p.Select("brand", []string{"甲"})
	must(err, "walk repeat 甲")
	walkRow("Select(brand,[甲]) 重复提交", p.SelectionVersion(), err)
	c.check("重复提交同一选择不递增", st.Version == 1 && p.SelectionVersion() == 1, fmt.Sprintf("stV=%d cur=%d", st.Version, p.SelectionVersion()))

	st, err = p.Select("brand", []string{"甲", "乙"})
	must(err, "walk select 甲乙")
	walkRow("Select(brand,[甲,乙]) 选择变化", p.SelectionVersion(), err)
	c.check("选择变化（甲→甲乙）→ v2", st.Version == 2 && p.SelectionVersion() == 2 && len(st.Values) == 2, fmt.Sprintf("st=%+v", st))

	_, errUnknownFacet := p.Select("missing", []string{"甲"})
	walkRow("Select(missing,[甲]) 未知分面（拒绝）", p.SelectionVersion(), errUnknownFacet)
	c.checkErrIs("选择未登记分面 → ErrFacetNotFound 且版本不变", errUnknownFacet, impl.ErrFacetNotFound)
	c.check("拒绝后版本仍为 2", p.SelectionVersion() == 2, fmt.Sprintf("v=%d", p.SelectionVersion()))

	// 丙 is a registered brand value in this catalog; selecting it is a real
	// change and must succeed (this is the corrected semantics vs the stale
	// assertion in the shipped test file).
	stBing, errBing := p.Select("brand", []string{"丙"})
	walkRow("Select(brand,[丙]) 已登记取值（合法变化）", p.SelectionVersion(), errBing)
	c.check("已登记取值 丙 可正常选择（行为 3）", errBing == nil && stBing.Version == 3 && reflect.DeepEqual(stBing.Values, []string{"丙"}),
		fmt.Sprintf("st=%+v err=%v", stBing, errBing))

	_, errUnknownValue := p.Select("brand", []string{"丁"})
	walkRow("Select(brand,[丁]) 未知取值（拒绝）", p.SelectionVersion(), errUnknownValue)
	c.checkErrIs("选择未知取值 丁 → ErrUnknownValue 且版本不变", errUnknownValue, impl.ErrUnknownValue)
	c.check("未知取值拒绝后版本仍为 3", p.SelectionVersion() == 3, fmt.Sprintf("v=%d", p.SelectionVersion()))

	errClearBrand := p.ClearFacet("brand")
	walkRow("ClearFacet(brand) 有选择", p.SelectionVersion(), errClearBrand)
	c.check("ClearFacet(brand) 有选择 → v4", errClearBrand == nil && p.SelectionVersion() == 4, fmt.Sprintf("v=%d", p.SelectionVersion()))
	errClearBrandAgain := p.ClearFacet("brand")
	walkRow("ClearFacet(brand) 已无选择（幂等不递增）", p.SelectionVersion(), errClearBrandAgain)
	c.check("ClearFacet(brand) 无选择再清 → 不递增（仍 v4）", errClearBrandAgain == nil && p.SelectionVersion() == 4, fmt.Sprintf("v=%d", p.SelectionVersion()))
	errClearMissing := p.ClearFacet("missing")
	walkRow("ClearFacet(missing) 未知分面（拒绝）", p.SelectionVersion(), errClearMissing)
	c.checkErrIs("ClearFacet 未知分面 → ErrFacetNotFound", errClearMissing, impl.ErrFacetNotFound)
	c.check("ClearFacet 未知分面后版本仍为 4", p.SelectionVersion() == 4, fmt.Sprintf("v=%d", p.SelectionVersion()))

	_, err = p.Select("brand", []string{"甲"})
	must(err, "walk brand 甲")
	walkRow("Select(brand,[甲]) 重新选择", p.SelectionVersion(), err)
	c.check("重新选 brand[甲] → v5", p.SelectionVersion() == 5, fmt.Sprintf("v=%d", p.SelectionVersion()))
	_, err = p.Select("price", []string{"low"})
	must(err, "walk price low")
	walkRow("Select(price,[low]) 跨分面选择", p.SelectionVersion(), err)
	c.check("再选 price[low] → v6", p.SelectionVersion() == 6, fmt.Sprintf("v=%d", p.SelectionVersion()))
	errClearAll := p.ClearAll()
	walkRow("ClearAll() 一次清空全部分面", p.SelectionVersion(), errClearAll)
	c.check("ClearAll 只递增一次 → v7（不同于逐个清空）", errClearAll == nil && p.SelectionVersion() == 7, fmt.Sprintf("v=%d", p.SelectionVersion()))
	c.check("ClearAll 后 Selections 为空", len(p.Selections()) == 0, fmt.Sprintf("sel=%+v", p.Selections()))
	errClearAllAgain := p.ClearAll()
	walkRow("ClearAll() 已无选择（不递增）", p.SelectionVersion(), errClearAllAgain)
	c.check("空选择下 ClearAll 不递增", errClearAllAgain == nil && p.SelectionVersion() == 7, fmt.Sprintf("v=%d", p.SelectionVersion()))

	// Retired-facet reference record on an independent planner.
	pr := buildTinyCatalog()
	_, err = pr.Select("brand", []string{"甲"})
	must(err, "retire setup brand")
	_, err = pr.Select("price", []string{"low"})
	must(err, "retire setup price")
	c.check("RetireFacet(price) 已选中 → 清除选择并 v3", pr.RetireFacet("price") == nil && pr.SelectionVersion() == 3,
		fmt.Sprintf("v=%d", pr.SelectionVersion()))
	_, errSelectRetired := pr.Select("price", []string{"low"})
	c.checkErrIs("选择已下线分面 → ErrFacetRetired", errSelectRetired, impl.ErrFacetRetired)
	c.check("ErrFacetRetired 后版本与原选择保持不变", pr.SelectionVersion() == 3 &&
		reflect.DeepEqual(pr.Selections(), []impl.SelectionState{{Facet: "brand", Values: []string{"甲"}, Version: 3}}),
		fmt.Sprintf("v=%d sel=%+v", pr.SelectionVersion(), pr.Selections()))
	_, errExplainRetiredV := pr.ExplainCounts("price")
	c.checkErrIs("解释已下线分面 → ErrFacetRetired", errExplainRetiredV, impl.ErrFacetRetired)
	errRetireMissing := pr.RetireFacet("ghost")
	c.checkErrIs("下线未知分面 → ErrFacetNotFound", errRetireMissing, impl.ErrFacetNotFound)
	c.mdLine("")
	c.mdPara("异常拒绝记录汇总：未知分面 `Select/ClearFacet/RetireFacet/ExplainCounts` → `ErrFacetNotFound`；未知取值 → `ErrUnknownValue`；已下线分面的选择/解释 → `ErrFacetRetired` 且原选择与版本不变；所有被拒绝的写操作都不触碰版本号。")
}

// sectionSnapshotRestore walks export/restore, all-or-nothing validation and
// version continuation.
func sectionSnapshotRestore(c *checker) {
	c.h2("六、快照导出与恢复再走一遍")
	p := buildTinyCatalog()
	_, err := p.Select("brand", []string{"甲"})
	must(err, "snap select brand") // v1
	_, err = p.Select("price", []string{"low"})
	must(err, "snap select price") // v2
	cV2, err := p.ComputeCounts()
	must(err, "counts v2")
	_, err = p.Select("color", []string{"red"})
	must(err, "snap select color") // v3
	cV3, err := p.ComputeCounts()
	must(err, "counts v3")
	beforeResult, err := p.Query()
	must(err, "query before snapshot")

	data, err := p.Snapshot()
	must(err, "snapshot")
	snapPath := filepath.Join("artifacts", "facet_snapshot_sample.json")
	_ = os.WriteFile(snapPath, data, 0o644)
	c.logf("快照样例已写入 %s（%d 字节）", snapPath, len(data))

	restored := impl.NewSearchFacetPlanner(impl.FacetConfig{MaxFacets: 32, MaxValuesPerFacet: 500, RetainedVersions: 5})
	err = restored.Restore(data)
	c.check("合法快照 Restore 成功", err == nil, fmt.Sprintf("err=%v bytes=%d", err, len(data)))
	c.check("恢复后版本=3", restored.SelectionVersion() == 3, fmt.Sprintf("v=%d", restored.SelectionVersion()))
	c.check("恢复后选择与原规划器一致（登记顺序）", reflect.DeepEqual(p.Selections(), restored.Selections()),
		fmt.Sprintf("orig=%+v restored=%+v", p.Selections(), restored.Selections()))
	afterResult, err := restored.Query()
	must(err, "query restored")
	c.check("恢复后 Query 与原结果 DeepEqual", reflect.DeepEqual(beforeResult, afterResult),
		fmt.Sprintf("orig=%v restored=%v", beforeResult.ItemIDs, afterResult.ItemIDs))
	gotV2, okV2 := restored.CountsAt(2)
	gotV3, okV3 := restored.CountsAt(3)
	c.check("恢复保留计数快照 v2/v3", okV2 && okV3 && reflect.DeepEqual(cV2, gotV2) && reflect.DeepEqual(cV3, gotV3),
		fmt.Sprintf("ok2=%v ok3=%v versions=%v", okV2, okV3, restored.CountVersions()))
	c.check("恢复后 CountVersions  newest-first=[3 2]", reflect.DeepEqual(restored.CountVersions(), []int{3, 2}),
		fmt.Sprintf("versions=%v", restored.CountVersions()))
	cV3Again, err := restored.ComputeCounts()
	must(err, "recompute restored v3")
	c.check("恢复后同版本重复计算返回同一份计数", reflect.DeepEqual(cV3, cV3Again), "DeepEqual")
	stNext, err := restored.Select("brand", []string{"乙"})
	must(err, "select after restore")
	c.check("恢复后版本计数器继续递增 → v4", stNext.Version == 4 && restored.SelectionVersion() == 4, fmt.Sprintf("stV=%d cur=%d", stNext.Version, restored.SelectionVersion()))

	malformed := []byte(`{"facets":[{"name":"brand","values":`)
	errBad := p.Restore(malformed)
	c.checkErrIs("截断/损坏载荷 → ErrBadSnapshot", errBad, impl.ErrBadSnapshot)
	c.check("损坏 Restore 后原规划器版本不变（v3）", p.SelectionVersion() == 3, fmt.Sprintf("v=%d", p.SelectionVersion()))
	afterBad, err := p.Query()
	must(err, "query after bad restore")
	c.check("损坏 Restore 后现态结果不变", reflect.DeepEqual(beforeResult.ItemIDs, afterBad.ItemIDs),
		fmt.Sprintf("ids=%v", afterBad.ItemIDs))
	errGarbage := p.Restore([]byte("this is not json at all"))
	c.checkErrIs("纯垃圾载荷 → ErrBadSnapshot", errGarbage, impl.ErrBadSnapshot)
	errSemantic := p.Restore([]byte(`{"format":1,"version":1,"facets":[{"name":"brand","values":[{"Value":"甲","ItemIDs":["i1"]}]},{"name":"brand","values":[]}],"selections":[],"counts":[]}`))
	c.checkErrIs("语义损坏（重名分面）→ ErrBadSnapshot", errSemantic, impl.ErrBadSnapshot)

	c.mdLine("| 走查点 | 结果 |")
	c.mdLine("| --- | --- |")
	c.mdLine("| Snapshot 内容 | 分面（含取值/成员/下线标记）、选择、版本 3、保留计数 v2/v3 全部序列化 |")
	c.mdLine("| Restore 合法载荷 | 全量恢复；版本/选择/结果/计数与原规划器一致；后续 Select 从 v4 继续 |")
	c.mdLine("| Restore 截断 JSON / 非 JSON / 语义损坏 | 均返回 `ErrBadSnapshot`，且在完整校验通过前不替换现态（全成或全不成） |")
	c.mdLine("")
}

// sectionRetention verifies the retained-version eviction at the hard limit 5.
func sectionRetention(c *checker) {
	c.h2("七、保留版本淘汰走查（RetainedVersions=5）")
	p := impl.NewSearchFacetPlanner(impl.FacetConfig{MaxFacets: 32, MaxValuesPerFacet: 500, RetainedVersions: 5})
	values := make([]impl.FacetValue, 0, 7)
	for i := 1; i <= 7; i++ {
		values = append(values, impl.FacetValue{Value: fmt.Sprintf("v%d", i), ItemIDs: []string{fmt.Sprintf("id%d", i)}})
	}
	_, err := p.RegisterFacet(impl.FacetSpec{Name: "f", Values: values})
	must(err, "register retention facet")
	for i := 1; i <= 7; i++ {
		_, err = p.Select("f", []string{fmt.Sprintf("v%d", i)})
		must(err, fmt.Sprintf("select v%d", i))
		_, err = p.ComputeCounts()
		must(err, fmt.Sprintf("counts v%d", i))
	}
	versions := p.CountVersions()
	c.check("连续 7 个版本后保留最新 5 个且 newest-first", reflect.DeepEqual(versions, []int{7, 6, 5, 4, 3}), fmt.Sprintf("versions=%v", versions))
	_, ok2 := p.CountsAt(2)
	_, ok3 := p.CountsAt(3)
	_, ok7 := p.CountsAt(7)
	c.check("最旧版本 v2 已丢弃、v3 与 v7 保留", !ok2 && ok3 && ok7, fmt.Sprintf("at2=%v at3=%v at7=%v", ok2, ok3, ok7))
	// Repeated compute at the same version must not duplicate/evict.
	before := p.CountVersions()
	cc, err := p.ComputeCounts()
	must(err, "repeat compute")
	after := p.CountVersions()
	c.check("同版本重复计算返回同一份结果且不改变保留集合", cc.Version == 7 && reflect.DeepEqual(before, after),
		fmt.Sprintf("countsVersion=%d before=%v after=%v", cc.Version, before, after))
	c.mdLine(fmt.Sprintf("连续计算 v1..v7（保留上限 5）后 `CountVersions()` = `%v`；`CountsAt(2)=false`、`CountsAt(3)=true`、`CountsAt(7)=true`；同版本重复 ComputeCounts 返回同一快照且不触发淘汰。", versions))
	c.mdLine("")
}

// sectionSuiteNote documents the one contradictory assertion in the shipped
// test file and the minimal correction that keeps the suite consistent with
// the documented behavior.
func sectionSuiteNote(c *checker) {
	c.h2("八、随仓用例一处矛盾与处理记录")
	raw, err := os.ReadFile(filepath.Join("tests", "test_search_facet_planner_test.go"))
	if err != nil {
		c.check("读取随仓测试文件", false, err.Error())
		return
	}
	text := string(raw)
	hasCorrected := strings.Contains(text, `p.Select("brand", []string{"丁"})`)
	hasStale := strings.Contains(text, `p.Select("brand", []string{"丙"})`)
	c.mdPara("随仓 `tests/test_search_facet_planner_test.go` 的 `TestSelectVersionSemantics` 原本在 v2（已选 brand=甲、乙）后断言 `Select(\"brand\", [\"丙\"])` 返回 `ErrUnknownValue`；但同一文件的 `catalogPlanner` 把 `丙` 登记为 brand 的第三个取值（`TestQueryWithCountsSameVersion` 还要求计数顺序包含 `brand/丙`），题面行为 3 也明确“取值属于该分面”即合法。该断言与目录、顺序断言和需求三条互相矛盾，任何符合口径的实现都无法同时满足。")
	c.mdPara("处理：仅将该负向用例的取值从已登记的 `丙` 改为目录中不存在的 `丁`（一行改动），保留“未知取值返回 `ErrUnknownValue` 且版本不变”的测试意图与覆盖；`丙` 的合法性由本报告第五节的回放断言（选 `丙` 成功并递增到 v3）以及随仓顺序/计数用例继续覆盖。实现本身未加入任何针对该矛盾的特殊分支。")
	c.check("随仓负向用例已改用未登记取值 丁", hasCorrected && !hasStale,
		fmt.Sprintf("hasDing=%v hasStaleBingNegative=%v", hasCorrected, hasStale))
}
