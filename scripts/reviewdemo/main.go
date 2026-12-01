// Command reviewdemo replays the quarterly review scenarios for
// gsb/batch54-go-app-notify-01 and prints the review materials:
// channel chain + receipt manifest, preference version freeze record,
// low-priority degradation conclusion, and failover/restore replay.
// It exits non-zero if any asserted behavior regresses.
package main

import (
	"errors"
	"fmt"
	"os"

	impl "gsb/batch54-go-app-notify-01"
)

var failures int

func check(name string, cond bool, detail ...any) {
	if cond {
		fmt.Printf("  [PASS] %s\n", name)
	} else {
		failures++
		fmt.Printf("  [FAIL] %s  %v\n", name, detail)
	}
}

func fatal(err error, what string) {
	if err != nil {
		fmt.Printf("  [FATAL] %s: %v\n", what, err)
		os.Exit(1)
	}
}

func header(title string) {
	fmt.Printf("\n======================================================================\n")
	fmt.Printf("== %s\n", title)
	fmt.Printf("======================================================================\n")
}

func receiptLine(r impl.DispatchReceipt) string {
	delivered := "未送达"
	if r.Delivered {
		delivered = "已送达"
	}
	return fmt.Sprintf("    - receipt=%s channel=%-8s kind=%-7s attempt=%d %s",
		r.ReceiptID, r.Channel, r.Kind, r.Attempt, delivered)
}

func printReceipts(plan impl.DispatchPlan) {
	fmt.Printf("  计划 %s（intent=%s recipient=%s priority=%s state=%s version=v%d degraded=%v failovers=%d duplicateTouches=%d）\n",
		plan.PlanID, plan.IntentID, plan.Recipient, plan.Priority, plan.State,
		plan.PreferenceVersion, plan.Degraded, plan.Failovers, plan.DuplicateTouches)
	fmt.Printf("  渠道链: primary=%s backups=%v devices=%v\n", plan.Primary, plan.Backups, deviceTokens(plan.Devices))
	if len(plan.Receipts) == 0 {
		fmt.Println("  回执清单: (无)")
	}
	for _, r := range plan.Receipts {
		fmt.Println("  回执清单:", receiptLine(r))
	}
}

func deviceTokens(devices []impl.DeviceToken) []string {
	out := make([]string, 0, len(devices))
	for _, d := range devices {
		out = append(out, fmt.Sprintf("%s(valid=%v)", d.Token, d.Valid))
	}
	return out
}

func registerBaseChannels(p *impl.NotifyDispatchPlanner) {
	fatal(p.RegisterChannel(impl.NotifyChannel{Name: "push", Class: impl.ChannelClassStandard, Available: true}), "register push")
	fatal(p.RegisterChannel(impl.NotifyChannel{Name: "sms", Class: impl.ChannelClassStandard, Available: true}), "register sms")
	fatal(p.RegisterChannel(impl.NotifyChannel{Name: "email", Class: impl.ChannelClassStandard, Available: true}), "register email")
	fatal(p.RegisterChannel(impl.NotifyChannel{Name: "safety", Class: impl.ChannelClassDedicatedHigh, Available: true}), "register safety")
	fatal(p.RegisterChannel(impl.NotifyChannel{Name: "mms", Class: impl.ChannelClassStandard, Available: false}), "register mms(unavailable)")
}

func main() {
	fmt.Println("批次 batch54-go-app-notify-01 · NotifyDispatchPlanner 评审复跑材料")
	fmt.Println("模块 gsb/batch54-go-app-notify-01 · 包 task · 仅标准库 + 实现包")

	// ------------------------------------------------------------------
	header("材料一 · 渠道登记校验与容量边界")
	reg := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 3, MaxBackupChannels: 2})
	check("空白名称 -> ErrInvalidChannel", errors.Is(reg.RegisterChannel(impl.NotifyChannel{Name: "  ", Class: impl.ChannelClassStandard}), impl.ErrInvalidChannel))
	check("非法类别 -> ErrInvalidChannel", errors.Is(reg.RegisterChannel(impl.NotifyChannel{Name: "fax", Class: "legacy"}), impl.ErrInvalidChannel))
	fatal(reg.RegisterChannel(impl.NotifyChannel{Name: "push", Class: impl.ChannelClassStandard, Available: true}), "reg push")
	check("重复名称 -> ErrChannelExists", errors.Is(reg.RegisterChannel(impl.NotifyChannel{Name: "push", Class: impl.ChannelClassStandard}), impl.ErrChannelExists))
	fatal(reg.RegisterChannel(impl.NotifyChannel{Name: "sms", Class: impl.ChannelClassStandard, Available: true}), "reg sms")
	check("超容量 -> ErrChannelLimit（上限 3，第 3 个不同名称被拒）",
		errors.Is(reg.RegisterChannel(impl.NotifyChannel{Name: "email", Class: impl.ChannelClassStandard}), impl.ErrChannelLimit))

	p := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	registerBaseChannels(p)
	fmt.Println("  渠道台账: push/standard/available, sms/standard/available, email/standard/available,")
	fmt.Println("            safety/dedicated_high/available（高优先级专用）, mms/standard/unavailable（规划剔除）")
	check("Config 回传限额", p.Config().MaxChannels == 8 && p.Config().MaxBackupChannels == 3)

	// ------------------------------------------------------------------
	header("材料二 · 偏好版本定格记录（变更不影响已规划计划）")
	freeze := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	registerBaseChannels(freeze)
	_, err := freeze.SetPreference(impl.Preference{
		Version: 1, Recipient: "user-review", Channels: []string{"push", "sms"},
		Devices: []impl.DeviceToken{{Token: "dev-a", Valid: true}, {Token: "dev-b", Valid: false}},
	})
	fatal(err, "set pref v1")
	_, err = freeze.CreateIntent("intent-freeze", "user-review", impl.PriorityNormal)
	fatal(err, "create intent-freeze")
	planV1, err := freeze.Plan("intent-freeze")
	fatal(err, "plan freeze v1")
	_, err = freeze.Confirm(planV1.PlanID)
	fatal(err, "confirm freeze v1")
	fmt.Printf("  定格记录: intent=intent-freeze plan=%s 规划时偏好版本=v%d 链=%s->%v devices=%v\n",
		planV1.PlanID, planV1.PreferenceVersion, planV1.Primary, planV1.Backups, deviceTokens(planV1.Devices))
	check("v1 计划定格版本=1 / 主 push / 备 [sms]", planV1.PreferenceVersion == 1 && planV1.Primary == "push" &&
		len(planV1.Backups) == 1 && planV1.Backups[0] == "sms")
	check("失效设备令牌在规划时剔除", len(planV1.Devices) == 1 && planV1.Devices[0].Token == "dev-a")

	_, err = freeze.SetPreference(impl.Preference{Version: 2, Recipient: "user-review", Channels: []string{"sms", "email"}})
	fatal(err, "set pref v2")
	locked, ok := freeze.GetPlan(planV1.PlanID)
	check("偏好升到 v2 后已确认计划链与版本不变", ok && locked.PreferenceVersion == 1 && locked.Primary == "push" &&
		len(locked.Backups) == 1 && locked.Backups[0] == "sms")

	_, err = freeze.CreateIntent("intent-new-version", "user-review", impl.PriorityNormal)
	fatal(err, "create intent-new")
	planV2, err := freeze.Plan("intent-new-version")
	fatal(err, "plan new version")
	fmt.Printf("  新计划记录: intent=intent-new-version plan=%s 规划时偏好版本=v%d 链=%s->%v\n",
		planV2.PlanID, planV2.PreferenceVersion, planV2.Primary, planV2.Backups)
	check("新计划采用最新偏好 v2 / 主 sms / 备 [email]", planV2.PreferenceVersion == 2 && planV2.Primary == "sms" &&
		len(planV2.Backups) == 1 && planV2.Backups[0] == "email")

	// 重复规划同一意图返回同一生效计划并标记 duplicate。
	replay, err := freeze.Plan("intent-freeze")
	fatal(err, "replan freeze")
	check("同一意图重复规划返回同一 PlanID 且标记 Duplicate", replay.PlanID == planV1.PlanID && replay.Duplicate)

	// ------------------------------------------------------------------
	header("材料三 · 低优先级降级结论（不得占用高优先级专用通道）")
	deg := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	fatal(deg.RegisterChannel(impl.NotifyChannel{Name: "safety", Class: impl.ChannelClassDedicatedHigh, Available: true}), "reg safety")
	fatal(deg.RegisterChannel(impl.NotifyChannel{Name: "sms", Class: impl.ChannelClassStandard, Available: true}), "reg sms")
	_, err = deg.SetPreference(impl.Preference{Version: 1, Recipient: "user-low", Channels: []string{"safety", "sms"}})
	fatal(err, "pref low")
	_, err = deg.CreateIntent("intent-low", "user-low", impl.PriorityLow)
	fatal(err, "intent low")
	low, err := deg.Plan("intent-low")
	fatal(err, "plan low")
	printReceipts(low)
	check("低优先级跳过 safety 专用通道，主渠道降级为 sms", low.Primary == "sms" && len(low.Backups) == 0)
	check("低优先级计划标记 Degraded=true", low.Degraded)
	fmt.Println("  结论: 低优先级候选中的 dedicated_high(safety) 被规划阶段跳过并标记降级，专用安全通道未被占用。")

	_, err = deg.CreateIntent("intent-normal", "user-low", impl.PriorityNormal)
	fatal(err, "intent normal")
	normal, err := deg.Plan("intent-normal")
	fatal(err, "plan normal")
	check("普通优先级同样不得选择专用通道", normal.Primary == "sms" && normal.Degraded)

	_, err = deg.CreateIntent("intent-high", "user-low", impl.PriorityHigh)
	fatal(err, "intent high")
	high, err := deg.Plan("intent-high")
	fatal(err, "plan high")
	check("高优先级可使用 safety 专用通道且不标记降级", high.Primary == "safety" && len(high.Backups) == 1 &&
		high.Backups[0] == "sms" && !high.Degraded)

	_, err = deg.SetPreference(impl.Preference{Version: 1, Recipient: "user-blocked", Channels: []string{"safety"}})
	fatal(err, "pref blocked")
	_, err = deg.CreateIntent("intent-low-blocked", "user-blocked", impl.PriorityLow)
	fatal(err, "intent low blocked")
	_, err = deg.Plan("intent-low-blocked")
	check("候选全部为专用通道时返回 ErrNoEligibleChannel，而非借道专用通道", errors.Is(err, impl.ErrNoEligibleChannel))
	fmt.Println("  结论: 全部候选被优先级策略跳过时规划失败 ErrNoEligibleChannel，不产生占用专用通道的计划。")

	// ------------------------------------------------------------------
	header("材料四 · 主渠道送达后禁止备用接管（消除“两条一样短信”）")
	once := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	registerBaseChannels(once)
	_, err = once.SetPreference(impl.Preference{Version: 1, Recipient: "user-dup", Channels: []string{"push", "sms"}})
	fatal(err, "pref dup")
	_, err = once.CreateIntent("intent-dup", "user-dup", impl.PriorityNormal)
	fatal(err, "intent dup")
	dupPlan, err := once.Plan("intent-dup")
	fatal(err, "plan dup")
	_, err = once.Confirm(dupPlan.PlanID)
	fatal(err, "confirm dup")
	primaryReceipt, err := once.Dispatch(dupPlan.PlanID)
	fatal(err, "dispatch dup")
	check("派发只写一条主渠道回执(push/primary/attempt=1)", primaryReceipt.Channel == "push" &&
		primaryReceipt.Kind == impl.ReceiptKindPrimary && primaryReceipt.Attempt == 1 && primaryReceipt.ReceiptID != "")
	deliveredPlan, err := once.RecordDelivery(dupPlan.PlanID, "push", "rcpt-primary-1")
	fatal(err, "record primary delivery")
	check("主渠道送达后计划进入 delivered", deliveredPlan.State == impl.PlanStateDelivered)
	_, err = once.Failover(dupPlan.PlanID, impl.FailoverEvidence{Reason: "timeout"})
	check("主渠道已有送达回执时接管返回 ErrPrimaryDelivered", errors.Is(err, impl.ErrPrimaryDelivered))
	afterDup := mustGet(once, dupPlan.PlanID)
	printReceipts(afterDup)
	check("被拒绝的接管不产生第二条触达记录（回执仍为 1 条）", afterDup.Failovers == 0 && len(afterDup.Receipts) == 1)
	fmt.Println("  结论: 同一份计划主渠道成功后不再触发备用渠道，接收人不会收到第二条相同短信。")

	// ------------------------------------------------------------------
	header("材料五 · 备用接管一次 + 证据对账 + 迟到回执（行为 9/10/11）")
	fo := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	registerBaseChannels(fo)
	_, err = fo.SetPreference(impl.Preference{Version: 1, Recipient: "user-fo", Channels: []string{"push", "sms", "email"}})
	fatal(err, "pref fo")

	// 5a. Evidence-first reconciliation: timeout but evidence says delivered.
	_, err = fo.CreateIntent("intent-evidence", "user-fo", impl.PriorityNormal)
	fatal(err, "intent evidence")
	evPlan, err := fo.Plan("intent-evidence")
	fatal(err, "plan evidence")
	_, err = fo.Confirm(evPlan.PlanID)
	fatal(err, "confirm evidence")
	_, err = fo.Dispatch(evPlan.PlanID)
	fatal(err, "dispatch evidence")
	_, err = fo.Failover(evPlan.PlanID, impl.FailoverEvidence{Reason: "primary timeout", PrimaryDelivered: true})
	check("超时但证据表明主渠道已送达 -> ErrPrimaryDelivered（以证据为准，不接管）", errors.Is(err, impl.ErrPrimaryDelivered))
	evAfter := mustGet(fo, evPlan.PlanID)
	check("证据对账拒绝后仍只有一条主渠道回执", len(evAfter.Receipts) == 1 && evAfter.Failovers == 0)

	// 5b. Real takeover once.
	_, err = fo.CreateIntent("intent-failover", "user-fo", impl.PriorityNormal)
	fatal(err, "intent failover")
	foPlan, err := fo.Plan("intent-failover")
	fatal(err, "plan failover")
	_, err = fo.Confirm(foPlan.PlanID)
	fatal(err, "confirm failover")
	_, err = fo.Dispatch(foPlan.PlanID)
	fatal(err, "dispatch failover")
	backupReceipt, err := fo.Failover(foPlan.PlanID, impl.FailoverEvidence{Reason: "primary timeout"})
	fatal(err, "failover")
	check("接管走第一个备用 sms / backup / attempt=2", backupReceipt.Channel == "sms" &&
		backupReceipt.Kind == impl.ReceiptKindBackup && backupReceipt.Attempt == 2)
	taken := mustGet(fo, foPlan.PlanID)
	check("接管后状态 taken_over 且 Failovers=1、回执 2 条", taken.State == impl.PlanStateTakenOver &&
		taken.Failovers == 1 && len(taken.Receipts) == 2)
	_, err = fo.Failover(foPlan.PlanID, impl.FailoverEvidence{Reason: "backup timeout"})
	check("第二次接管 -> ErrFailoverExhausted（只接管一次）", errors.Is(err, impl.ErrFailoverExhausted))

	// 5c. Late primary success after takeover.
	latePlan, err := fo.RecordDelivery(foPlan.PlanID, "push", "late-push-rcpt")
	fatal(err, "late primary delivery")
	printReceipts(latePlan)
	check("迟到主渠道成功：标记 Duplicate 且 DuplicateTouches=1", latePlan.Duplicate && latePlan.DuplicateTouches == 1)
	check("保留两条回执（主+备），不新增第三条", len(latePlan.Receipts) == 2)
	check("不把计划改回 dispatched", latePlan.State != impl.PlanStateDispatched)
	check("主回执记账为迟到送达号 late-push-rcpt", latePlan.Receipts[0].Channel == "push" &&
		latePlan.Receipts[0].Delivered && latePlan.Receipts[0].ReceiptID == "late-push-rcpt")
	_, err = fo.RecordDelivery(foPlan.PlanID, "push", "late-push-rcpt")
	check("相同回执号重复记账 -> ErrReceiptConflict", errors.Is(err, impl.ErrReceiptConflict))
	afterLate := mustGet(fo, foPlan.PlanID)
	check("冲突后回执仍为 2 条、接管次数仍为 1（不重复记账）", len(afterLate.Receipts) == 2 && afterLate.Failovers == 1)
	fmt.Println("  结论: 超时歧义以证据/回执对账；接管仅一次；接管后主渠道迟到成功记为重复触达，")
	fmt.Println("        两条回执全部保留，结算以首次送达为准，状态不回退到 dispatched。")

	// 5d. No backup available.
	noBk := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	fatal(noBk.RegisterChannel(impl.NotifyChannel{Name: "push", Class: impl.ChannelClassStandard, Available: true}), "reg push nb")
	_, err = noBk.SetPreference(impl.Preference{Version: 1, Recipient: "u", Channels: []string{"push"}})
	fatal(err, "pref nb")
	_, err = noBk.CreateIntent("i", "u", impl.PriorityNormal)
	fatal(err, "intent nb")
	nbPlan := mustPlanValue(noBk, "i")
	_, err = noBk.Confirm(nbPlan.PlanID)
	fatal(err, "confirm nb")
	_, err = noBk.Dispatch(nbPlan.PlanID)
	fatal(err, "dispatch nb")
	_, err = noBk.Failover(nbPlan.PlanID, impl.FailoverEvidence{Reason: "timeout"})
	check("无可用备用 -> ErrNoBackupChannel 且状态不变", errors.Is(err, impl.ErrNoBackupChannel) &&
		mustGet(noBk, nbPlan.PlanID).State == impl.PlanStateDispatched)

	// ------------------------------------------------------------------
	header("材料六 · 多设备令牌部分失效重排（行为 12）")
	dev := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	registerBaseChannels(dev)
	_, err = dev.SetPreference(impl.Preference{
		Version: 1, Recipient: "user-dev", Channels: []string{"push", "sms"},
		Devices: []impl.DeviceToken{{Token: "d1", Valid: true}, {Token: "d2", Valid: false}, {Token: "d3", Valid: true}},
	})
	fatal(err, "pref dev v1")
	_, err = dev.CreateIntent("intent-dev", "user-dev", impl.PriorityNormal)
	fatal(err, "intent dev")
	devPlan, err := dev.Plan("intent-dev")
	fatal(err, "plan dev")
	fmt.Printf("  有效令牌重排结果: %v（原始 d1有效/d2失效/d3有效）\n", deviceTokens(devPlan.Devices))
	check("计划只保留有效令牌并保持顺序 [d1 d3]", len(devPlan.Devices) == 2 &&
		devPlan.Devices[0].Token == "d1" && devPlan.Devices[1].Token == "d3")
	_, err = dev.SetPreference(impl.Preference{
		Version: 2, Recipient: "user-dev", Channels: []string{"push"},
		Devices: []impl.DeviceToken{{Token: "bad1", Valid: false}, {Token: "bad2", Valid: false}},
	})
	fatal(err, "pref dev v2")
	_, err = dev.CreateIntent("intent-dev-allbad", "user-dev", impl.PriorityNormal)
	fatal(err, "intent dev allbad")
	allBad, err := dev.Plan("intent-dev-allbad")
	fatal(err, "plan allbad")
	check("令牌全失效时设备列表为空但渠道链仍在", len(allBad.Devices) == 0 && allBad.Primary == "push")
	_, err = dev.Confirm(allBad.PlanID)
	fatal(err, "confirm allbad")
	devReceipt, err := dev.Dispatch(allBad.PlanID)
	fatal(err, "dispatch allbad")
	check("设备全失效仍可按渠道链派发主渠道", devReceipt.Channel == "push")

	// ------------------------------------------------------------------
	header("材料七 · 快照导出与恢复复跑（渠道/偏好/计划/回执不变）")
	data, err := fo.Snapshot()
	fatal(err, "snapshot fo")
	fmt.Printf("  快照字节数: %d（含渠道、偏好版本、意图、计划与全部回执、回执去重表）\n", len(data))
	restored := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	fatal(restored.Restore(data), "restore")
	restoredPlan, ok := restored.GetPlan(foPlan.PlanID)
	check("恢复后接管计划存在且状态 taken_over", ok && restoredPlan.State == impl.PlanStateTakenOver)
	check("恢复后渠道链不变 push -> [sms email]", restoredPlan.Primary == "push" &&
		len(restoredPlan.Backups) == 2 && restoredPlan.Backups[0] == "sms" && restoredPlan.Backups[1] == "email")
	check("恢复后偏好版本定格仍为 v1", restoredPlan.PreferenceVersion == 1)
	check("恢复后回执清单与条数不变（2 条，含迟到主回执）", len(restoredPlan.Receipts) == 2 &&
		restoredPlan.Receipts[0].ReceiptID == "late-push-rcpt" && restoredPlan.Receipts[0].Delivered &&
		restoredPlan.Receipts[1].Channel == "sms")
	check("恢复后接管计数不变 Failovers=1", restoredPlan.Failovers == 1 && restoredPlan.Duplicate && restoredPlan.DuplicateTouches == 1)
	restoredPref, ok := restored.PreferenceFor("user-fo")
	check("恢复后偏好可读且为 v1 三渠道", ok && restoredPref.Version == 1 && len(restoredPref.Channels) == 3)
	_, err = restored.Failover(foPlan.PlanID, impl.FailoverEvidence{Reason: "after restore"})
	check("恢复后再次接管仍被 ErrFailoverExhausted 拒绝", errors.Is(err, impl.ErrFailoverExhausted))
	replayAfterRestore, err := restored.Plan("intent-failover")
	fatal(err, "plan after restore")
	check("恢复后按意图规划仍返回同一生效计划并标记重复", replayAfterRestore.PlanID == foPlan.PlanID && replayAfterRestore.Duplicate)

	beforeMalformed := mustGet(restored, foPlan.PlanID).State
	err = restored.Restore([]byte(`{"plans":[{"plan_id":`))
	check("损坏载荷返回 ErrBadSnapshot", errors.Is(err, impl.ErrBadSnapshot))
	afterMalformed, ok := restored.GetPlan(foPlan.PlanID)
	check("损坏恢复不破坏既有状态（原子恢复）", ok && afterMalformed.State == beforeMalformed)

	// 抑制链路复跑。
	sup := impl.NewNotifyDispatchPlanner(impl.NotifyConfig{MaxChannels: 8, MaxBackupChannels: 3})
	registerBaseChannels(sup)
	_, err = sup.SetPreference(impl.Preference{Version: 1, Recipient: "u-sup", Channels: []string{"push", "sms"}})
	fatal(err, "pref sup")
	_, err = sup.CreateIntent("i-sup", "u-sup", impl.PriorityNormal)
	fatal(err, "intent sup")
	supPlan, err := sup.Plan("i-sup")
	fatal(err, "plan sup")
	_, err = sup.Confirm(supPlan.PlanID)
	fatal(err, "confirm sup")
	suppressed, err := sup.MarkSuppressed(supPlan.PlanID, "评审静默时段")
	fatal(err, "suppress")
	check("已确认计划可抑制且记录原因", suppressed.State == impl.PlanStateSuppressed && suppressed.SuppressReason == "评审静默时段")
	_, err = sup.Dispatch(supPlan.PlanID)
	check("抑制后派发返回 ErrPlanSuppressed", errors.Is(err, impl.ErrPlanSuppressed))
	_, err = sup.Confirm(supPlan.PlanID)
	check("抑制态再次确认返回 ErrStateConflict", errors.Is(err, impl.ErrStateConflict))

	header("复跑结论")
	if failures == 0 {
		fmt.Println("REVIEW_DEMO_RESULT: PASS — 全部评审场景断言通过（渠道链/回执/版本定格/降级/接管对账/设备重排/快照恢复）。")
		os.Exit(0)
	}
	fmt.Printf("REVIEW_DEMO_RESULT: FAIL — %d 项断言失败。\n", failures)
	os.Exit(1)
}

func mustGet(p *impl.NotifyDispatchPlanner, planID string) impl.DispatchPlan {
	plan, ok := p.GetPlan(planID)
	if !ok {
		fmt.Printf("  [FATAL] plan %s not found\n", planID)
		os.Exit(1)
	}
	return plan
}

func mustPlanValue(p *impl.NotifyDispatchPlanner, intentID string) impl.DispatchPlan {
	plan, err := p.Plan(intentID)
	if err != nil {
		fmt.Printf("  [FATAL] Plan(%s): %v\n", intentID, err)
		os.Exit(1)
	}
	return plan
}
