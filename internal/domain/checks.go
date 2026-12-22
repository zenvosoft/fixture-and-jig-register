package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"zenvosoft.com/fixture-and-jig-register/internal/platform/fault"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/store"
)

// SavePoint adds a check point (id 0) or changes one. Old results keep the
// limits they were judged with.
func (s *Service) SavePoint(actor string, id int64, in Point) (int64, error) {
	if in.Kind == PointMeasured {
		if in.Lower >= in.Upper {
			return 0, fault.Invalid("upper", "The upper limit must be above the lower limit.")
		}
		if in.Nominal < in.Lower || in.Nominal > in.Upper {
			return 0, fault.Invalid("nominal", "The nominal value lies outside the limits.")
		}
	} else {
		in.Nominal, in.Lower, in.Upper, in.Unit = 0, 0, 0, ""
	}
	fixture := in.FixtureID
	err := s.db.Update(func(tx *store.Tx) error {
		if id == 0 {
			if _, err := s.fixtures.Get(tx, in.FixtureID); err != nil {
				return err
			}
			in.Active = true
			if err := s.points.Insert(tx, &in); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "check point added", "fixture", fixture, in.Name+", "+in.Limits())
		}
		p, err := s.points.Get(tx, id)
		if err != nil {
			return err
		}
		if p.Kind != in.Kind && s.results.Count(tx, func(r Result) bool { return r.PointID == id }) > 0 {
			return fault.Invalid("kind", "This point has results. Switch it off and add a new one instead.")
		}
		fixture = p.FixtureID
		in.Meta, in.FixtureID = p.Meta, p.FixtureID
		if err := s.points.Update(tx, &in); err != nil {
			return err
		}
		detail := in.Name + ", " + p.Limits() + " → " + in.Limits()
		if !in.Active {
			detail = in.Name + ", switched off"
		}
		return s.audit.Add(tx, actor, "check point changed", "fixture", fixture, detail)
	})
	return fixture, err
}

// PointByID returns a check point.
func (s *Service) PointByID(id int64) (Point, error) {
	var p Point
	err := s.db.View(func(tx *store.Tx) (err error) { p, err = s.points.Get(tx, id); return err })
	return p, err
}

// Finding is the entry for one check point. OK is used for visual points.
type Finding struct {
	Value float64
	OK    bool
}

// SaveCheck records an inspection. A pass releases the fixture and starts the
// intervals again. One result outside its limits fails the whole check, puts the
// fixture on hold and opens a repair that blocks it.
func (s *Service) SaveCheck(actor string, in Check, findings map[int64]Finding) (int64, error) {
	if in.Date.After(time.Now()) {
		return 0, fault.Invalid("date", "The check cannot be in the future.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		f, err := s.fixtures.Get(tx, in.FixtureID)
		if err != nil {
			return err
		}
		switch f.Status {
		case StatusStore, StatusHold:
		case StatusUse:
			return fault.Invalid("", "Book the fixture back in before you check it.")
		case StatusRepair:
			return fault.Invalid("", "Finish the repair before you check the fixture.")
		default:
			return fault.Invalid("", "The fixture is %s.", strings.ToLower(f.StatusText()))
		}
		if last, ok := s.lastCheck(tx, f.ID); ok && in.Date.Before(last.Date) {
			return fault.Invalid("date", "There is already a check of %s.", day(last.Date))
		}
		points := s.points.List(tx, func(p Point) bool { return p.FixtureID == f.ID && p.Active })
		if len(points) == 0 {
			return fault.Invalid("", "Add at least one check point first.")
		}
		var rows []Result
		var bad []string
		for _, p := range points {
			x, ok := findings[p.ID]
			if !ok {
				return fault.Invalid(p.Field(), "%s has no result.", p.Name)
			}
			r := Result{
				FixtureID: f.ID, PointID: p.ID, Name: p.Name, Kind: p.Kind,
				Lower: p.Lower, Upper: p.Upper, Unit: p.Unit, Value: x.Value, OK: x.OK,
			}
			if p.Measured() {
				r.OK = x.Value >= p.Lower && x.Value <= p.Upper
			}
			if !r.OK {
				bad = append(bad, p.Name+" "+r.ValueText())
			}
			rows = append(rows, r)
		}
		in.Cycles, in.Passed, in.By = f.Cycles, len(bad) == 0, actor
		b, blocked := s.blocking(tx, f.ID)
		if in.Passed && blocked {
			return fault.Invalid("", "%s is still open and blocks the fixture. Finish or cancel it first.", b.Number())
		}
		if err := s.checks.Insert(tx, &in); err != nil {
			return err
		}
		for i := range rows {
			rows[i].CheckID = in.ID
			if err := s.results.Insert(tx, &rows[i]); err != nil {
				return err
			}
		}
		detail := in.Number() + " passed"
		if in.Passed {
			f.Status, f.HoldReason = StatusStore, ""
			f.CheckedAt, f.CheckedCycles = in.Date, f.Cycles
			f.ExtendDays, f.ExtendCycles, f.ExtendNote = 0, 0, ""
		} else {
			problem := "Failed " + in.Number() + ": " + strings.Join(bad, ", ")
			detail = problem
			f.Status, f.HoldReason = StatusHold, problem
			if !blocked {
				if err := s.repairs.Insert(tx, &Repair{
					FixtureID: f.ID, Kind: KindRepair, Problem: problem, Source: "check " + in.Number(),
					Blocks: true, Status: RepairOpen, By: actor,
				}); err != nil {
					return err
				}
			}
		}
		f.SeenAt, f.SeenBy = time.Now().UTC(), actor
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "checked", "fixture", f.ID, detail)
	})
	return in.ID, err
}

func (s *Service) lastCheck(tx *store.Tx, fixture int64) (Check, bool) {
	list := s.checks.List(tx, func(c Check) bool { return c.FixtureID == fixture })
	if len(list) == 0 {
		return Check{}, false
	}
	return list[len(list)-1], true
}

// Extend postpones a check once, within the limits of the settings.
func (s *Service) Extend(actor string, id, days, cycles int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		f, err := s.fixtures.Get(tx, id)
		if err != nil {
			return err
		}
		set := s.set(tx)
		switch {
		case f.Status != StatusStore && f.Status != StatusUse:
			return fault.Invalid("", "Only a fixture that has passed its last check can get an extension. This one is %s.", strings.ToLower(f.StatusText()))
		case f.Extended():
			return fault.Invalid("", "The check was already postponed once. It has to be done now.")
		case days == 0 && cycles == 0:
			return fault.Invalid("days", "Enter days, cycles or both.")
		case days > 0 && f.EveryMonths == 0:
			return fault.Invalid("days", "This fixture has no interval in months.")
		case cycles > 0 && f.EveryCycles == 0:
			return fault.Invalid("cycles", "This fixture has no interval in cycles.")
		case days > set.ExtendDays:
			return fault.Invalid("days", "At most %d days are allowed.", set.ExtendDays)
		case cycles*100 > set.ExtendPercent*f.EveryCycles:
			return fault.Invalid("cycles", "At most %d cycles are allowed, %d%% of the interval.", set.ExtendPercent*f.EveryCycles/100, set.ExtendPercent)
		}
		f.ExtendDays, f.ExtendCycles, f.ExtendNote = days, cycles, reason+" ("+actor+")"
		if err := s.fixtures.Update(tx, &f); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "check postponed", "fixture", id, fmt.Sprintf("by %d days and %d cycles: %s", days, cycles, reason))
	})
}

// CheckView is a check with its results and, when it failed, the work whose
// parts are in doubt.
type CheckView struct {
	Check
	Fixture Fixture
	Results []Result
	Suspect []Loan
	Since   time.Time // the pass before the failure; zero = there was none
}

// CheckByID returns one check.
func (s *Service) CheckByID(id int64) (CheckView, error) {
	var v CheckView
	err := s.db.View(func(tx *store.Tx) error {
		c, err := s.checks.Get(tx, id)
		if err != nil {
			return err
		}
		v.Check = c
		if v.Fixture, err = s.fixtures.Get(tx, c.FixtureID); err != nil {
			return err
		}
		v.Results = s.results.List(tx, func(r Result) bool { return r.CheckID == id })
		if !c.Passed {
			v.Suspect, v.Since = s.suspect(tx, c)
		}
		return nil
	})
	return v, err
}

// suspect lists the uses between the pass before a failed check and that check.
// Parts made in this time may have been made in a fixture that was out of
// tolerance.
func (s *Service) suspect(tx *store.Tx, failed Check) ([]Loan, time.Time) {
	var since, date time.Time
	for _, c := range s.checks.List(tx, func(c Check) bool { return c.FixtureID == failed.FixtureID && c.ID < failed.ID }) {
		if c.Passed {
			since, date = c.CreatedAt, c.Date
		}
	}
	return newest(s.loans.List(tx, func(l Loan) bool {
		return l.FixtureID == failed.FixtureID && !l.CreatedAt.Before(since) && l.CreatedAt.Before(failed.CreatedAt)
	})), date
}

// CheckRow is a check in a list.
type CheckRow struct {
	Check
	Fixture Fixture
	Suspect int // uses in doubt after a failure
}

// Checks lists inspections, newest first. result is "", "pass" or "fail".
func (s *Service) Checks(q, result string, from, to time.Time) ([]CheckRow, error) {
	var out []CheckRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, c := range newest(s.checks.List(tx, func(c Check) bool {
			return (result == "" || (result == "pass") == c.Passed) &&
				(from.IsZero() || !c.Date.Before(from)) && (to.IsZero() || c.Date.Before(to))
		})) {
			f, err := s.fixtures.Get(tx, c.FixtureID)
			if err != nil {
				return err
			}
			if !has(c.Number()+" "+f.Label()+" "+c.By+" "+c.Reason, q) {
				continue
			}
			r := CheckRow{Check: c, Fixture: f}
			if !c.Passed {
				list, _ := s.suspect(tx, c)
				r.Suspect = len(list)
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// Trend is the wear of one measured point since the last finished repair.
type Trend struct {
	Point
	Last     Result
	Results  int     // used for the line
	PerThou  float64 // change per 1,000 cycles
	LimitAt  int64   // counter reading at which the line meets a limit; 0 = no forecast
	TooEarly bool    // that is before the next check is due
}

// trends fits a straight line through value over cycles by least squares and
// extends it to the limit it moves towards. It needs three results at different
// counter readings, all taken after the last finished repair, because a repair
// makes a jump.
func (s *Service) trends(tx *store.Tx, f Fixture, points []Point) []Trend {
	var repaired time.Time
	for _, r := range s.repairs.List(tx, func(r Repair) bool { return r.FixtureID == f.ID && r.Status == RepairDone }) {
		if r.EndedAt.After(repaired) {
			repaired = r.EndedAt
		}
	}
	cycles := map[int64]int64{}
	for _, c := range s.checks.List(tx, func(c Check) bool { return c.FixtureID == f.ID && c.CreatedAt.After(repaired) }) {
		cycles[c.ID] = c.Cycles
	}
	var out []Trend
	for _, p := range points {
		if !p.Measured() || !p.Active {
			continue
		}
		t := Trend{Point: p}
		var x, y []float64
		for _, r := range s.results.List(tx, func(r Result) bool { return r.PointID == p.ID }) {
			t.Last = r
			if c, ok := cycles[r.CheckID]; ok {
				x, y = append(x, float64(c)), append(y, r.Value)
			}
		}
		t.Results = len(x)
		if slope, start, ok := line(x, y); ok {
			t.PerThou = slope * 1000
			t.LimitAt = meets(slope, start, p.Lower, p.Upper, f.Cycles)
			t.TooEarly = t.LimitAt > 0 && f.DueCycles() > 0 && t.LimitAt < f.DueCycles()
		}
		out = append(out, t)
	}
	return out
}

// line returns slope and value at zero of the least squares line.
func line(x, y []float64) (slope, start float64, ok bool) {
	n := float64(len(x))
	if len(x) < 3 {
		return 0, 0, false
	}
	var mx, my, sxx, sxy float64
	for i := range x {
		mx += x[i] / n
		my += y[i] / n
	}
	for i := range x {
		sxx += (x[i] - mx) * (x[i] - mx)
		sxy += (x[i] - mx) * (y[i] - my)
	}
	if sxx == 0 {
		return 0, 0, false
	}
	slope = sxy / sxx
	return slope, my - slope*mx, true
}

// meets returns the counter reading at which the line reaches the limit it
// moves towards, not earlier than now. 0 means it does not within ten million
// cycles.
func meets(slope, start, lower, upper float64, now int64) int64 {
	limit := upper
	if slope < 0 {
		limit = lower
	}
	if slope == 0 {
		return 0
	}
	at := (limit - start) / slope
	if math.IsNaN(at) || at > float64(now)+1e7 {
		return 0
	}
	return max(now, int64(math.Floor(at+1e-6)))
}
