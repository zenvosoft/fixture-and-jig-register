package handlers

import (
	"zenvosoft.com/fixture-and-jig-register/internal/domain"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/web"
)

var kindOptions = options("Machining fixture", "Drill jig", "Welding fixture", "Assembly jig", "Checking fixture", "Press nest", "Chuck or jaws", "Gripper", "Other")

var statusOptions = []web.Option{
	{Value: "usable", Label: "Can be handed out"},
	{Value: domain.StatusStore, Label: "In the store"},
	{Value: domain.StatusUse, Label: "In use"},
	{Value: domain.StatusHold, Label: "On hold"},
	{Value: domain.StatusRepair, Label: "In repair"},
	{Value: domain.StatusMissing, Label: "Missing"},
	{Value: domain.StatusRetired, Label: "Retired"},
}

var dueOptions = []web.Option{{Value: "overdue", Label: "Overdue"}, {Value: "soon", Label: "Due soon"}}

var actionOptions = []web.Option{
	{Value: domain.ActionHold, Label: "Put on hold until it is checked"},
	{Value: domain.ActionMissing, Label: "Report as missing"},
	{Value: domain.ActionFound, Label: "Found again"},
	{Value: domain.ActionRetire, Label: "Retire"},
	{Value: domain.ActionReinstate, Label: "Put back in service"},
}

func options(values ...string) []web.Option {
	out := make([]web.Option, 0, len(values))
	for _, v := range values {
		out = append(out, web.Option{Value: v, Label: v})
	}
	return out
}

type fixtureListPage struct {
	F        *web.Form
	Rows     []domain.Row
	Pager    web.Pager
	Statuses []web.Option
	Dues     []web.Option
	Export   string
}

func (s *server) fixtureList(c *web.Ctx) error {
	rows, err := s.svc.Fixtures(c.Query("q"), c.Query("status"), c.Query("due"))
	if err != nil {
		return err
	}
	d := fixtureListPage{Statuses: statusOptions, Dues: dueOptions, Export: exportLink(c, "/fixtures/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "status": c.Query("status"), "due": c.Query("due")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("fixtures", "Fixture register", d)
}

func (s *server) fixtureExport(c *web.Ctx) error {
	rows, err := s.svc.Fixtures(c.Query("q"), c.Query("status"), c.Query("due"))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			r.Number, r.Name, r.Kind, r.Owner, r.AssetTag, r.Place(), r.StatusText(), r.HoldReason, r.Drawing, r.Revision,
			web.FormatFloat(r.WeightKg), whole(r.Cycles), web.FormatDate(r.CheckedAt), web.FormatDate(r.DueDate()), whole(r.DueCycles()), r.DueText,
			web.FormatDate(r.SeenAt), money(r.Cost),
		})
	}
	return c.CSV("fixtures.csv", []string{
		"number", "name", "kind", "owner", "asset_tag", "place", "status", "reason", "drawing", "revision", "weight_kg", "cycles",
		"last_check", "check_due", "check_due_cycles", "check_state", "last_seen", "purchase_cost",
	}, out)
}

type fixturePage struct {
	domain.FixtureView
	F       *web.Form
	Actions []web.Option
}

func (s *server) fixturePage(c *web.Ctx, id int64, f *web.Form) error {
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	d := fixturePage{FixtureView: v, F: f}
	for _, a := range v.Actions() {
		for _, o := range actionOptions {
			if o.Value == a {
				d.Actions = append(d.Actions, o)
			}
		}
	}
	if f.OK() {
		return c.Render("fixture", v.Label(), d)
	}
	return c.RenderInvalid("fixture", v.Label(), d)
}

func (s *server) fixtureView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.fixturePage(c, id, web.NewForm(nil))
}

type fixtureFormPage struct {
	F      *web.Form
	New    bool
	Title  string
	Action string
	Back   string
	Kinds  []web.Option
}

func fixtureForm(f *web.Form, id int64) fixtureFormPage {
	if id == 0 {
		return fixtureFormPage{F: f, New: true, Title: "Add fixture", Action: "/fixtures/new", Back: "/fixtures", Kinds: kindOptions}
	}
	return fixtureFormPage{F: f, Title: "Edit fixture", Action: path("/fixtures/%d/edit", id), Back: path("/fixtures/%d", id), Kinds: kindOptions}
}

func readFixture(f *web.Form) domain.Fixture {
	return domain.Fixture{
		Number:      f.Text("number", "Fixture number", 40, true),
		Name:        f.Text("name", "Name", 120, true),
		Kind:        f.Choice("kind", "Kind", kindOptions, true),
		Owner:       f.Text("owner", "Owner", 80, false),
		AssetTag:    f.Text("asset_tag", "Owner's number", 60, false),
		Location:    f.Text("location", "Place in the store", 40, true),
		WeightKg:    f.Float("weight_kg", "Weight", 0, 100_000, false),
		Drawing:     f.Text("drawing", "Drawing number", 60, false),
		Cost:        f.Float("cost", "Purchase cost", 0, maxMoney, false),
		LifeCycles:  f.Int("life_cycles", "Planned life", 0, maxCycles, false),
		EveryMonths: f.Int("every_months", "Check interval in months", 0, 120, false),
		EveryCycles: f.Int("every_cycles", "Check interval in cycles", 0, maxCycles, false),
		Notes:       f.Text("notes", "Notes", 1000, false),
	}
}

func (s *server) fixtureNew(c *web.Ctx) error {
	d := fixtureForm(web.NewForm(map[string]string{"every_months": "12", "every_cycles": "0", "cycles": "0", "life_cycles": "0"}), 0)
	return c.Render("fixture_form", d.Title, d)
}

func (s *server) fixtureCreate(c *web.Ctx) error {
	f := c.Form()
	in := readFixture(f)
	in.Revision = f.Text("revision", "Fixture revision", 20, false)
	in.Cycles = f.Int("cycles", "Cycles so far", 0, maxCycles, false)
	if f.OK() {
		id, err := s.svc.SaveFixture(c.Actor(), 0, in)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", id), "ok", "Fixture added. Next: assign it to an operation and add check points.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := fixtureForm(f, 0)
	return c.RenderInvalid("fixture_form", d.Title, d)
}

func (s *server) fixtureEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	d := fixtureForm(web.NewForm(map[string]string{
		"number": v.Number, "name": v.Name, "kind": v.Kind, "owner": v.Owner, "asset_tag": v.AssetTag, "location": v.Location,
		"weight_kg": web.FormatFloat(v.WeightKg), "drawing": v.Drawing, "cost": web.FormatFloat(v.Cost), "life_cycles": whole(v.LifeCycles),
		"every_months": whole(v.EveryMonths), "every_cycles": whole(v.EveryCycles), "notes": v.Notes,
	}), id)
	return c.Render("fixture_form", d.Title, d)
}

func (s *server) fixtureUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readFixture(f)
	if f.OK() {
		_, err := s.svc.SaveFixture(c.Actor(), id, in)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", id), "ok", "Fixture saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d := fixtureForm(f, id)
	return c.RenderInvalid("fixture_form", d.Title, d)
}

func (s *server) fitAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.Fit{
		FixtureID: id,
		Part:      f.Text("part", "Part number", 60, true),
		PartRev:   f.Text("part_rev", "Part revision", 20, false),
		Op:        f.Text("op", "Operation", 20, true),
		Note:      f.Text("note", "Note", 200, false),
	}
	if f.OK() {
		err := s.svc.AddFit(c.Actor(), in)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", id), "ok", "Assigned.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return s.fixturePage(c, id, f)
}

func (s *server) fitDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	fixture, err := s.svc.DeleteFit(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(path("/fixtures/%d", fixture), "ok", "Assignment removed.")
}

func (s *server) fixtureMove(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	action := f.Choice("action", "Action", actionOptions, true)
	reason := f.Text("reason", "Reason", 300, true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.Move(c.Actor(), id, action, reason); err != nil {
		return err
	}
	return c.Redirect(path("/fixtures/%d", id), "ok", "State changed.")
}

type extendPage struct {
	F       *web.Form
	Fixture domain.FixtureView
}

func (s *server) extendForm(c *web.Ctx) error { return s.renderExtend(c, web.NewForm(nil)) }

func (s *server) renderExtend(c *web.Ctx, f *web.Form) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	if f.OK() {
		return c.Render("extend", "Postpone the check", extendPage{f, v})
	}
	return c.RenderInvalid("extend", "Postpone the check", extendPage{f, v})
}

func (s *server) extendSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	days := f.Int("days", "Days", 0, 365, false)
	cycles := f.Int("cycles", "Cycles", 0, maxCycles, false)
	reason := f.Text("reason", "Reason", 300, true)
	if f.OK() {
		err := s.svc.Extend(c.Actor(), id, days, cycles, reason)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", id), "ok", "The check was postponed.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return s.renderExtend(c, f)
}

var pointKinds = []web.Option{{Value: domain.PointMeasured, Label: "Measured, with limits"}, {Value: domain.PointVisual, Label: "Visual, good or not good"}}

type pointFormPage struct {
	F      *web.Form
	New    bool
	Title  string
	Action string
	Back   string
	Kinds  []web.Option
}

func readPoint(f *web.Form) domain.Point {
	p := domain.Point{
		Name:   f.Text("name", "Name", 100, true),
		Kind:   f.Choice("kind", "Kind", pointKinds, true),
		Unit:   f.Text("unit", "Unit", 10, false),
		Method: f.Text("method", "Method", 200, false),
	}
	measured := p.Kind == domain.PointMeasured
	p.Nominal = f.Float("nominal", "Nominal", -1e6, 1e6, measured)
	p.Lower = f.Float("lower", "Lower limit", -1e6, 1e6, measured)
	p.Upper = f.Float("upper", "Upper limit", -1e6, 1e6, measured)
	return p
}

func (s *server) pointNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	return c.Render("point_form", "Add check point", pointFormPage{
		F: web.NewForm(map[string]string{"kind": domain.PointMeasured, "unit": "mm"}), New: true, Title: "Add check point to " + v.Label(),
		Action: path("/fixtures/%d/points/new", id), Back: path("/fixtures/%d", id), Kinds: pointKinds,
	})
}

func (s *server) pointCreate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readPoint(f)
	in.FixtureID = id
	if f.OK() {
		_, err := s.svc.SavePoint(c.Actor(), 0, in)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", id), "ok", "Check point added.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("point_form", "Add check point", pointFormPage{
		F: f, New: true, Title: "Add check point", Action: path("/fixtures/%d/points/new", id), Back: path("/fixtures/%d", id), Kinds: pointKinds,
	})
}

func (s *server) pointEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, err := s.svc.PointByID(id)
	if err != nil {
		return err
	}
	return c.Render("point_form", "Edit check point", pointFormPage{
		F: web.NewForm(map[string]string{
			"name": p.Name, "kind": p.Kind, "unit": p.Unit, "method": p.Method, "nominal": web.FormatFloat(p.Nominal),
			"lower": web.FormatFloat(p.Lower), "upper": web.FormatFloat(p.Upper), "active": web.Checked(p.Active),
		}),
		Title: "Edit check point", Action: path("/points/%d/edit", id), Back: path("/fixtures/%d", p.FixtureID), Kinds: pointKinds,
	})
}

func (s *server) pointUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readPoint(f)
	in.Active = f.Bool("active")
	if f.OK() {
		fixture, err := s.svc.SavePoint(c.Actor(), id, in)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", fixture), "ok", "Check point saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	p, err := s.svc.PointByID(id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("point_form", "Edit check point", pointFormPage{
		F: f, Title: "Edit check point", Action: path("/points/%d/edit", id), Back: path("/fixtures/%d", p.FixtureID), Kinds: pointKinds,
	})
}

type taskFormPage struct {
	F      *web.Form
	New    bool
	Title  string
	Action string
	Back   string
}

func readTask(f *web.Form) domain.Task {
	return domain.Task{
		Name:        f.Text("name", "Task", 120, true),
		EveryDays:   f.Int("every_days", "Interval in days", 0, 3650, false),
		EveryCycles: f.Int("every_cycles", "Interval in cycles", 0, maxCycles, false),
	}
}

func (s *server) taskNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	return c.Render("task_form", "Add care task", taskFormPage{
		F: web.NewForm(nil), New: true, Title: "Add care task to " + v.Label(), Action: path("/fixtures/%d/tasks/new", id), Back: path("/fixtures/%d", id),
	})
}

func (s *server) taskCreate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readTask(f)
	in.FixtureID = id
	if f.OK() {
		_, err := s.svc.SaveTask(c.Actor(), 0, in)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", id), "ok", "Care task added. The interval starts today.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("task_form", "Add care task", taskFormPage{
		F: f, New: true, Title: "Add care task", Action: path("/fixtures/%d/tasks/new", id), Back: path("/fixtures/%d", id),
	})
}

func (s *server) taskEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	t, err := s.svc.TaskByID(id)
	if err != nil {
		return err
	}
	return c.Render("task_form", "Edit care task", taskFormPage{
		F: web.NewForm(map[string]string{
			"name": t.Name, "every_days": whole(t.EveryDays), "every_cycles": whole(t.EveryCycles), "active": web.Checked(t.Active),
		}),
		Title: "Edit care task", Action: path("/tasks/%d/edit", id), Back: path("/fixtures/%d", t.FixtureID),
	})
}

func (s *server) taskUpdate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := readTask(f)
	in.Active = f.Bool("active")
	if f.OK() {
		fixture, err := s.svc.SaveTask(c.Actor(), id, in)
		if err == nil {
			return c.Redirect(path("/fixtures/%d", fixture), "ok", "Care task saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	t, err := s.svc.TaskByID(id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("task_form", "Edit care task", taskFormPage{
		F: f, Title: "Edit care task", Action: path("/tasks/%d/edit", id), Back: path("/fixtures/%d", t.FixtureID),
	})
}

func (s *server) taskDone(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	note := f.Text("note", "Note", 300, false)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.DoTask(c.Actor(), id, note); err != nil {
		return err
	}
	t, err := s.svc.TaskByID(id)
	if err != nil {
		return err
	}
	return c.Redirect(path("/fixtures/%d", t.FixtureID), "ok", t.Name+": done.")
}
