package domain

import (
	"fmt"
	"time"

	"zenvosoft.com/fixture-and-jig-register/internal/platform/fault"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/store"
)

// LoanRow is a use with the fixture it belongs to.
type LoanRow struct {
	Loan
	Fixture Fixture
}

// Issue hands a fixture out to a machine. It is refused when the fixture must
// not be used, is not made for the operation, or when the planned job would run
// past the next check.
func (s *Service) Issue(actor string, in Loan) (int64, error) {
	in.Part, in.PartRev, in.Op = Code(in.Part), Code(in.PartRev), Code(in.Op)
	err := s.db.Update(func(tx *store.Tx) error {
		f, err := s.fixtures.Get(tx, in.FixtureID)
		if err != nil {
			return err
		}
		if r := s.row(tx, s.set(tx), f); !r.Usable() {
			return fault.Invalid("", "%s must not be handed out. %s", f.Number, r.Blocks[0])
		}
		fits := s.fits.List(tx, func(t Fit) bool { return t.FixtureID == f.ID && t.Part == in.Part && t.Op == in.Op })
		if len(fits) == 0 {
			return fault.Invalid("part", "%s is not assigned to part %s, operation %s.", f.Number, in.Part, in.Op)
		}
		covered := false
		for _, t := range fits {
			covered = covered || t.Accepts(in.Part, in.PartRev, in.Op)
		}
		if !covered {
			return fault.Invalid("part_rev", "%s is assigned to %s only for revision %s.", f.Number, in.Part, fits[0].PartRev)
		}
		if !in.DueBack.IsZero() && in.DueBack.Before(Today()) {
			return fault.Invalid("due_back", "The return date is in the past.")
		}
		if d := f.DueDate(); !d.IsZero() && in.DueBack.After(d) {
			return fault.Invalid("due_back", "The next check is due on %s. Bring the return date forward or check the fixture first.", day(d))
		}
		if f.DueCycles() > 0 && in.Planned > f.CyclesLeft() {
			return fault.Invalid("planned", "Only %d cycles are left before the next check. Plan fewer or check the fixture first.", f.CyclesLeft())
		}
		in.By = actor
		if err := s.loans.Insert(tx, &in); err != nil {
			return err
		}
		f.Status, f.SeenAt, f.SeenBy = StatusUse, time.Now().UTC(), actor
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "handed out", "fixture", f.ID, fmt.Sprintf("to %s for %s operation %s, job %s, taken by %s", in.Machine, in.Part, in.Op, in.Job, in.Person))
	})
	return in.ID, err
}

// AddCycles counts cycles while the fixture is out, for example from a machine
// counter. A repeated ref is not counted again. It also counts beyond the check
// limit, because the parts were made.
func (s *Service) AddCycles(actor string, loanID, cycles int64, ref string) (Row, bool, error) {
	var r Row
	repeated := false
	err := s.db.Update(func(tx *store.Tx) error {
		l, err := s.loans.Get(tx, loanID)
		if err != nil {
			return err
		}
		f, err := s.fixtures.Get(tx, l.FixtureID)
		if err != nil {
			return err
		}
		if ref != "" {
			if _, dup := s.reports.First(tx, func(x CycleReport) bool { return x.Ref == ref }); dup {
				repeated, r = true, s.row(tx, s.set(tx), f)
				return nil
			}
		}
		if !l.Open() {
			return fault.Invalid("cycles", "%s is not in use, so no cycles can be counted.", f.Number)
		}
		if cycles < 1 {
			return fault.Invalid("cycles", "Send at least 1 cycle.")
		}
		if err := s.reports.Insert(tx, &CycleReport{LoanID: loanID, Cycles: cycles, Ref: ref, By: actor}); err != nil {
			return err
		}
		l.Cycles += cycles
		f.Cycles += cycles
		if err := s.loans.Update(tx, &l); err != nil {
			return err
		}
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		r = s.row(tx, s.set(tx), f)
		return s.audit.Add(tx, actor, "cycles counted", "fixture", f.ID, fmt.Sprintf("+%d, total %d", cycles, f.Cycles))
	})
	return r, repeated, err
}

// OpenLoan returns the current use of a fixture by its number.
func (s *Service) OpenLoan(number string) (Loan, error) {
	r, err := s.ByNumber(number)
	if err != nil {
		return Loan{}, err
	}
	if r.Loan.ID == 0 {
		return Loan{}, fault.Invalid("fixture", "%s is not in use, so no cycles can be counted.", r.Number)
	}
	return r.Loan, nil
}

// ReturnInput is what is entered when a fixture comes back.
type ReturnInput struct {
	Cycles    int64 // total of this use, including what was counted already
	Condition string
	Note      string
	Location  string
}

// Return books a fixture back in. Damage puts it on hold with a repair that
// blocks it; wear opens a repair that does not. It returns the repair, or 0.
func (s *Service) Return(actor string, loanID int64, in ReturnInput) (int64, error) {
	var repair int64
	err := s.db.Update(func(tx *store.Tx) error {
		l, err := s.loans.Get(tx, loanID)
		if err != nil {
			return err
		}
		f, err := s.fixtures.Get(tx, l.FixtureID)
		if err != nil {
			return err
		}
		if !l.Open() {
			return fault.Invalid("", "This use was already closed on %s.", day(l.ReturnedAt))
		}
		if in.Cycles < l.Cycles {
			return fault.Invalid("cycles", "%d cycles were already counted in this use. Enter the total.", l.Cycles)
		}
		if in.Condition != ConditionGood && in.Note == "" {
			return fault.Invalid("note", "Describe what is worn or damaged.")
		}
		f.Cycles += in.Cycles - l.Cycles
		l.Cycles, l.Condition, l.Note = in.Cycles, in.Condition, in.Note
		l.ReturnedAt, l.ReturnedBy = time.Now().UTC(), actor
		if in.Location != "" {
			f.Location = in.Location
		}
		f.Status, f.HoldReason = StatusStore, ""
		f.SeenAt, f.SeenBy = time.Now().UTC(), actor
		if in.Condition != ConditionGood {
			r := Repair{
				FixtureID: f.ID, Kind: KindRepair, Problem: in.Note, Status: RepairOpen, By: actor,
				Source: fmt.Sprintf("returned from %s", l.Machine), Blocks: in.Condition == ConditionDamaged,
			}
			if err := s.repairs.Insert(tx, &r); err != nil {
				return err
			}
			repair = r.ID
		}
		if b, blocked := s.blocking(tx, f.ID); blocked {
			f.Status, f.HoldReason = StatusHold, b.Number()+": "+b.Problem
		}
		if err := s.loans.Update(tx, &l); err != nil {
			return err
		}
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "returned", "fixture", f.ID, fmt.Sprintf("%s, %d cycles in this use, total %d. %s", in.Condition, l.Cycles, f.Cycles, in.Note))
	})
	return repair, err
}

// Loans lists uses, newest first. state is "", "out", "late" or "back".
func (s *Service) Loans(q, state string, from, to time.Time) ([]LoanRow, error) {
	var out []LoanRow
	err := s.db.View(func(tx *store.Tx) error {
		out = s.loanRows(tx, func(l LoanRow) bool {
			switch {
			case state == "out" && !l.Open(), state == "late" && !l.Late(), state == "back" && l.Open(),
				!from.IsZero() && l.CreatedAt.Before(from), !to.IsZero() && !l.CreatedAt.Before(to):
				return false
			}
			return has(l.Fixture.Label()+" "+l.Machine+" "+l.Job+" "+l.Part+" "+l.Person, q)
		})
		return nil
	})
	return out, err
}

func (s *Service) loanRows(tx *store.Tx, keep func(LoanRow) bool) []LoanRow {
	var out []LoanRow
	for _, l := range newest(s.loans.List(tx, nil)) {
		f, _ := s.fixtures.Get(tx, l.FixtureID)
		if r := (LoanRow{Loan: l, Fixture: f}); keep(r) {
			out = append(out, r)
		}
	}
	return out
}

// LoanByID returns one use.
func (s *Service) LoanByID(id int64) (LoanRow, error) {
	var r LoanRow
	err := s.db.View(func(tx *store.Tx) error {
		l, err := s.loans.Get(tx, id)
		if err != nil {
			return err
		}
		r.Loan = l
		r.Fixture, err = s.fixtures.Get(tx, l.FixtureID)
		return err
	})
	return r, err
}

// Reported looks up a counter message that was booked before.
func (s *Service) Reported(ref string) (Row, bool, error) {
	var r Row
	found := false
	err := s.db.View(func(tx *store.Tx) error {
		x, ok := s.reports.First(tx, func(x CycleReport) bool { return x.Ref == ref })
		if !ok {
			return nil
		}
		l, err := s.loans.Get(tx, x.LoanID)
		if err != nil {
			return err
		}
		f, err := s.fixtures.Get(tx, l.FixtureID)
		if err != nil {
			return err
		}
		r, found = s.row(tx, s.set(tx), f), true
		return nil
	})
	return r, found, err
}
