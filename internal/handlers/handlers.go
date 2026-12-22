// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"fmt"
	"html/template"
	"net/url"
	"sort"
	"strconv"
	"time"

	"zenvosoft.com/fixture-and-jig-register/internal/domain"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/auth"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/fault"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/web"
)

const (
	maxCycles = 100_000_000
	maxMoney  = 10_000_000
)

type server struct {
	svc *domain.Service
}

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)
	app.Page("GET /find", auth.Viewer, s.find)

	app.Page("GET /fixtures", auth.Viewer, s.fixtureList)
	app.Page("GET /fixtures/export.csv", auth.Viewer, s.fixtureExport)
	app.Page("GET /fixtures/new", auth.Supervisor, s.fixtureNew)
	app.Page("POST /fixtures/new", auth.Supervisor, s.fixtureCreate)
	app.Page("GET /fixtures/{id}", auth.Viewer, s.fixtureView)
	app.Page("GET /fixtures/{id}/edit", auth.Supervisor, s.fixtureEdit)
	app.Page("POST /fixtures/{id}/edit", auth.Supervisor, s.fixtureUpdate)
	app.Page("POST /fixtures/{id}/fits", auth.Supervisor, s.fitAdd)
	app.Page("POST /fits/{id}/delete", auth.Supervisor, s.fitDelete)
	app.Page("POST /fixtures/{id}/state", auth.Supervisor, s.fixtureMove)
	app.Page("GET /fixtures/{id}/extend", auth.Supervisor, s.extendForm)
	app.Page("POST /fixtures/{id}/extend", auth.Supervisor, s.extendSave)

	app.Page("GET /fixtures/{id}/points/new", auth.Supervisor, s.pointNew)
	app.Page("POST /fixtures/{id}/points/new", auth.Supervisor, s.pointCreate)
	app.Page("GET /points/{id}/edit", auth.Supervisor, s.pointEdit)
	app.Page("POST /points/{id}/edit", auth.Supervisor, s.pointUpdate)
	app.Page("GET /fixtures/{id}/check", auth.Operator, s.checkForm)
	app.Page("POST /fixtures/{id}/check", auth.Operator, s.checkSave)
	app.Page("GET /checks", auth.Viewer, s.checkList)
	app.Page("GET /checks/export.csv", auth.Viewer, s.checkExport)
	app.Page("GET /checks/{id}", auth.Viewer, s.checkView)

	app.Page("GET /fixtures/{id}/issue", auth.Operator, s.issueForm)
	app.Page("POST /fixtures/{id}/issue", auth.Operator, s.issueSave)
	app.Page("GET /loans", auth.Viewer, s.loanList)
	app.Page("GET /loans/export.csv", auth.Viewer, s.loanExport)
	app.Page("GET /loans/{id}", auth.Viewer, s.loanView)
	app.Page("POST /loans/{id}/cycles", auth.Operator, s.loanCycles)
	app.Page("POST /loans/{id}/return", auth.Operator, s.loanReturn)

	app.Page("GET /fixtures/{id}/repair", auth.Operator, s.repairForm)
	app.Page("POST /fixtures/{id}/repair", auth.Operator, s.repairCreate)
	app.Page("GET /repairs", auth.Viewer, s.repairList)
	app.Page("GET /repairs/export.csv", auth.Viewer, s.repairExport)
	app.Page("GET /repairs/{id}", auth.Viewer, s.repairView)
	app.Page("POST /repairs/{id}/start", auth.Operator, s.repairStart)
	app.Page("POST /repairs/{id}/finish", auth.Operator, s.repairFinish)
	app.Page("POST /repairs/{id}/cancel", auth.Supervisor, s.repairCancel)

	app.Page("GET /fixtures/{id}/tasks/new", auth.Supervisor, s.taskNew)
	app.Page("POST /fixtures/{id}/tasks/new", auth.Supervisor, s.taskCreate)
	app.Page("GET /tasks/{id}/edit", auth.Supervisor, s.taskEdit)
	app.Page("POST /tasks/{id}/edit", auth.Supervisor, s.taskUpdate)
	app.Page("POST /tasks/{id}/done", auth.Operator, s.taskDone)

	app.Page("GET /due", auth.Viewer, s.due)
	app.Page("GET /stocktake", auth.Viewer, s.stocktake)
	app.Page("POST /fixtures/{id}/seen", auth.Operator, s.seen)
	app.Page("GET /reports", auth.Viewer, s.report)
	app.Page("GET /reports/export.csv", auth.Viewer, s.reportExport)
	app.Page("GET /settings", auth.Supervisor, s.settingsForm)
	app.Page("POST /settings", auth.Supervisor, s.settingsSave)

	app.API("GET /api/v1/fixtures", auth.Viewer, s.apiFixtures)
	app.API("GET /api/v1/fixtures/{number}", auth.Viewer, s.apiFixture)
	app.API("POST /api/v1/fixtures", auth.Supervisor, s.apiFixtureCreate)
	app.API("GET /api/v1/find", auth.Viewer, s.apiFind)
	app.API("POST /api/v1/cycles", auth.Operator, s.apiCycles)
}

func (s *server) dashboard(c *web.Ctx) error {
	d, err := s.svc.DashboardData()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}

type findPage struct {
	F       *web.Form
	Asked   bool
	Query   template.URL // passed on to the hand-out page
	Matches []domain.Match
}

func (s *server) find(c *web.Ctx) error {
	d := findPage{F: web.NewForm(map[string]string{"part": c.Query("part"), "rev": c.Query("rev"), "op": c.Query("op")})}
	if d.F.Get("part") != "" {
		d.Asked = true
		q := url.Values{"part": {d.F.Get("part")}, "part_rev": {d.F.Get("rev")}}
		d.Query = template.URL(q.Encode()) // Encode has escaped every value
		var err error
		if d.Matches, err = s.svc.Find(d.F.Get("part"), d.F.Get("rev"), d.F.Get("op")); err != nil {
			return err
		}
	}
	return c.Render("find", "Find a fixture", d)
}

type duePage struct {
	F     *web.Form
	Until time.Time
	Rows  []domain.Row
	Tasks []domain.TaskRow
}

func (s *server) due(c *web.Ctx) error {
	d := duePage{Until: queryDate(c, "until")}
	if d.Until.IsZero() {
		d.Until = domain.Today().AddDate(0, 0, 30)
	}
	d.F = web.NewForm(map[string]string{"until": web.FormatDate(d.Until)})
	var err error
	if d.Rows, d.Tasks, err = s.svc.Due(d.Until); err != nil {
		return err
	}
	return c.Render("due", "Due list", d)
}

type stocktakePage struct {
	F        *web.Form
	Rows     []domain.Row
	Pager    web.Pager
	Settings domain.Settings
	All      bool
}

func (s *server) stocktake(c *web.Ctx) error {
	d := stocktakePage{All: c.Query("all") == "on"}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "all": c.Query("all")})
	rows, set, err := s.svc.Stocktake(c.Query("q"), d.All)
	if err != nil {
		return err
	}
	d.Settings = set
	d.Rows, d.Pager = web.Paginate(c, rows, 50)
	return c.Render("stocktake", "Stocktake", d)
}

func (s *server) seen(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	place := f.Text("location", "Place", 40, false)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.Seen(c.Actor(), id, place); err != nil {
		return err
	}
	back := "/stocktake"
	if f.Get("all") == "on" {
		back += "?all=on"
	}
	return c.Redirect(back, "ok", "Confirmed.")
}

type settingsPage struct{ F *web.Form }

func (s *server) settingsForm(c *web.Ctx) error {
	v, err := s.svc.SettingsValue()
	if err != nil {
		return err
	}
	return c.Render("settings", "Settings", settingsPage{web.NewForm(map[string]string{
		"soon_days": whole(v.SoonDays), "soon_percent": whole(v.SoonPercent), "lift_kg": web.FormatFloat(v.LiftKg),
		"extend_days": whole(v.ExtendDays), "extend_percent": whole(v.ExtendPercent),
		"hourly_rate": web.FormatFloat(v.HourlyRate), "seen_days": whole(v.SeenDays),
	})})
}

func (s *server) settingsSave(c *web.Ctx) error {
	f := c.Form()
	in := domain.Settings{
		SoonDays:      f.Int("soon_days", "Days of warning", 0, 365, true),
		SoonPercent:   f.Int("soon_percent", "Share of the cycle interval", 1, 100, true),
		LiftKg:        f.Float("lift_kg", "Weight", 0, 10_000, true),
		ExtendDays:    f.Int("extend_days", "Longest extension in days", 0, 365, true),
		ExtendPercent: f.Int("extend_percent", "Longest extension in percent", 0, 100, true),
		HourlyRate:    f.Float("hourly_rate", "Hourly rate", 0, 10_000, true),
		SeenDays:      f.Int("seen_days", "Stocktake days", 1, 3650, true),
	}
	if f.OK() {
		err := s.svc.SaveSettings(c.Actor(), in)
		if err == nil {
			return c.Redirect("/settings", "ok", "Settings saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("settings", "Settings", settingsPage{f})
}

type reportPage struct {
	F       *web.Form
	Rows    []domain.Stat
	Total   domain.Stat
	Costs   []web.Point
	Pager   web.Pager
	Export  string
	HasRate bool
}

func (s *server) report(c *web.Ctx) error {
	from, to := period(c)
	rows, total, err := s.svc.Report(from, dayAfter(to))
	if err != nil {
		return err
	}
	set, err := s.svc.SettingsValue()
	if err != nil {
		return err
	}
	d := reportPage{Total: total, Export: exportLink(c, "/reports/export.csv"), HasRate: set.HourlyRate > 0}
	d.F = web.NewForm(map[string]string{"from": web.FormatDate(from), "to": web.FormatDate(to)})
	for _, r := range rows {
		if r.Cost > 0 && len(d.Costs) < 10 {
			d.Costs = append(d.Costs, web.Point{Label: r.Fixture.Label(), Value: r.Cost, Text: money(r.Cost)})
		}
	}
	d.Rows, d.Pager = web.Paginate(c, rows, 50)
	return c.Render("reports", "Reports", d)
}

func (s *server) reportExport(c *web.Ctx) error {
	from, to := period(c)
	rows, _, err := s.svc.Report(from, dayAfter(to))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			r.Fixture.Number, r.Fixture.Name, count(r.Uses), whole(r.Cycles), count(r.Checks), count(r.Failed), count(r.Suspects),
			count(r.Repairs), web.FormatFloat(float64(int(r.Bench.Minutes()))), money(r.Cost), money(r.CostPerThou()),
		})
	}
	return c.CSV("fixture-report.csv", []string{
		"fixture", "name", "uses", "cycles", "checks", "failed_checks", "uses_in_doubt", "repairs", "bench_minutes", "repair_cost", "cost_per_1000_cycles",
	}, out)
}

// formFault turns the errors of a small form without its own page into one
// message, which is shown on the page the form came from.
func formFault(f *web.Form) error {
	if f.OK() {
		return nil
	}
	messages := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		messages = append(messages, m)
	}
	sort.Strings(messages)
	return fault.Invalid("", "%s", messages[0])
}

// queryDate reads a local calendar date from the address, or the zero time.
func queryDate(c *web.Ctx, name string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// dayAfter turns an inclusive end date into an exclusive limit.
func dayAfter(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.AddDate(0, 0, 1)
}

// period reads from and to, defaulting to the last 90 days. Both are dates.
func period(c *web.Ctx) (from, to time.Time) {
	if to = queryDate(c, "to"); to.IsZero() {
		to = domain.Today()
	}
	if from = queryDate(c, "from"); from.IsZero() {
		from = to.AddDate(0, 0, -89)
	}
	return from, to
}

func exportLink(c *web.Ctx, path string) string {
	if c.R.URL.RawQuery == "" {
		return path
	}
	return path + "?" + c.R.URL.RawQuery
}

// stamp formats a time for exports and the API; zero gives "".
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func whole(n int64) string { return strconv.FormatInt(n, 10) }

func count(n int) string { return strconv.Itoa(n) }

func money(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func path(format string, id int64) string { return fmt.Sprintf(format, id) }
