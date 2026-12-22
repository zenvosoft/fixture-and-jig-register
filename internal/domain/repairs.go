package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/fixture-and-jig-register/internal/platform/fault"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/store"
)

// blocking returns the first open repair that forbids the use of a fixture.
func (s *Service) blocking(tx *store.Tx, fixture int64) (Repair, bool) {
	return s.repairs.First(tx, func(r Repair) bool { return r.FixtureID == fixture && r.Blocks && r.Open() })
}

// OpenRepair orders a repair or modification. A blocking one puts a fixture
// from the store on hold at once; one that is in use gets blocked on return.
func (s *Service) OpenRepair(actor string, in Repair) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		f, err := s.fixtures.Get(tx, in.FixtureID)
		if err != nil {
			return err
		}
		if !f.Active() {
			return fault.Invalid("", "The fixture is %s.", f.StatusText())
		}
		in.Status, in.By, in.Source = RepairOpen, actor, "reported by "+actor
		if err := s.repairs.Insert(tx, &in); err != nil {
			return err
		}
		if in.Blocks && f.Status == StatusStore {
			f.Status, f.HoldReason = StatusHold, in.Number()+": "+in.Problem
			if err := s.fixtures.Update(tx, &f); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "repair ordered", "fixture", f.ID, in.Number()+": "+in.Problem)
	})
	return in.ID, err
}

// StartRepair takes the fixture to the bench.
func (s *Service) StartRepair(actor string, id int64, toolmaker string) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, f, err := s.repair(tx, id)
		if err != nil {
			return err
		}
		if r.Status != RepairOpen {
			return fault.Invalid("", "%s is already %s.", r.Number(), r.StatusText())
		}
		switch f.Status {
		case StatusUse:
			return fault.Invalid("", "The fixture is still in use. Book it back in first.")
		case StatusRepair:
			return fault.Invalid("", "Another repair of this fixture is in work.")
		case StatusMissing, StatusRetired:
			return fault.Invalid("", "The fixture is %s.", f.StatusText())
		}
		r.Status, r.StartedAt, r.Toolmaker = RepairWorking, time.Now().UTC(), toolmaker
		f.Status, f.HoldReason = StatusRepair, r.Number()+": "+r.Problem
		if err := s.repairs.Update(tx, &r); err != nil {
			return err
		}
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "repair started", "fixture", f.ID, r.Number()+", "+toolmaker)
	})
}

// RepairResult is what the toolmaker reports.
type RepairResult struct {
	Work     string
	Minutes  int64
	Material float64
	Revision string
}

// FinishRepair closes the work. The fixture stays on hold until it has passed a
// check, whatever was done to it.
func (s *Service) FinishRepair(actor string, id int64, in RepairResult) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, f, err := s.repair(tx, id)
		if err != nil {
			return err
		}
		if r.Status != RepairWorking {
			return fault.Invalid("", "Start the work first. %s is %s.", r.Number(), r.StatusText())
		}
		if r.Kind == KindModify {
			if in.Revision == "" || in.Revision == f.Revision {
				return fault.Invalid("revision", "A modification needs a new fixture revision. The fixture has %q now.", f.Revision)
			}
			r.Revision, f.Revision = in.Revision, in.Revision
		}
		// Labour cost = minutes ÷ 60 × hourly rate on the day the work is closed.
		r.Work, r.Minutes, r.Material = in.Work, in.Minutes, in.Material
		r.LabourCost = float64(in.Minutes) / 60 * s.set(tx).HourlyRate
		r.Status, r.EndedAt = RepairDone, time.Now().UTC()
		f.Status, f.HoldReason = StatusHold, "Check needed after "+r.Number()+"."
		if err := s.repairs.Update(tx, &r); err != nil {
			return err
		}
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		detail := fmt.Sprintf("%s: %s, %d minutes", r.Number(), in.Work, in.Minutes)
		if r.Revision != "" {
			detail += ", new revision " + r.Revision
		}
		return s.audit.Add(tx, actor, "repair finished", "fixture", f.ID, detail)
	})
}

// CancelRepair drops the order. If the fixture was blocked or already on the
// bench, it needs a passed check before it is used again.
func (s *Service) CancelRepair(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, f, err := s.repair(tx, id)
		if err != nil {
			return err
		}
		if !r.Open() {
			return fault.Invalid("", "%s is already %s.", r.Number(), r.StatusText())
		}
		if r.Status == RepairWorking || (r.Blocks && f.Status == StatusHold) {
			f.Status, f.HoldReason = StatusHold, r.Number()+" was cancelled, check needed."
			if err := s.fixtures.Update(tx, &f); err != nil {
				return err
			}
		}
		r.Status, r.EndedAt, r.Work = RepairCancelled, time.Now().UTC(), "Cancelled: "+reason
		if err := s.repairs.Update(tx, &r); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "repair cancelled", "fixture", f.ID, r.Number()+": "+reason)
	})
}

func (s *Service) repair(tx *store.Tx, id int64) (Repair, Fixture, error) {
	r, err := s.repairs.Get(tx, id)
	if err != nil {
		return r, Fixture{}, err
	}
	f, err := s.fixtures.Get(tx, r.FixtureID)
	return r, f, err
}

// RepairRow is a repair with its fixture.
type RepairRow struct {
	Repair
	Fixture Fixture
}

// RepairByID returns one repair.
func (s *Service) RepairByID(id int64) (RepairRow, error) {
	var v RepairRow
	err := s.db.View(func(tx *store.Tx) (err error) {
		v.Repair, v.Fixture, err = s.repair(tx, id)
		return err
	})
	return v, err
}

// Repairs lists the work: open first, blocking ones on top, then newest first.
// state is "", "open" or one of the repair states.
func (s *Service) Repairs(q, state string) ([]RepairRow, error) {
	var out []RepairRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, r := range newest(s.repairs.List(tx, func(r Repair) bool {
			return state == "" || r.Status == state || (state == "open" && r.Open())
		})) {
			f, err := s.fixtures.Get(tx, r.FixtureID)
			if err != nil {
				return err
			}
			if has(r.Number()+" "+f.Label()+" "+r.Problem+" "+r.Toolmaker, q) {
				out = append(out, RepairRow{Repair: r, Fixture: f})
			}
		}
		return nil
	})
	rank := func(r RepairRow) int {
		switch {
		case !r.Open():
			return 2
		case !r.Blocks:
			return 1
		}
		return 0
	}
	sort.SliceStable(out, func(a, b int) bool { return rank(out[a]) < rank(out[b]) })
	return out, err
}

// TaskRow is a care task with its state today.
type TaskRow struct {
	Task
	Fixture Fixture
	DueText string
	DueKind string
	sort    int
}

// SaveTask adds a task (id 0) or changes one.
func (s *Service) SaveTask(actor string, id int64, in Task) (int64, error) {
	if in.EveryDays == 0 && in.EveryCycles == 0 {
		return 0, fault.Invalid("every_days", "Enter an interval in days, in cycles or both.")
	}
	fixture := in.FixtureID
	err := s.db.Update(func(tx *store.Tx) error {
		if id == 0 {
			f, err := s.fixtures.Get(tx, in.FixtureID)
			if err != nil {
				return err
			}
			in.Active, in.LastDone, in.LastCycles = true, Today(), f.Cycles
			if err := s.tasks.Insert(tx, &in); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "care task added", "fixture", fixture, in.Name)
		}
		t, err := s.tasks.Get(tx, id)
		if err != nil {
			return err
		}
		fixture = t.FixtureID
		t.Name, t.EveryDays, t.EveryCycles, t.Active = in.Name, in.EveryDays, in.EveryCycles, in.Active
		if err := s.tasks.Update(tx, &t); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "care task changed", "fixture", fixture, t.Name)
	})
	return fixture, err
}

// TaskByID returns a care task.
func (s *Service) TaskByID(id int64) (Task, error) {
	var t Task
	err := s.db.View(func(tx *store.Tx) (err error) { t, err = s.tasks.Get(tx, id); return err })
	return t, err
}

// DoTask records that a task was carried out today and restarts its interval.
func (s *Service) DoTask(actor string, id int64, note string) error {
	return s.db.Update(func(tx *store.Tx) error {
		t, err := s.tasks.Get(tx, id)
		if err != nil {
			return err
		}
		if !t.Active {
			return fault.Invalid("", "This task is switched off.")
		}
		f, err := s.fixtures.Get(tx, t.FixtureID)
		if err != nil {
			return err
		}
		if !f.Active() {
			return fault.Invalid("", "The fixture is %s.", f.StatusText())
		}
		t.LastDone, t.LastCycles = Today(), f.Cycles
		if err := s.tasks.Update(tx, &t); err != nil {
			return err
		}
		if err := s.done.Insert(tx, &TaskDone{TaskID: id, FixtureID: f.ID, Name: t.Name, Date: Today(), Cycles: f.Cycles, Note: note, By: actor}); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "care done", "fixture", f.ID, fmt.Sprintf("%s at %d cycles. %s", t.Name, f.Cycles, note))
	})
}

func (s *Service) taskRows(tx *store.Tx, set Settings, keep func(Task) bool) []TaskRow {
	var out []TaskRow
	for _, t := range s.tasks.List(tx, keep) {
		f, err := s.fixtures.Get(tx, t.FixtureID)
		if err != nil {
			continue
		}
		r := TaskRow{Task: t, Fixture: f, DueText: "Not due", DueKind: "good", sort: 2}
		date, cycles := t.DueDate(), t.DueCycles()
		switch {
		case !t.Active || !f.Active():
			r.DueText, r.DueKind, r.sort = "Switched off", "muted", 3
		case (!date.IsZero() && date.Before(Today())) || (cycles > 0 && f.Cycles >= cycles):
			r.DueText, r.DueKind, r.sort = "Due", "bad", 0
		case (!date.IsZero() && date.Before(Today().AddDate(0, 0, int(set.SoonDays)+1))) ||
			(cycles > 0 && (f.Cycles-t.LastCycles)*100 >= set.SoonPercent*t.EveryCycles):
			r.DueText, r.DueKind, r.sort = "Due soon", "warn", 1
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].sort < out[b].sort })
	return out
}
