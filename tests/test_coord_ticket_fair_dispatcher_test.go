package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-06"
)

var dispatchBaseTime = time.Date(2026, 4, 6, 9, 0, 0, 0, time.UTC)

func newDispatcher() *impl.CoordTicketFairDispatcher {
	return impl.NewCoordTicketFairDispatcher(impl.DispatchConfig{
		MaxTeams:       5,
		MaxOpenTickets: 20,
	})
}

func registerTeam(t *testing.T, d *impl.CoordTicketFairDispatcher, id string, skills []string, capacity int) impl.Team {
	t.Helper()
	team, err := d.RegisterTeam(impl.TeamSpec{TeamID: id, Skills: skills, Capacity: capacity})
	if err != nil {
		t.Fatalf("RegisterTeam(%q) failed: %v", id, err)
	}
	return team
}

func submitTicket(t *testing.T, d *impl.CoordTicketFairDispatcher, id, skill string, priority int) impl.Ticket {
	t.Helper()
	ticket, err := d.SubmitTicket(id, skill, priority)
	if err != nil {
		t.Fatalf("SubmitTicket(%q) failed: %v", id, err)
	}
	return ticket
}

func dispatchTicket(t *testing.T, d *impl.CoordTicketFairDispatcher, id string) impl.Assignment {
	t.Helper()
	assignment, err := d.DispatchTicket(id)
	if err != nil {
		t.Fatalf("DispatchTicket(%q) failed: %v", id, err)
	}
	return assignment
}

func TestRegisterTeamValidationAndDuplicate(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)

	if _, err := d.RegisterTeam(impl.TeamSpec{TeamID: "  ", Skills: []string{"db"}, Capacity: 1}); !errors.Is(err, impl.ErrInvalidTeamID) {
		t.Fatalf("blank team id error = %v, want ErrInvalidTeamID", err)
	}
	if _, err := d.RegisterTeam(impl.TeamSpec{TeamID: "team-a", Capacity: 1}); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("team without skills error = %v, want ErrInvalidSkill", err)
	}
	if _, err := d.RegisterTeam(impl.TeamSpec{TeamID: "team-a", Skills: []string{"db"}, Capacity: 0}); !errors.Is(err, impl.ErrInvalidCapacity) {
		t.Fatalf("zero capacity error = %v, want ErrInvalidCapacity", err)
	}

	team := registerTeam(t, d, "team-a", []string{"db"}, 2)
	if team.State != impl.TeamStateNormal || team.OpenCount != 0 || team.Capacity != 2 {
		t.Fatalf("new team = %+v, want normal with zero load and capacity 2", team)
	}
	if _, ok := d.TeamState("team-a"); !ok {
		t.Fatal("TeamState(team-a) not found")
	}
	if _, err := d.RegisterTeam(impl.TeamSpec{TeamID: "team-a", Skills: []string{"db"}, Capacity: 2}); !errors.Is(err, impl.ErrTeamExists) {
		t.Fatalf("duplicate team error = %v, want ErrTeamExists", err)
	}
	if got := len(d.Teams()); got != 1 {
		t.Fatalf("Teams() = %d, want 1", got)
	}
}

func TestSubmitTicketValidationAndPool(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)

	if _, err := d.SubmitTicket("  ", "db", 1); !errors.Is(err, impl.ErrInvalidTicketID) {
		t.Fatalf("blank ticket id error = %v, want ErrInvalidTicketID", err)
	}
	if _, err := d.SubmitTicket("T-1", "  ", 1); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("blank skill error = %v, want ErrInvalidSkill", err)
	}
	if _, err := d.SubmitTicket("T-1", "db", 0); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("zero priority error = %v, want ErrInvalidPriority", err)
	}
	if _, err := d.SubmitTicket("T-1", "db", 4); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("priority above range error = %v, want ErrInvalidPriority", err)
	}

	ticket := submitTicket(t, d, "T-1", "db", 2)
	if ticket.State != impl.TicketStatePending {
		t.Fatalf("new ticket state = %q, want %q", ticket.State, impl.TicketStatePending)
	}
	if ticket.TeamID != "" || ticket.AssignSeq != 0 {
		t.Fatalf("new ticket assignment fields = %+v, want unassigned", ticket)
	}
	if got := len(d.PendingTickets()); got != 1 {
		t.Fatalf("PendingTickets = %d, want 1", got)
	}
	if _, err := d.SubmitTicket("T-1", "db", 2); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate ticket error = %v, want ErrTicketExists", err)
	}
}

func TestDispatchNextPrefersHigherPriority(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 5)
	submitTicket(t, d, "T-low", "db", 1)
	d.SetNow(dispatchBaseTime.Add(time.Minute))
	submitTicket(t, d, "T-high", "db", 3)

	first, err := d.DispatchNext()
	if err != nil {
		t.Fatalf("DispatchNext failed: %v", err)
	}
	if first.TicketID != "T-high" {
		t.Fatalf("first dispatched ticket = %q, want T-high", first.TicketID)
	}
	if first.Seq != 1 || first.State != impl.AssignmentStateActive {
		t.Fatalf("first assignment = %+v, want active seq 1", first)
	}
	if ticket, ok := d.TicketState("T-high"); !ok || ticket.State != impl.TicketStateAssigned || ticket.AssignSeq != 1 {
		t.Fatalf("T-high state = %+v, want assigned with seq 1", ticket)
	}

	second, err := d.DispatchNext()
	if err != nil {
		t.Fatalf("second DispatchNext failed: %v", err)
	}
	if second.TicketID != "T-low" {
		t.Fatalf("second dispatched ticket = %q, want T-low", second.TicketID)
	}
	if _, err := d.DispatchNext(); !errors.Is(err, impl.ErrNoPendingTickets) {
		t.Fatalf("DispatchNext on empty pool error = %v, want ErrNoPendingTickets", err)
	}
}

func TestDispatchChoosesLeastLoadedTeam(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 5)
	registerTeam(t, d, "team-b", []string{"db"}, 5)

	submitTicket(t, d, "T-1", "db", 1)
	if got := dispatchTicket(t, d, "T-1").TeamID; got != "team-a" {
		t.Fatalf("first assignment team = %q, want team-a by id tie-break", got)
	}
	submitTicket(t, d, "T-2", "db", 1)
	if got := dispatchTicket(t, d, "T-2").TeamID; got != "team-b" {
		t.Fatalf("second assignment team = %q, want team-b with lower load", got)
	}
	submitTicket(t, d, "T-3", "db", 1)
	if got := dispatchTicket(t, d, "T-3").TeamID; got != "team-a" {
		t.Fatalf("third assignment team = %q, want team-a by id tie-break", got)
	}

	teamA, ok := d.TeamState("team-a")
	if !ok || teamA.OpenCount != 2 {
		t.Fatalf("team-a = %+v, want open count 2", teamA)
	}
	teamB, ok := d.TeamState("team-b")
	if !ok || teamB.OpenCount != 1 {
		t.Fatalf("team-b = %+v, want open count 1", teamB)
	}
}

func TestDispatchTicketIsIdempotent(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 2)
	submitTicket(t, d, "T-1", "db", 2)

	first := dispatchTicket(t, d, "T-1")
	second := dispatchTicket(t, d, "T-1")
	if second.AssignmentID != first.AssignmentID || second.Seq != first.Seq {
		t.Fatalf("second dispatch = %+v, want same assignment %+v", second, first)
	}
	if team, ok := d.TeamState("team-a"); !ok || team.OpenCount != 1 {
		t.Fatalf("team after repeated dispatch = %+v, want open count 1", team)
	}
	if got := len(d.Assignments("team-a")); got != 1 {
		t.Fatalf("assignment count = %d, want 1", got)
	}

	if _, err := d.StartWork("T-1"); err != nil {
		t.Fatalf("StartWork failed: %v", err)
	}
	third := dispatchTicket(t, d, "T-1")
	if third.AssignmentID != first.AssignmentID {
		t.Fatalf("dispatch while processing = %+v, want existing assignment %+v", third, first)
	}
	if ticket, ok := d.TicketState("T-1"); !ok || ticket.State != impl.TicketStateProcessing {
		t.Fatalf("ticket after idempotent dispatch = %+v, want processing", ticket)
	}
}

func TestDispatchWithoutEligibleTeam(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-web", []string{"web"}, 5)
	submitTicket(t, d, "T-1", "db", 2)

	if _, err := d.DispatchNext(); !errors.Is(err, impl.ErrNoEligibleTeam) {
		t.Fatalf("DispatchNext without matching skill error = %v, want ErrNoEligibleTeam", err)
	}
	if _, err := d.DispatchTicket("T-1"); !errors.Is(err, impl.ErrNoEligibleTeam) {
		t.Fatalf("DispatchTicket without matching skill error = %v, want ErrNoEligibleTeam", err)
	}
	if ticket, ok := d.TicketState("T-1"); !ok || ticket.State != impl.TicketStatePending {
		t.Fatalf("ticket after failed dispatch = %+v, want pending", ticket)
	}

	registerTeam(t, d, "team-db", []string{"db"}, 5)
	assignment := dispatchTicket(t, d, "T-1")
	if assignment.TeamID != "team-db" {
		t.Fatalf("assignment team = %q, want team-db", assignment.TeamID)
	}
}

func TestTeamIsolationAtCapacity(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 1)
	submitTicket(t, d, "T-1", "db", 2)
	submitTicket(t, d, "T-2", "db", 3)

	if got := dispatchTicket(t, d, "T-1").TeamID; got != "team-a" {
		t.Fatalf("T-1 team = %q, want team-a", got)
	}
	team, ok := d.TeamState("team-a")
	if !ok || team.OpenCount != 1 || team.State != impl.TeamStateIsolated {
		t.Fatalf("team at capacity = %+v, want isolated with one open ticket", team)
	}
	if _, err := d.DispatchNext(); !errors.Is(err, impl.ErrNoEligibleTeam) {
		t.Fatalf("DispatchNext for isolated team error = %v, want ErrNoEligibleTeam", err)
	}
	if _, err := d.DispatchTicket("T-2"); !errors.Is(err, impl.ErrNoEligibleTeam) {
		t.Fatalf("DispatchTicket for isolated team error = %v, want ErrNoEligibleTeam", err)
	}
	if ticket, ok := d.TicketState("T-2"); !ok || ticket.State != impl.TicketStatePending {
		t.Fatalf("T-2 after rejected dispatch = %+v, want pending", ticket)
	}
}

func TestResolveLiftsIsolation(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 1)
	submitTicket(t, d, "T-1", "db", 1)
	submitTicket(t, d, "T-2", "db", 2)
	dispatchTicket(t, d, "T-1")

	resolved, err := d.ResolveTicket("T-1", "配置已修复")
	if err != nil {
		t.Fatalf("ResolveTicket failed: %v", err)
	}
	if resolved.State != impl.TicketStateResolved || resolved.Conclusion != "配置已修复" {
		t.Fatalf("resolved ticket = %+v, want resolved with conclusion", resolved)
	}
	team, ok := d.TeamState("team-a")
	if !ok || team.OpenCount != 0 || team.State != impl.TeamStateNormal {
		t.Fatalf("team after resolution = %+v, want normal with zero load", team)
	}
	assignment := dispatchTicket(t, d, "T-2")
	if assignment.TeamID != "team-a" {
		t.Fatalf("T-2 assignment team = %q, want team-a", assignment.TeamID)
	}
}

func TestStartWorkStateTransitions(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 3)
	submitTicket(t, d, "T-1", "db", 2)

	if _, err := d.StartWork("T-1"); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("StartWork on pending ticket error = %v, want ErrTicketState", err)
	}
	dispatchTicket(t, d, "T-1")
	ticket, err := d.StartWork("T-1")
	if err != nil {
		t.Fatalf("StartWork failed: %v", err)
	}
	if ticket.State != impl.TicketStateProcessing {
		t.Fatalf("ticket state = %q, want %q", ticket.State, impl.TicketStateProcessing)
	}
	if _, err := d.StartWork("T-1"); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("repeated StartWork error = %v, want ErrTicketState", err)
	}
	if team, ok := d.TeamState("team-a"); !ok || team.OpenCount != 1 {
		t.Fatalf("team load after repeated StartWork = %+v, want 1", team)
	}
}

func TestTransferMovesAssignmentAndLoad(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 5)
	registerTeam(t, d, "team-b", []string{"db"}, 5)
	registerTeam(t, d, "team-web", []string{"web"}, 5)
	submitTicket(t, d, "T-1", "db", 2)
	first := dispatchTicket(t, d, "T-1")
	if _, err := d.StartWork("T-1"); err != nil {
		t.Fatalf("StartWork failed: %v", err)
	}

	second, err := d.TransferTicket("T-1", "team-b")
	if err != nil {
		t.Fatalf("TransferTicket failed: %v", err)
	}
	if second.TeamID != "team-b" || second.Seq != first.Seq+1 || second.State != impl.AssignmentStateActive {
		t.Fatalf("transferred assignment = %+v, want active team-b seq %d", second, first.Seq+1)
	}
	ticket, ok := d.TicketState("T-1")
	if !ok || ticket.State != impl.TicketStateAssigned || ticket.TeamID != "team-b" || ticket.AssignSeq != second.Seq {
		t.Fatalf("ticket after transfer = %+v, want assigned to team-b at seq %d", ticket, second.Seq)
	}
	teamA, ok := d.TeamState("team-a")
	if !ok || teamA.OpenCount != 0 {
		t.Fatalf("team-a after transfer = %+v, want zero load", teamA)
	}
	teamB, ok := d.TeamState("team-b")
	if !ok || teamB.OpenCount != 1 {
		t.Fatalf("team-b after transfer = %+v, want one open ticket", teamB)
	}
	old := d.Assignments("team-a")
	if len(old) != 1 || old[0].State != impl.AssignmentStateTransferred {
		t.Fatalf("team-a assignments = %+v, want the original marked transferred", old)
	}

	if _, err := d.TransferTicket("T-1", "team-b"); !errors.Is(err, impl.ErrSameTeam) {
		t.Fatalf("transfer to same team error = %v, want ErrSameTeam", err)
	}
	if _, err := d.TransferTicket("T-1", "team-missing"); !errors.Is(err, impl.ErrTeamNotFound) {
		t.Fatalf("transfer to unknown team error = %v, want ErrTeamNotFound", err)
	}
	if _, err := d.TransferTicket("T-1", "team-web"); !errors.Is(err, impl.ErrTeamSkillMismatch) {
		t.Fatalf("transfer to wrong skill error = %v, want ErrTeamSkillMismatch", err)
	}
	if team, ok := d.TeamState("team-b"); !ok || team.OpenCount != 1 {
		t.Fatalf("team-b after rejected transfers = %+v, want load unchanged", team)
	}
}

func TestTransferRejectsOverloadedTarget(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 5)
	registerTeam(t, d, "team-b", []string{"db"}, 1)
	submitTicket(t, d, "T-1", "db", 2)
	submitTicket(t, d, "T-2", "db", 1)
	dispatchTicket(t, d, "T-1")
	dispatchTicket(t, d, "T-2")

	if _, err := d.TransferTicket("T-1", "team-b"); !errors.Is(err, impl.ErrTeamAtCapacity) {
		t.Fatalf("transfer to full team error = %v, want ErrTeamAtCapacity", err)
	}
	ticket, ok := d.TicketState("T-1")
	if !ok || ticket.TeamID != "team-a" || ticket.State != impl.TicketStateAssigned {
		t.Fatalf("ticket after rejected transfer = %+v, want still assigned to team-a", ticket)
	}
	if team, ok := d.TeamState("team-a"); !ok || team.OpenCount != 1 {
		t.Fatalf("team-a after rejected transfer = %+v, want load unchanged", team)
	}
}

func TestReturnTicketToPool(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 2)
	submitTicket(t, d, "T-1", "db", 2)
	first := dispatchTicket(t, d, "T-1")

	returned, err := d.ReturnTicket("T-1", "需要补充信息")
	if err != nil {
		t.Fatalf("ReturnTicket failed: %v", err)
	}
	if returned.State != impl.TicketStatePending || returned.TeamID != "" {
		t.Fatalf("returned ticket = %+v, want pending without team", returned)
	}
	team, ok := d.TeamState("team-a")
	if !ok || team.OpenCount != 0 {
		t.Fatalf("team after return = %+v, want zero load", team)
	}
	old := d.Assignments("team-a")
	if len(old) != 1 || old[0].State != impl.AssignmentStateReturned {
		t.Fatalf("assignments after return = %+v, want original marked returned", old)
	}

	second := dispatchTicket(t, d, "T-1")
	if second.Seq != first.Seq+1 || second.TeamID != "team-a" {
		t.Fatalf("redispatch = %+v, want team-a seq %d", second, first.Seq+1)
	}
	submitTicket(t, d, "T-2", "db", 1)
	if _, err := d.ReturnTicket("T-2", "nope"); !errors.Is(err, impl.ErrTicketState) {
		t.Fatalf("return pending ticket error = %v, want ErrTicketState", err)
	}
	if _, err := d.ReturnTicket("T-missing", "nope"); !errors.Is(err, impl.ErrTicketNotFound) {
		t.Fatalf("return unknown ticket error = %v, want ErrTicketNotFound", err)
	}
}

func TestResolveTicketLifecycle(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db"}, 3)
	submitTicket(t, d, "T-1", "db", 2)
	dispatchTicket(t, d, "T-1")
	if _, err := d.StartWork("T-1"); err != nil {
		t.Fatalf("StartWork failed: %v", err)
	}

	if _, err := d.ResolveTicket("T-1", "   "); !errors.Is(err, impl.ErrInvalidConclusion) {
		t.Fatalf("blank conclusion error = %v, want ErrInvalidConclusion", err)
	}
	resolved, err := d.ResolveTicket("T-1", "已修复")
	if err != nil {
		t.Fatalf("ResolveTicket failed: %v", err)
	}
	if resolved.State != impl.TicketStateResolved || resolved.Conclusion != "已修复" {
		t.Fatalf("resolved ticket = %+v, want resolved with conclusion", resolved)
	}
	if team, ok := d.TeamState("team-a"); !ok || team.OpenCount != 0 {
		t.Fatalf("team load after resolution = %+v, want 0", team)
	}
	assignments := d.Assignments("team-a")
	if len(assignments) != 1 || assignments[0].State != impl.AssignmentStateResolved {
		t.Fatalf("assignments after resolution = %+v, want resolved", assignments)
	}
	if _, err := d.ResolveTicket("T-1", "again"); !errors.Is(err, impl.ErrTicketResolved) {
		t.Fatalf("second ResolveTicket error = %v, want ErrTicketResolved", err)
	}
	if _, err := d.StartWork("T-1"); !errors.Is(err, impl.ErrTicketResolved) {
		t.Fatalf("StartWork on resolved ticket error = %v, want ErrTicketResolved", err)
	}
}

func TestTeamAndTicketLimits(t *testing.T) {
	d := impl.NewCoordTicketFairDispatcher(impl.DispatchConfig{
		MaxTeams:       1,
		MaxOpenTickets: 1,
	})
	d.SetNow(dispatchBaseTime)

	registerTeam(t, d, "team-a", []string{"db"}, 2)
	if _, err := d.RegisterTeam(impl.TeamSpec{TeamID: "team-b", Skills: []string{"db"}, Capacity: 2}); !errors.Is(err, impl.ErrTeamLimit) {
		t.Fatalf("team beyond limit error = %v, want ErrTeamLimit", err)
	}
	submitTicket(t, d, "T-1", "db", 1)
	if _, err := d.SubmitTicket("T-2", "db", 1); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("ticket beyond limit error = %v, want ErrTicketLimit", err)
	}
	if _, ok := d.TeamState("team-b"); ok {
		t.Fatal("team-b registered despite team limit")
	}
}

func TestSnapshotRestoreKeepsLoadsAndPendingOrder(t *testing.T) {
	d := newDispatcher()
	d.SetNow(dispatchBaseTime)
	registerTeam(t, d, "team-a", []string{"db", "web"}, 3)
	submitTicket(t, d, "T-1", "db", 1)
	submitTicket(t, d, "T-2", "db", 3)
	dispatchTicket(t, d, "T-2")

	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDispatcher()
	restored.SetNow(dispatchBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	team, ok := restored.TeamState("team-a")
	if !ok || team.OpenCount != 1 || len(team.Skills) != 2 {
		t.Fatalf("restored team = %+v, want open count 1 and both skills", team)
	}
	assigned, ok := restored.TicketState("T-2")
	if !ok || assigned.State != impl.TicketStateAssigned || assigned.AssignSeq != 1 {
		t.Fatalf("restored assigned ticket = %+v, want assigned at seq 1", assigned)
	}
	pending := restored.PendingTickets()
	if len(pending) != 1 || pending[0].TicketID != "T-1" {
		t.Fatalf("restored pending pool = %+v, want only T-1", pending)
	}

	if err := restored.Restore([]byte(`{"teams":[{"team_id":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if team, ok := restored.TeamState("team-a"); !ok || team.OpenCount != 1 {
		t.Fatalf("team after malformed restore = %+v, want unchanged", team)
	}

	assignment, err := restored.DispatchNext()
	if err != nil {
		t.Fatalf("DispatchNext after restore failed: %v", err)
	}
	if assignment.TicketID != "T-1" || assignment.TeamID != "team-a" {
		t.Fatalf("dispatch after restore = %+v, want T-1 to team-a", assignment)
	}
}
