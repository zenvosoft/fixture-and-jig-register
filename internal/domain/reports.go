package domain

import (
	"sort"
	"time"

	"zenvosoft.com/fixture-and-jig-register/internal/platform/store"
)

// Dashboard is the state of the store this morning.
type Dashboard struct {
	Usable, InUse, Hold, Repair, Missing int
	RunPast                              []Row     // still producing although the check is due
	Overdue                              []Row     // in the store, check due
	Soon                                 []Row     // check due soon
	Late                                 []LoanRow // not returned in time
	Repairs                              []RepairRow
	Tasks                                []TaskRow
	NoSpare                              []Gap
	Settings                             Settings
}

// Gap is an operation for which no fixture can be handed out or is running.
type Gap struct {
	Part, PartRev, Op string
	Reason            string
	FixtureID         int64
	Fixture           string
}

// DashboardData collects what needs attention.
func (s *Service) DashboardData() (Dashboard, error) {
	var d Dashboard
	err := s.db.View(func(tx *store.Tx) error {
		d.Settings = s.set(tx)
		byID := map[int64]Row{}
		for _, r := range s.rows(tx, nil) {
			byID[r.ID] = r
			switch r.Status {
			case StatusStore:
				if r.Usable() {
					d.Usable++
				}
			case StatusUse:
				d.InUse++
			case StatusHold:
				d.Hold++
			case StatusRepair:
				d.Repair++
			case StatusMissing:
				d.Missing++
			}
			switch {
			case r.DueText == "Overdue" && r.Status == StatusUse:
				d.RunPast = append(d.RunPast, r)
			case r.DueText == "Overdue" && r.Status == StatusStore:
				d.Overdue = append(d.Overdue, r)
			case r.DueText == "Due soon" && (r.Status == StatusStore || r.Status == StatusUse):
				d.Soon = append(d.Soon, r)
			}
		}
		d.Late = s.loanRows(tx, func(l LoanRow) bool { return l.Late() })
		for _, r := range s.repairs.List(tx, func(r Repair) bool { return r.Open() }) {
			d.Repairs = append(d.Repairs, RepairRow{Repair: r, Fixture: byID[r.FixtureID].Fixture})
		}
		for _, t := range s.taskRows(tx, d.Settings, func(t Task) bool { return t.Active }) {
			if t.DueKind == "bad" || t.DueKind == "warn" {
				d.Tasks = append(d.Tasks, t)
			}
		}
		d.NoSpare = s.gaps(tx, byID)
		return nil
	})
	return d, err
}

// gaps finds operations that cannot run: every fixture made for them is
// blocked and none is at a machine.
func (s *Service) gaps(tx *store.Tx, rows map[int64]Row) []Gap {
	type key struct{ part, rev, op string }
	works := map[key]bool{}
	first := map[key]Gap{}
	for _, t := range s.fits.List(tx, nil) {
		r := rows[t.FixtureID]
		k := key{t.Part, t.PartRev, t.Op}
		if r.Usable() || r.Status == StatusUse {
			works[k] = true
			continue
		}
		if r.Status == StatusRetired {
			continue
		}
		if _, dup := first[k]; !dup {
			first[k] = Gap{Part: t.Part, PartRev: t.PartRev, Op: t.Op, FixtureID: r.ID, Fixture: r.Label(), Reason: r.Blocks[0]}
		}
	}
	var out []Gap
	for k, g := range first {
		// A fixture for all revisions also serves the fits of one revision.
		if !works[k] && !works[key{k.part, "", k.op}] {
			out = append(out, g)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		return out[a].Part+"\x00"+out[a].Op+out[a].PartRev < out[b].Part+"\x00"+out[b].Op+out[b].PartRev
	})
	return out
}

// Due lists fixtures whose check falls due up to a date, earliest first, with
// those that are due by cycles, and the care tasks that are due or due soon.
func (s *Service) Due(until time.Time) ([]Row, []TaskRow, error) {
	var out []Row
	var tasks []TaskRow
	err := s.db.View(func(tx *store.Tx) error {
		out = s.rows(tx, func(r Row) bool {
			d := r.DueDate()
			return r.Active() && r.Status != StatusRepair &&
				(r.CheckedAt.IsZero() || r.DueKind == "bad" || (r.DueText == "Due soon" && r.DueCycles() > 0) || (!d.IsZero() && !d.After(until)))
		})
		for _, t := range s.taskRows(tx, s.set(tx), func(t Task) bool { return t.Active }) {
			if t.DueKind == "bad" || t.DueKind == "warn" {
				tasks = append(tasks, t)
			}
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool {
		x, y := out[a].DueDate(), out[b].DueDate()
		if x.IsZero() != y.IsZero() {
			return x.IsZero()
		}
		return x.Before(y)
	})
	return out, tasks, err
}

// Stat is one fixture in the report.
type Stat struct {
	Fixture  Fixture
	Uses     int
	Cycles   int64 // of uses that started in the period
	Checks   int
	Failed   int
	Repairs  int
	Bench    time.Duration
	Cost     float64
	Suspects int
}

// FailRate is failed checks ÷ checks × 100.
func (t Stat) FailRate() float64 {
	if t.Checks == 0 {
		return 0
	}
	return float64(t.Failed) / float64(t.Checks) * 100
}

// CostPerThou is repair cost ÷ cycles × 1,000; 0 without cycles.
func (t Stat) CostPerThou() float64 {
	if t.Cycles == 0 {
		return 0
	}
	return t.Cost / float64(t.Cycles) * 1000
}

// Report adds up use, checks and repairs per fixture for from <= time < to.
// Repairs belong to the period in which they were finished. Fixtures without
// any record in the period are left out.
func (s *Service) Report(from, to time.Time) (rows []Stat, total Stat, err error) {
	in := func(t time.Time) bool { return !t.Before(from) && t.Before(to) }
	err = s.db.View(func(tx *store.Tx) error {
		stats := map[int64]*Stat{}
		get := func(id int64) *Stat {
			if stats[id] == nil {
				f, _ := s.fixtures.Get(tx, id)
				stats[id] = &Stat{Fixture: f}
			}
			return stats[id]
		}
		for _, l := range s.loans.List(tx, func(l Loan) bool { return in(l.CreatedAt) }) {
			t := get(l.FixtureID)
			t.Uses++
			t.Cycles += l.Cycles
		}
		for _, c := range s.checks.List(tx, func(c Check) bool { return in(c.Date) }) {
			t := get(c.FixtureID)
			t.Checks++
			if !c.Passed {
				t.Failed++
				list, _ := s.suspect(tx, c)
				t.Suspects += len(list)
			}
		}
		for _, r := range s.repairs.List(tx, func(r Repair) bool { return r.Status == RepairDone && in(r.EndedAt) }) {
			t := get(r.FixtureID)
			t.Repairs++
			t.Cost += r.Cost()
			t.Bench += r.Bench()
		}
		for _, t := range stats {
			rows = append(rows, *t)
			total.Uses += t.Uses
			total.Cycles += t.Cycles
			total.Checks += t.Checks
			total.Failed += t.Failed
			total.Repairs += t.Repairs
			total.Bench += t.Bench
			total.Cost += t.Cost
			total.Suspects += t.Suspects
		}
		return nil
	})
	sort.Slice(rows, func(a, b int) bool {
		if rows[a].Cost != rows[b].Cost {
			return rows[a].Cost > rows[b].Cost
		}
		return rows[a].Fixture.Number < rows[b].Fixture.Number
	})
	return rows, total, err
}
