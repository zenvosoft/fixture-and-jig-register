// Package domain holds the rules of a fixture store: which fixture fits which
// part, whether it may be used today, what was found when it was checked, how
// it wears, and what repairs cost. It knows nothing about HTTP.
package domain

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/fixture-and-jig-register/internal/platform/audit"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/store"
)

// Fixture states. A fixture goes back into the store only through a passed
// check when it was on hold, in repair, missing or retired.
const (
	StatusHold    = "hold"    // must not be used until it passes a check
	StatusStore   = "store"   // in the store
	StatusUse     = "use"     // at a machine
	StatusRepair  = "repair"  // on the toolmaker's bench
	StatusMissing = "missing" // not found
	StatusRetired = "retired"
)

// Check point kinds.
const (
	PointMeasured = "measured"
	PointVisual   = "visual"
)

// Conditions at return.
const (
	ConditionGood    = "good"
	ConditionWorn    = "worn"    // still usable, opens a repair that does not block
	ConditionDamaged = "damaged" // on hold, opens a repair that blocks
	ConditionMissing = "missing" // the fixture disappeared while it was out
)

// Repair kinds and states.
const (
	KindRepair = "repair"
	KindModify = "modify" // changes the fixture, so it gets a new revision

	RepairOpen      = "open"
	RepairWorking   = "working"
	RepairDone      = "done"
	RepairCancelled = "cancelled"
)

// Fixture is one physical fixture, jig or nest.
type Fixture struct {
	store.Meta
	Number      string  `json:"number"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	Owner       string  `json:"owner"`     // customer who owns it; "" = own property
	AssetTag    string  `json:"asset_tag"` // the owner's number on the plate
	Location    string  `json:"location"`  // place in the store
	WeightKg    float64 `json:"weight_kg"`
	Drawing     string  `json:"drawing"`
	Revision    string  `json:"revision"`
	Cost        float64 `json:"cost"`
	LifeCycles  int64   `json:"life_cycles"`  // planned life; 0 = not planned
	EveryMonths int64   `json:"every_months"` // check interval; 0 = not by time
	EveryCycles int64   `json:"every_cycles"` // check interval; 0 = not by use
	Notes       string  `json:"notes"`

	Status     string `json:"status"`
	HoldReason string `json:"hold_reason"`
	Cycles     int64  `json:"cycles"` // since new

	CheckedAt     time.Time `json:"checked_at"` // local date of the last pass
	CheckedCycles int64     `json:"checked_cycles"`

	// One extension is possible between two passed checks.
	ExtendDays   int64  `json:"extend_days"`
	ExtendCycles int64  `json:"extend_cycles"`
	ExtendNote   string `json:"extend_note"`

	SeenAt time.Time `json:"seen_at"` // last time somebody had it in hand
	SeenBy string    `json:"seen_by"`
}

// Label is the number and the name.
func (f Fixture) Label() string { return f.Number + " " + f.Name }

// Active reports whether the fixture still belongs to the equipment in use.
func (f Fixture) Active() bool { return f.Status != StatusRetired && f.Status != StatusMissing }

// Extended reports whether the check was postponed.
func (f Fixture) Extended() bool { return f.ExtendDays > 0 || f.ExtendCycles > 0 }

// DueDate is the last day of use before the next check:
// last pass + interval in months + extension. Zero when it is not limited by time.
func (f Fixture) DueDate() time.Time {
	if f.EveryMonths == 0 || f.CheckedAt.IsZero() {
		return time.Time{}
	}
	return AddMonths(f.CheckedAt, int(f.EveryMonths)).AddDate(0, 0, int(f.ExtendDays))
}

// DueCycles is the counter reading at which the next check is due:
// reading at the last pass + interval + extension. 0 when it is not limited by use.
func (f Fixture) DueCycles() int64 {
	if f.EveryCycles == 0 || f.CheckedAt.IsZero() {
		return 0
	}
	return f.CheckedCycles + f.EveryCycles + f.ExtendCycles
}

// CyclesLeft is what can still be produced before the next check.
func (f Fixture) CyclesLeft() int64 {
	if f.DueCycles() == 0 {
		return 0
	}
	return max(0, f.DueCycles()-f.Cycles)
}

// LifeUsed is the share of the planned life in percent.
func (f Fixture) LifeUsed() float64 {
	if f.LifeCycles == 0 {
		return 0
	}
	return float64(f.Cycles) / float64(f.LifeCycles) * 100
}

// StatusText is the status in words.
func (f Fixture) StatusText() string {
	switch f.Status {
	case StatusHold:
		return "On hold"
	case StatusStore:
		return "In the store"
	case StatusUse:
		return "In use"
	case StatusRepair:
		return "In repair"
	case StatusMissing:
		return "Missing"
	}
	return "Retired"
}

// StatusKind is the badge colour.
func (f Fixture) StatusKind() string {
	switch f.Status {
	case StatusStore:
		return "good"
	case StatusUse:
		return "info"
	case StatusHold, StatusRepair:
		return "warn"
	case StatusMissing:
		return "bad"
	}
	return "muted"
}

// Fit says that a fixture is made for an operation on a part.
type Fit struct {
	store.Meta
	FixtureID int64  `json:"fixture_id"`
	Part      string `json:"part"`
	PartRev   string `json:"part_rev"` // "" = every revision
	Op        string `json:"op"`
	Note      string `json:"note"`
}

// Accepts reports whether the fit covers this part, revision and operation.
// An empty revision in the question is accepted only by a fit for all revisions.
func (t Fit) Accepts(part, rev, op string) bool {
	return t.Part == part && t.Op == op && (t.PartRev == "" || t.PartRev == rev)
}

// Point is one thing to look at or measure when the fixture is checked.
type Point struct {
	store.Meta
	FixtureID int64   `json:"fixture_id"`
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Nominal   float64 `json:"nominal"`
	Lower     float64 `json:"lower"`
	Upper     float64 `json:"upper"`
	Unit      string  `json:"unit"`
	Method    string  `json:"method"`
	Active    bool    `json:"active"`
}

// Measured reports whether a number has to be entered.
func (p Point) Measured() bool { return p.Kind == PointMeasured }

// Field is the name of the input for this point.
func (p Point) Field() string { return fmt.Sprintf("p_%d", p.ID) }

// Limits prints the tolerance.
func (p Point) Limits() string { return limits(p.Kind, p.Lower, p.Upper, p.Unit) }

func limits(kind string, lower, upper float64, unit string) string {
	if kind != PointMeasured {
		return "visual"
	}
	return strings.TrimSpace(fmt.Sprintf("%s to %s %s", number(lower), number(upper), unit))
}

// Check is one completed inspection of a fixture.
type Check struct {
	store.Meta
	FixtureID int64     `json:"fixture_id"`
	Date      time.Time `json:"date"`
	Cycles    int64     `json:"cycles"`
	Reason    string    `json:"reason"`
	Gauges    string    `json:"gauges"`
	Passed    bool      `json:"passed"`
	Note      string    `json:"note"`
	By        string    `json:"by"`
}

// Number is the printed check number.
func (c Check) Number() string { return fmt.Sprintf("C-%05d", c.ID) }

// Result is the finding at one point. It keeps a copy of the limits that were
// valid on that day, so later changes of the plan do not rewrite history.
type Result struct {
	store.Meta
	CheckID   int64   `json:"check_id"`
	FixtureID int64   `json:"fixture_id"`
	PointID   int64   `json:"point_id"`
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Lower     float64 `json:"lower"`
	Upper     float64 `json:"upper"`
	Unit      string  `json:"unit"`
	Value     float64 `json:"value"`
	OK        bool    `json:"ok"`
}

// Limits prints the tolerance of that day.
func (r Result) Limits() string { return limits(r.Kind, r.Lower, r.Upper, r.Unit) }

// ValueText prints the finding.
func (r Result) ValueText() string {
	if r.Kind != PointMeasured {
		if r.OK {
			return "good"
		}
		return "not good"
	}
	return strings.TrimSpace(number(r.Value) + " " + r.Unit)
}

// Used is how much of the tolerance the value takes up in percent:
// distance from the middle ÷ half the tolerance × 100. 100 is on the limit.
func (r Result) Used() float64 {
	half := (r.Upper - r.Lower) / 2
	if r.Kind != PointMeasured || half <= 0 {
		return 0
	}
	return math.Abs(r.Value-(r.Lower+half)) / half * 100
}

// Loan is one use of a fixture at a machine.
type Loan struct {
	store.Meta
	FixtureID  int64     `json:"fixture_id"`
	Machine    string    `json:"machine"`
	Job        string    `json:"job"`
	Part       string    `json:"part"`
	PartRev    string    `json:"part_rev"`
	Op         string    `json:"op"`
	Person     string    `json:"person"`
	Planned    int64     `json:"planned"`
	DueBack    time.Time `json:"due_back"` // local date; zero = open end
	Cycles     int64     `json:"cycles"`
	ReturnedAt time.Time `json:"returned_at"`
	ReturnedBy string    `json:"returned_by"`
	Condition  string    `json:"condition"`
	Note       string    `json:"note"`
	By         string    `json:"by"`
}

// Open reports whether the fixture is still out.
func (l Loan) Open() bool { return l.ReturnedAt.IsZero() }

// Late reports whether it should have been back before today.
func (l Loan) Late() bool { return l.Open() && !l.DueBack.IsZero() && l.DueBack.Before(Today()) }

// StatusText is the status in words.
func (l Loan) StatusText() string {
	switch {
	case l.Late():
		return "Late"
	case l.Open():
		return "Out"
	}
	return "Back, " + map[string]string{
		ConditionGood: "good", ConditionWorn: "worn", ConditionDamaged: "damaged", ConditionMissing: "missing",
	}[l.Condition]
}

// StatusKind is the badge colour.
func (l Loan) StatusKind() string {
	switch {
	case l.Late(), l.Condition == ConditionDamaged, l.Condition == ConditionMissing:
		return "bad"
	case l.Open():
		return "info"
	case l.Condition == ConditionWorn:
		return "warn"
	}
	return "muted"
}

// CycleReport is one message of a machine counter.
type CycleReport struct {
	store.Meta
	LoanID int64  `json:"loan_id"`
	Cycles int64  `json:"cycles"`
	Ref    string `json:"ref"`
	By     string `json:"by"`
}

// Repair is a job for the toolmaker.
type Repair struct {
	store.Meta
	FixtureID  int64     `json:"fixture_id"`
	Kind       string    `json:"kind"`
	Problem    string    `json:"problem"`
	Source     string    `json:"source"`
	Blocks     bool      `json:"blocks"` // the fixture must not be used before it is done
	Status     string    `json:"status"`
	Toolmaker  string    `json:"toolmaker"`
	StartedAt  time.Time `json:"started_at"`
	EndedAt    time.Time `json:"ended_at"`
	Work       string    `json:"work"`
	Minutes    int64     `json:"minutes"`
	LabourCost float64   `json:"labour_cost"` // minutes at the rate of that day
	Material   float64   `json:"material"`
	Revision   string    `json:"revision"` // new fixture revision, for modifications
	By         string    `json:"by"`
}

// Number is the printed repair number.
func (r Repair) Number() string { return fmt.Sprintf("R-%05d", r.ID) }

// Open reports whether the work is still to be done.
func (r Repair) Open() bool { return r.Status == RepairOpen || r.Status == RepairWorking }

// Cost is labour + material.
func (r Repair) Cost() float64 { return r.LabourCost + r.Material }

// Bench is the time on the bench, up to now when it is still there.
func (r Repair) Bench() time.Duration {
	switch {
	case r.StartedAt.IsZero():
		return 0
	case r.EndedAt.IsZero():
		return time.Since(r.StartedAt)
	}
	return r.EndedAt.Sub(r.StartedAt)
}

// KindText is the kind in words.
func (r Repair) KindText() string {
	if r.Kind == KindModify {
		return "Modification"
	}
	return "Repair"
}

// StatusText is the status in words.
func (r Repair) StatusText() string {
	return map[string]string{RepairOpen: "Waiting", RepairWorking: "In work", RepairDone: "Done", RepairCancelled: "Cancelled"}[r.Status]
}

// StatusKind is the badge colour.
func (r Repair) StatusKind() string {
	switch r.Status {
	case RepairOpen:
		if r.Blocks {
			return "bad"
		}
		return "warn"
	case RepairWorking:
		return "info"
	case RepairDone:
		return "good"
	}
	return "muted"
}

// Task is recurring care such as cleaning, greasing or changing a pin.
type Task struct {
	store.Meta
	FixtureID   int64     `json:"fixture_id"`
	Name        string    `json:"name"`
	EveryDays   int64     `json:"every_days"`   // 0 = not by time
	EveryCycles int64     `json:"every_cycles"` // 0 = not by use
	LastDone    time.Time `json:"last_done"`    // local date
	LastCycles  int64     `json:"last_cycles"`
	Active      bool      `json:"active"`
}

// DueDate is the day on which the task is due, or zero.
func (t Task) DueDate() time.Time {
	if t.EveryDays == 0 {
		return time.Time{}
	}
	return t.LastDone.AddDate(0, 0, int(t.EveryDays))
}

// DueCycles is the counter reading at which the task is due, or 0.
func (t Task) DueCycles() int64 {
	if t.EveryCycles == 0 {
		return 0
	}
	return t.LastCycles + t.EveryCycles
}

// TaskDone records that a task was carried out.
type TaskDone struct {
	store.Meta
	TaskID    int64     `json:"task_id"`
	FixtureID int64     `json:"fixture_id"`
	Name      string    `json:"name"`
	Date      time.Time `json:"date"`
	Cycles    int64     `json:"cycles"`
	Note      string    `json:"note"`
	By        string    `json:"by"`
}

// Settings is a single record.
type Settings struct {
	store.Meta
	SoonDays      int64   `json:"soon_days"`      // warn this many days before a check or task
	SoonPercent   int64   `json:"soon_percent"`   // warn when this much of the cycle interval is used
	LiftKg        float64 `json:"lift_kg"`        // heavier fixtures show a lifting notice
	ExtendDays    int64   `json:"extend_days"`    // longest extension of a check
	ExtendPercent int64   `json:"extend_percent"` // longest extension, share of the cycle interval
	HourlyRate    float64 `json:"hourly_rate"`    // toolmaker
	SeenDays      int64   `json:"seen_days"`      // stocktake: list what was not seen for so long
}

func defaults() Settings {
	return Settings{SoonDays: 14, SoonPercent: 90, LiftKg: 15, ExtendDays: 30, ExtendPercent: 10, HourlyRate: 0, SeenDays: 365}
}

// Service holds the tables and applies the rules.
type Service struct {
	db    *store.DB
	audit *audit.Log

	fixtures *store.Table[Fixture, *Fixture]
	fits     *store.Table[Fit, *Fit]
	points   *store.Table[Point, *Point]
	checks   *store.Table[Check, *Check]
	results  *store.Table[Result, *Result]
	loans    *store.Table[Loan, *Loan]
	reports  *store.Table[CycleReport, *CycleReport]
	repairs  *store.Table[Repair, *Repair]
	tasks    *store.Table[Task, *Task]
	done     *store.Table[TaskDone, *TaskDone]
	settings *store.Table[Settings, *Settings]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, audit: log,
		fixtures: store.NewTable[Fixture](db, "fixtures"),
		fits:     store.NewTable[Fit](db, "fits"),
		points:   store.NewTable[Point](db, "points"),
		checks:   store.NewTable[Check](db, "checks"),
		results:  store.NewTable[Result](db, "results"),
		loans:    store.NewTable[Loan](db, "loans"),
		reports:  store.NewTable[CycleReport](db, "cycle_reports"),
		repairs:  store.NewTable[Repair](db, "repairs"),
		tasks:    store.NewTable[Task](db, "tasks"),
		done:     store.NewTable[TaskDone](db, "task_done"),
		settings: store.NewTable[Settings](db, "settings"),
	}
}

// Today is the start of the current day in server local time.
func Today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// AddMonths moves a date by whole months. If the target month is shorter, the
// result is its last day: 31 January + 1 month is 28 or 29 February.
func AddMonths(t time.Time, months int) time.Time {
	t = t.Local()
	first := time.Date(t.Year(), t.Month()+time.Month(months), 1, 0, 0, 0, 0, time.Local)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1)
}

// Code brings numbers and part numbers into one spelling.
func Code(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), " ")) }

func day(t time.Time) string { return t.Local().Format("2 Jan 2006") }

func number(v float64) string { return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64) }

func has(text, q string) bool {
	text = strings.ToLower(text)
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}
