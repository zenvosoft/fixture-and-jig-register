package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/fixture-and-jig-register/internal/platform/audit"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/fault"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/store"
)

// Row is a fixture together with what follows from it today.
type Row struct {
	Fixture
	Loan    Loan     // open use; ID 0 when it is not out
	Blocks  []string // why it must not be used; empty = may be used
	DueText string   // state of the check interval
	DueKind string
	Heavy   bool // above the weight in the settings
}

// Usable reports whether it can be handed out now.
func (r Row) Usable() bool { return len(r.Blocks) == 0 }

// Place is where to find it.
func (r Row) Place() string {
	if r.Loan.ID != 0 {
		return r.Loan.Machine
	}
	return r.Location
}

// SettingsValue returns the settings in force.
func (s *Service) SettingsValue() (Settings, error) {
	var v Settings
	err := s.db.View(func(tx *store.Tx) error { v = s.set(tx); return nil })
	return v, err
}

func (s *Service) set(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, nil); ok {
		return v
	}
	return defaults()
}

// SaveSettings replaces the settings.
func (s *Service) SaveSettings(actor string, in Settings) error {
	return s.db.Update(func(tx *store.Tx) error {
		detail := fmt.Sprintf("warn %d days or %d%% ahead, extension up to %d days or %d%%, %s per hour, lifting notice above %s kg, stocktake after %d days",
			in.SoonDays, in.SoonPercent, in.ExtendDays, in.ExtendPercent, number(in.HourlyRate), number(in.LiftKg), in.SeenDays)
		old, ok := s.settings.First(tx, nil)
		if !ok {
			if err := s.settings.Insert(tx, &in); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "changed", "settings", in.ID, detail)
		}
		in.Meta = old.Meta
		if err := s.settings.Update(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "settings", in.ID, detail)
	})
}

// overdue explains why the check interval is used up, or returns "". The due
// date itself is still a valid day. The due counter reading is not: at 500 of
// 500 cycles the check has to be done.
func overdue(f Fixture) string {
	if d := f.DueDate(); !d.IsZero() && d.Before(Today()) {
		return "The check was due on " + day(d) + "."
	}
	if c := f.DueCycles(); c > 0 && f.Cycles >= c {
		return fmt.Sprintf("The check was due at %d cycles, the counter is at %d.", c, f.Cycles)
	}
	return ""
}

func (s *Service) row(tx *store.Tx, set Settings, f Fixture) Row {
	r := Row{Fixture: f, Heavy: set.LiftKg > 0 && f.WeightKg > set.LiftKg}
	if f.Status == StatusUse {
		r.Loan, _ = s.loans.First(tx, func(l Loan) bool { return l.FixtureID == f.ID && l.Open() })
	}
	switch f.Status {
	case StatusStore:
	case StatusHold:
		r.Blocks = append(r.Blocks, "On hold: "+f.HoldReason)
	case StatusUse:
		r.Blocks = append(r.Blocks, "In use at "+r.Loan.Machine+".")
	case StatusRepair:
		r.Blocks = append(r.Blocks, "On the toolmaker's bench.")
	case StatusMissing:
		r.Blocks = append(r.Blocks, "Missing: "+f.HoldReason)
	default:
		r.Blocks = append(r.Blocks, "Retired: "+f.HoldReason)
	}
	late := overdue(f)
	if late != "" && f.Active() {
		r.Blocks = append(r.Blocks, late)
	}
	soonDate := !f.DueDate().IsZero() && f.DueDate().Before(Today().AddDate(0, 0, int(set.SoonDays)+1))
	soonUse := f.DueCycles() > 0 && (f.Cycles-f.CheckedCycles)*100 >= set.SoonPercent*(f.DueCycles()-f.CheckedCycles)
	switch {
	case !f.Active():
		r.DueText, r.DueKind = "Not in service", "muted"
	case f.CheckedAt.IsZero():
		r.DueText, r.DueKind = "Never checked", "warn"
	case late != "":
		r.DueText, r.DueKind = "Overdue", "bad"
	case soonDate || soonUse:
		r.DueText, r.DueKind = "Due soon", "warn"
	case f.EveryMonths == 0 && f.EveryCycles == 0:
		r.DueText, r.DueKind = "No interval", "muted"
	default:
		r.DueText, r.DueKind = "Valid", "good"
	}
	return r
}

// Fixtures searches the register. status is a state, "usable" or "". Retired
// fixtures are listed only when asked for. due is "", "overdue" or "soon".
func (s *Service) Fixtures(q, status, due string) ([]Row, error) {
	var out []Row
	err := s.db.View(func(tx *store.Tx) error {
		out = s.rows(tx, func(r Row) bool {
			switch {
			case status == "" && r.Status == StatusRetired,
				status == "usable" && !r.Usable(),
				status != "" && status != "usable" && r.Status != status,
				due == "overdue" && r.DueText != "Overdue",
				due == "soon" && r.DueText != "Due soon":
				return false
			}
			return has(r.Label()+" "+r.Kind+" "+r.Place()+" "+r.Owner+" "+r.AssetTag+" "+r.Drawing, q)
		})
		return nil
	})
	return out, err
}

func (s *Service) rows(tx *store.Tx, keep func(Row) bool) []Row {
	set := s.set(tx)
	var out []Row
	for _, f := range s.fixtures.List(tx, nil) {
		if r := s.row(tx, set, f); keep == nil || keep(r) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Number < out[b].Number })
	return out
}

// Match is a fixture that is made for the operation that was asked for.
type Match struct {
	Row
	Fit Fit
}

// Find lists the fixtures for a part and operation, usable ones first. A fit
// for another revision is listed too, with the reason why it is refused.
func (s *Service) Find(part, rev, op string) ([]Match, error) {
	part, rev, op = Code(part), Code(rev), Code(op)
	var out []Match
	err := s.db.View(func(tx *store.Tx) error {
		set := s.set(tx)
		best := map[int64]Match{}
		for _, t := range s.fits.List(tx, func(t Fit) bool { return t.Part == part && (op == "" || t.Op == op) }) {
			f, err := s.fixtures.Get(tx, t.FixtureID)
			if err != nil {
				return err
			}
			if f.Status == StatusRetired {
				continue
			}
			m := Match{Row: s.row(tx, set, f), Fit: t}
			if t.PartRev != "" && t.PartRev != rev {
				why := "Made for part revision " + t.PartRev + " only."
				m.Blocks = append([]string{why}, m.Blocks...)
			}
			// A fixture can have several fits for the part: keep the best one.
			if old, dup := best[f.ID]; !dup || len(m.Blocks) < len(old.Blocks) {
				best[f.ID] = m
			}
		}
		for _, m := range best {
			out = append(out, m)
		}
		return nil
	})
	sort.Slice(out, func(a, b int) bool {
		if out[a].Usable() != out[b].Usable() {
			return out[a].Usable()
		}
		return out[a].Number < out[b].Number
	})
	return out, err
}

// SaveFixture adds a fixture (id 0) or changes its master data. States and
// counters of an existing fixture change only through their own actions.
func (s *Service) SaveFixture(actor string, id int64, in Fixture) (int64, error) {
	in.Number = Code(in.Number)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.fixtures.First(tx, func(f Fixture) bool { return f.Number == in.Number && f.ID != id }); dup {
			return fault.Invalid("number", "%s is already in the register.", in.Number)
		}
		if id == 0 {
			in.Status, in.HoldReason = StatusHold, "New in the register, first check needed."
			in.SeenAt, in.SeenBy = time.Now().UTC(), actor
			if err := s.fixtures.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "added", "fixture", id, fmt.Sprintf("%s, revision %s, %d cycles", in.Label(), in.Revision, in.Cycles))
		}
		f, err := s.fixtures.Get(tx, id)
		if err != nil {
			return err
		}
		detail := f.changes(in)
		f.Number, f.Name, f.Kind, f.Owner, f.AssetTag, f.Location = in.Number, in.Name, in.Kind, in.Owner, in.AssetTag, in.Location
		f.WeightKg, f.Drawing, f.Cost, f.LifeCycles, f.Notes = in.WeightKg, in.Drawing, in.Cost, in.LifeCycles, in.Notes
		f.EveryMonths, f.EveryCycles = in.EveryMonths, in.EveryCycles
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "edited", "fixture", id, detail)
	})
	return id, err
}

// changes describes the edits that matter in an audit.
func (f Fixture) changes(in Fixture) string {
	out := in.Label()
	if f.Number != in.Number {
		out += ", number was " + f.Number
	}
	if f.Location != in.Location {
		out += ", place " + f.Location + " → " + in.Location
	}
	if f.EveryMonths != in.EveryMonths {
		out += fmt.Sprintf(", check every %d → %d months", f.EveryMonths, in.EveryMonths)
	}
	if f.EveryCycles != in.EveryCycles {
		out += fmt.Sprintf(", check every %d → %d cycles", f.EveryCycles, in.EveryCycles)
	}
	return out
}

// Actions that change the state by hand.
const (
	ActionHold      = "hold"
	ActionMissing   = "missing"
	ActionFound     = "found"
	ActionRetire    = "retire"
	ActionReinstate = "reinstate"
)

// Actions returns what can be done by hand in the current state.
func (f Fixture) Actions() []string {
	switch f.Status {
	case StatusStore:
		return []string{ActionHold, ActionMissing, ActionRetire}
	case StatusHold:
		return []string{ActionMissing, ActionRetire}
	case StatusUse:
		return []string{ActionMissing}
	case StatusMissing:
		return []string{ActionFound, ActionRetire}
	case StatusRetired:
		return []string{ActionReinstate}
	}
	return nil // in repair: finish or cancel the repair
}

// Move changes the state by hand, with a reason.
func (s *Service) Move(actor string, id int64, action, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		f, err := s.fixtures.Get(tx, id)
		if err != nil {
			return err
		}
		allowed := false
		for _, a := range f.Actions() {
			allowed = allowed || a == action
		}
		if !allowed {
			return fault.Invalid("action", "This is not possible while the fixture is %q.", f.StatusText())
		}
		switch action {
		case ActionHold:
			f.Status = StatusHold
		case ActionMissing:
			if f.Status == StatusUse {
				l, ok := s.loans.First(tx, func(l Loan) bool { return l.FixtureID == id && l.Open() })
				if ok {
					l.ReturnedAt, l.ReturnedBy, l.Condition, l.Note = time.Now().UTC(), actor, ConditionMissing, reason
					if err := s.loans.Update(tx, &l); err != nil {
						return err
					}
				}
			}
			f.Status = StatusMissing
		case ActionFound:
			f.Status, reason = StatusHold, "Found again, check before use. "+reason
			f.SeenAt, f.SeenBy = time.Now().UTC(), actor
		case ActionReinstate:
			f.Status, reason = StatusHold, "Back in service, check before use. "+reason
		case ActionRetire:
			if r, open := s.repairs.First(tx, func(r Repair) bool { return r.FixtureID == id && r.Open() }); open {
				return fault.Invalid("action", "Finish or cancel %s before you retire the fixture.", r.Number())
			}
			f.Status = StatusRetired
		}
		f.HoldReason = reason
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, action, "fixture", id, reason)
	})
}

// Seen confirms during a stocktake that the fixture is there, and where.
func (s *Service) Seen(actor string, id int64, location string) error {
	return s.db.Update(func(tx *store.Tx) error {
		f, err := s.fixtures.Get(tx, id)
		if err != nil {
			return err
		}
		if !f.Active() {
			return fault.Invalid("", "%s is %s. Change its state on the fixture page first.", f.Number, f.StatusText())
		}
		detail := "seen"
		if location != "" && location != f.Location && f.Status != StatusUse {
			detail = "seen, place " + f.Location + " → " + location
			f.Location = location
		}
		f.SeenAt, f.SeenBy = time.Now().UTC(), actor
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "stocktake", "fixture", id, detail)
	})
}

// Stocktake lists fixtures that nobody has had in hand for the number of days
// in the settings, longest first. With all, every fixture in service.
func (s *Service) Stocktake(q string, all bool) ([]Row, Settings, error) {
	var out []Row
	var set Settings
	err := s.db.View(func(tx *store.Tx) error {
		set = s.set(tx)
		limit := time.Now().AddDate(0, 0, -int(set.SeenDays))
		out = s.rows(tx, func(r Row) bool {
			return r.Active() && (all || r.SeenAt.Before(limit)) && has(r.Label()+" "+r.Place()+" "+r.Owner+" "+r.AssetTag, q)
		})
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool {
		if all {
			return out[a].Place() < out[b].Place()
		}
		return out[a].SeenAt.Before(out[b].SeenAt)
	})
	return out, set, err
}

// AddFit assigns the fixture to an operation.
func (s *Service) AddFit(actor string, in Fit) error {
	in.Part, in.PartRev, in.Op = Code(in.Part), Code(in.PartRev), Code(in.Op)
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.fixtures.Get(tx, in.FixtureID); err != nil {
			return err
		}
		if _, dup := s.fits.First(tx, func(t Fit) bool {
			return t.FixtureID == in.FixtureID && t.Accepts(in.Part, in.PartRev, in.Op)
		}); dup {
			return fault.Invalid("part", "This part, revision and operation is already covered.")
		}
		if err := s.fits.Insert(tx, &in); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "assigned", "fixture", in.FixtureID, in.text())
	})
}

func (t Fit) text() string {
	rev := "all revisions"
	if t.PartRev != "" {
		rev = "revision " + t.PartRev
	}
	return fmt.Sprintf("%s, %s, operation %s", t.Part, rev, t.Op)
}

// DeleteFit withdraws an assignment and returns the fixture it belonged to.
func (s *Service) DeleteFit(actor string, id int64) (int64, error) {
	var fixture int64
	err := s.db.Update(func(tx *store.Tx) error {
		t, err := s.fits.Get(tx, id)
		if err != nil {
			return err
		}
		fixture = t.FixtureID
		if err := s.fits.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "assignment removed", "fixture", fixture, t.text())
	})
	return fixture, err
}

// FixtureView is everything on a fixture's page.
type FixtureView struct {
	Row
	Fits     []Fit
	Points   []Point
	Trends   []Trend
	Checks   []Check
	Loans    []Loan
	Repairs  []Repair
	Tasks    []TaskRow
	Settings Settings
	History  []audit.Entry
}

// FixtureByID returns a fixture with its records, newest first.
func (s *Service) FixtureByID(id int64) (FixtureView, error) {
	var v FixtureView
	err := s.db.View(func(tx *store.Tx) error {
		f, err := s.fixtures.Get(tx, id)
		if err != nil {
			return err
		}
		v.Settings = s.set(tx)
		v.Row = s.row(tx, v.Settings, f)
		v.Fits = s.fits.List(tx, func(t Fit) bool { return t.FixtureID == id })
		sort.SliceStable(v.Fits, func(a, b int) bool {
			return v.Fits[a].Part+"\x00"+v.Fits[a].Op < v.Fits[b].Part+"\x00"+v.Fits[b].Op
		})
		v.Points = s.points.List(tx, func(p Point) bool { return p.FixtureID == id })
		v.Trends = s.trends(tx, f, v.Points)
		v.Checks = newest(s.checks.List(tx, func(c Check) bool { return c.FixtureID == id }))
		v.Loans = newest(s.loans.List(tx, func(l Loan) bool { return l.FixtureID == id }))
		v.Repairs = newest(s.repairs.List(tx, func(r Repair) bool { return r.FixtureID == id }))
		v.Tasks = s.taskRows(tx, v.Settings, func(t Task) bool { return t.FixtureID == id })
		v.History = s.audit.For(tx, "fixture", id)
		return nil
	})
	return v, err
}

// ByNumber returns the fixture with this number.
func (s *Service) ByNumber(number string) (Row, error) {
	number = Code(number)
	var r Row
	err := s.db.View(func(tx *store.Tx) error {
		f, ok := s.fixtures.First(tx, func(f Fixture) bool { return f.Number == number })
		if !ok {
			return store.ErrNotFound
		}
		r = s.row(tx, s.set(tx), f)
		return nil
	})
	return r, err
}

func newest[T any](in []T) []T {
	for i, j := 0, len(in)-1; i < j; i, j = i+1, j-1 {
		in[i], in[j] = in[j], in[i]
	}
	return in
}
