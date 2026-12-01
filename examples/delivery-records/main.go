package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	task "gsb/batch54-go-app-job-01"
)

func main() {
	part := "all"
	if len(os.Args) > 1 {
		part = os.Args[1]
	}

	switch part {
	case "export":
		exportComparison()
	case "invalidation":
		invalidationRun()
	case "duplicate":
		duplicateBoundary()
	default:
		exportComparison()
		invalidationRun()
		duplicateBoundary()
	}
}

func mustOK(err error) {
	if err != nil {
		panic(err)
	}
}

func register(g *task.JobDependencyGeneration, id string) {
	_, err := g.RegisterNode(id)
	mustOK(err)
}

func addDependency(g *task.JobDependencyGeneration, nodeID, upstreamID string) {
	mustOK(g.AddDependency(nodeID, upstreamID))
}

func submitOutput(g *task.JobDependencyGeneration, id, fingerprint string) task.OutputGeneration {
	generation, err := g.SubmitOutput(id, fingerprint)
	mustOK(err)
	return generation
}

func start(g *task.JobDependencyGeneration, id string) task.RunTicket {
	ticket, err := g.StartNode(id)
	mustOK(err)
	return ticket
}

func submitResult(g *task.JobDependencyGeneration, id, runID, fingerprint string) task.OutputGeneration {
	generation, err := g.SubmitResult(id, runID, fingerprint)
	mustOK(err)
	return generation
}

func printSnapshot(label string, data []byte) {
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, data, "", "  "); err != nil {
		fmt.Printf("%s (raw): %s\n", label, string(data))
		return
	}
	fmt.Printf("\n%s\n%s\n", label, formatted.String())
}

func inputSummary(node task.DependencyNode) string {
	keys := make([]string, 0, len(node.DependsOn))
	for upstreamID := range node.DependsOn {
		keys = append(keys, upstreamID)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, upstreamID := range keys {
		parts = append(parts, fmt.Sprintf("%s:%d", upstreamID, node.DependsOn[upstreamID]))
	}
	return strings.Join(parts, ",")
}

func nodeLine(g *task.JobDependencyGeneration, id string) string {
	node, ok := g.Node(id)
	if !ok {
		return id + ":missing"
	}
	return fmt.Sprintf(
		"%-18s state=%-8s gen=%d fingerprint=%-28q invalid=%-5t run=%-10q inputs=[%s]",
		id, node.State, node.Generation, node.Fingerprint, node.Invalid, node.RunID, inputSummary(node),
	)
}

func printNodes(g *task.JobDependencyGeneration, ids ...string) {
	for _, id := range ids {
		fmt.Println("  " + nodeLine(g, id))
	}
}

func printGenerations(g *task.JobDependencyGeneration, id string) {
	for _, generation := range g.Generations(id) {
		fmt.Printf(
			"  generation node=%s number=%d seq=%d fingerprint=%q state=%s duplicate=%t\n",
			generation.NodeID, generation.Number, generation.SubmitSeq, generation.Fingerprint,
			generation.State, generation.Duplicate,
		)
	}
}

func exportComparison() {
	fmt.Println("======================================================================")
	fmt.Println("PART 1 依赖图与代际导出对照记录")
	fmt.Println("场景：settlement-source -> card-direct -> monthly-summary")
	fmt.Println("======================================================================")

	g := task.NewJobDependencyGeneration(task.GraphConfig{MaxNodes: 16})
	ids := []string{"settlement-source", "card-direct", "monthly-summary"}
	for _, id := range ids {
		register(g, id)
	}
	addDependency(g, "card-direct", "settlement-source")
	addDependency(g, "monthly-summary", "card-direct")

	submitOutput(g, "settlement-source", "settlement-2026-11-v1")
	cardRun := start(g, "card-direct")
	submitResult(g, "card-direct", cardRun.RunID, "card-numbers-v1")
	summaryRun := start(g, "monthly-summary")
	submitResult(g, "monthly-summary", summaryRun.RunID, "summary-report-v1")

	beforeNodes := make(map[string]task.DependencyNode, len(ids))
	beforeGenerations := make(map[string][]task.OutputGeneration, len(ids))
	for _, id := range ids {
		beforeNodes[id], _ = g.Node(id)
		beforeGenerations[id] = g.Generations(id)
	}
	beforeSnapshot, err := g.Snapshot()
	mustOK(err)

	fmt.Println("\n[BEFORE] 正常结算口径导出")
	printNodes(g, ids...)
	for _, id := range ids {
		printGenerations(g, id)
	}
	printSnapshot("BEFORE_SNAPSHOT_JSON", beforeSnapshot)

	submitOutput(g, "settlement-source", "settlement-2026-11-rerun-v2")
	rerunCard := start(g, "card-direct")
	submitResult(g, "card-direct", rerunCard.RunID, "card-numbers-rerun-v2")
	rerunSummary := start(g, "monthly-summary")
	submitResult(g, "monthly-summary", rerunSummary.RunID, "summary-report-rerun-v2")

	afterSnapshot, err := g.Snapshot()
	mustOK(err)
	fmt.Println("\n[AFTER] 补跑后全链路口径导出")
	printNodes(g, ids...)
	for _, id := range ids {
		printGenerations(g, id)
	}
	printSnapshot("AFTER_SNAPSHOT_JSON", afterSnapshot)

	restored := task.NewJobDependencyGeneration(task.GraphConfig{MaxNodes: 16})
	mustOK(restored.Restore(afterSnapshot))
	restoredSnapshot, err := restored.Snapshot()
	mustOK(err)
	fmt.Println("\n[RESTORE] 从 AFTER 快照恢复到全新图实例")
	fmt.Printf("restore_snapshot_byte_equal=%t\n", bytes.Equal(afterSnapshot, restoredSnapshot))
	printNodes(restored, ids...)
	for _, id := range ids {
		printGenerations(restored, id)
	}
	restoredCount, err := restored.PropagateInvalidation("settlement-source")
	mustOK(err)
	fmt.Printf("restored_transitive_propagation_count=%d ready=%v\n", restoredCount, restored.ReadyNodes())

	fmt.Println("\n[COMPARISON] 字段对照")
	for _, id := range ids {
		before := beforeNodes[id]
		after, _ := g.Node(id)
		fmt.Printf("- %s: generation %d -> %d; fingerprint %q -> %q; state %s -> %s; history %d -> %d\n",
			id, before.Generation, after.Generation, before.Fingerprint, after.Fingerprint,
			before.State, after.State, len(beforeGenerations[id]), len(g.Generations(id)))
	}
	fmt.Println("结论：快照同时包含边、当前代际、全部历史代际与运行状态；恢复后不会回落到初始代际。")
}

func invalidationRun() {
	fmt.Println("\n======================================================================")
	fmt.Println("PART 2 失效传播运行输出")
	fmt.Println("链路：source -> direct-card -> monthly-summary -> second-hop-ledger")
	fmt.Println("======================================================================")

	g := task.NewJobDependencyGeneration(task.GraphConfig{MaxNodes: 16})
	ids := []string{"source", "direct-card", "monthly-summary", "second-hop-ledger"}
	for _, id := range ids {
		register(g, id)
	}
	addDependency(g, "direct-card", "source")
	addDependency(g, "monthly-summary", "direct-card")
	addDependency(g, "second-hop-ledger", "monthly-summary")

	count, err := g.PropagateInvalidation("source")
	mustOK(err)
	fmt.Printf("\nstep 1 PropagateInvalidation(source) before source output: count=%d\n", count)
	printNodes(g, ids...)
	fmt.Printf("ready=%v\n", g.ReadyNodes())

	submitOutput(g, "source", "source-v1")
	fmt.Println("\nstep 2 SubmitOutput(source, source-v1) atomically propagates")
	printNodes(g, ids...)
	fmt.Printf("ready=%v\n", g.ReadyNodes())

	directRun := start(g, "direct-card")
	submitResult(g, "direct-card", directRun.RunID, "direct-v1")
	fmt.Println("\nstep 3 direct-card result committed")
	printNodes(g, ids...)
	fmt.Printf("ready=%v\n", g.ReadyNodes())

	summaryRun := start(g, "monthly-summary")
	submitResult(g, "monthly-summary", summaryRun.RunID, "summary-v1")
	fmt.Println("\nstep 4 monthly-summary result committed")
	printNodes(g, ids...)
	fmt.Printf("ready=%v\n", g.ReadyNodes())

	ledgerRun := start(g, "second-hop-ledger")
	submitResult(g, "second-hop-ledger", ledgerRun.RunID, "ledger-v1")
	fmt.Println("\nstep 5 second-hop-ledger result committed")
	printNodes(g, ids...)
	fmt.Printf("ready=%v\n", g.ReadyNodes())

	count, err = g.PropagateInvalidation("source")
	mustOK(err)
	fmt.Printf("\nstep 6 manual PropagateInvalidation(source): count=%d\n", count)
	printNodes(g, ids...)
	fmt.Printf("ready=%v\n", g.ReadyNodes())

	count, err = g.PropagateInvalidation("source")
	mustOK(err)
	fmt.Printf("\nstep 7 repeated PropagateInvalidation(source): count=%d\n", count)
	printNodes(g, ids...)
	fmt.Printf("ready=%v\n", g.ReadyNodes())

	diamond := task.NewJobDependencyGeneration(task.GraphConfig{MaxNodes: 8})
	for _, id := range []string{"d-source", "d-left", "d-right", "d-sink"} {
		register(diamond, id)
	}
	addDependency(diamond, "d-left", "d-source")
	addDependency(diamond, "d-right", "d-source")
	addDependency(diamond, "d-sink", "d-left")
	addDependency(diamond, "d-sink", "d-right")
	firstCount, _ := diamond.PropagateInvalidation("d-source")
	secondCount, _ := diamond.PropagateInvalidation("d-source")
	fmt.Printf("\nstep 8 diamond traversal: first count=%d (unique sink once), repeat count=%d; sink state=%s\n",
		firstCount, secondCount, mustNodeState(diamond, "d-sink"))
}

func duplicateBoundary() {
	fmt.Println("\n======================================================================")
	fmt.Println("PART 3 相同指纹提交边界口径")
	fmt.Println("场景 A：下游运行中，上游重复提交相同指纹")
	fmt.Println("======================================================================")

	g := task.NewJobDependencyGeneration(task.GraphConfig{MaxNodes: 8})
	register(g, "upstream")
	register(g, "downstream")
	addDependency(g, "downstream", "upstream")
	first := submitOutput(g, "upstream", "settlement-fingerprint-v1")
	fmt.Printf("first upstream output: number=%d seq=%d duplicate=%t state=%s\n",
		first.Number, first.SubmitSeq, first.Duplicate, first.State)

	ticket := start(g, "downstream")
	fmt.Printf("downstream started: run=%s baseGeneration=%d inputs=%v\n",
		ticket.RunID, ticket.BaseGeneration, ticket.DependsOn)

	duplicate := submitOutput(g, "upstream", "settlement-fingerprint-v1")
	fmt.Printf("same-fingerprint submit: number=%d seq=%d duplicate=%t state=%s\n",
		duplicate.Number, duplicate.SubmitSeq, duplicate.Duplicate, duplicate.State)
	fmt.Println("downstream after duplicate: " + nodeLine(g, "downstream"))
	fmt.Printf("ready=%v (running downstream excluded)\n", g.ReadyNodes())

	result := submitResult(g, "downstream", ticket.RunID, "report-numbers-v1")
	fmt.Printf("running downstream result accepted: number=%d fingerprint=%q state=%s\n",
		result.Number, result.Fingerprint, result.State)
	fmt.Println("downstream after result: " + nodeLine(g, "downstream"))

	fmt.Println("\n场景 B：上游指纹变化，在跑结果必须按输入代际作废")
	changed := task.NewJobDependencyGeneration(task.GraphConfig{MaxNodes: 8})
	register(changed, "upstream")
	register(changed, "downstream")
	addDependency(changed, "downstream", "upstream")
	submitOutput(changed, "upstream", "fingerprint-v1")
	oldTicket := start(changed, "downstream")
	submitOutput(changed, "upstream", "fingerprint-v2")
	fmt.Printf("old ticket inputs=%v; current upstream generation=%d\n",
		oldTicket.DependsOn, mustNodeGeneration(changed, "upstream"))
	_, err := changed.SubmitResult("downstream", oldTicket.RunID, "late-result")
	fmt.Printf("late SubmitResult error: %v; errors.Is(ErrGenerationChanged)=%t\n",
		err, errors.Is(err, task.ErrGenerationChanged))
	fmt.Println("downstream after rejection: " + nodeLine(changed, "downstream"))
	retry := start(changed, "downstream")
	fmt.Printf("retry ticket: run=%s inputs=%v (run id changed=%t)\n",
		retry.RunID, retry.DependsOn, retry.RunID != oldTicket.RunID)

	fmt.Println("\n口径：相同指纹是幂等重复提交，不新增代际、不推进 SubmitSeq、不传播失效；")
	fmt.Println("只有指纹变化才形成新代际并传播，运行实例仅在启动输入代际变化时作废。")
}

func mustNodeState(g *task.JobDependencyGeneration, id string) string {
	node, ok := g.Node(id)
	if !ok {
		return "missing"
	}
	return node.State
}

func mustNodeGeneration(g *task.JobDependencyGeneration, id string) int {
	node, ok := g.Node(id)
	if !ok {
		return -1
	}
	return node.Generation
}
