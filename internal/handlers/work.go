package handlers

import (
	"zenvosoft.com/fixture-and-jig-register/internal/domain"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/web"
)

var reasonOptions = options("Due check", "First check", "After repair", "After a crash", "Complaint about parts", "Before a new job", "Other")

var resultOptions = []web.Option{{Value: "ok", Label: "Good"}, {Value: "nok", Label: "Not good"}}

var passOptions = []web.Option{{Value: "pass", Label: "Passed"}, {Value: "fail", Label: "Failed"}}

type checkPage struct {
	F       *web.Form
	Fixture domain.FixtureView
	Reasons []web.Option
	Results []web.Option
}

func (s *server) checkForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	reason := "Due check"
	if v.CheckedAt.IsZero() {
		reason = "First check"
	}
	f := web.NewForm(map[string]string{"date": web.FormatDate(domain.Today()), "reason": reason})
	return c.Render("check_form", "Check fixture", checkPage{f, v, reasonOptions, resultOptions})
}

func (s *server) checkSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.Check{
		FixtureID: id,
		Date:      f.Date("date", "Date", true),
		Reason:    f.Choice("reason", "Reason", reasonOptions, true),
		Gauges:    f.Text("gauges", "Gauges used", 200, false),
		Note:      f.Text("note", "Note", 500, false),
	}
	findings := map[int64]domain.Finding{}
	for _, p := range v.Points {
		switch {
		case !p.Active:
		case p.Measured():
			findings[p.ID] = domain.Finding{Value: f.Float(p.Field(), p.Name, -1e6, 1e6, true)}
		default:
			findings[p.ID] = domain.Finding{OK: f.Choice(p.Field(), p.Name, resultOptions, true) == "ok"}
		}
	}
	if f.OK() {
		check, err := s.svc.SaveCheck(c.Actor(), in, findings)
		if err == nil {
			return c.Redirect(path("/checks/%d", check), "ok", "Check recorded.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("check_form", "Check fixture", checkPage{f, v, reasonOptions, resultOptions})
}

func (s *server) checkView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.CheckByID(id)
	if err != nil {
		return err
	}
	return c.Render("check", "Check "+v.Number(), v)
}

type listPage[T any] struct {
	F      *web.Form
	Rows   []T
	Pager  web.Pager
	States []web.Option
	Export string
}

func (s *server) checkList(c *web.Ctx) error {
	rows, err := s.svc.Checks(c.Query("q"), c.Query("result"), queryDate(c, "from"), dayAfter(queryDate(c, "to")))
	if err != nil {
		return err
	}
	d := listPage[domain.CheckRow]{States: passOptions, Export: exportLink(c, "/checks/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "result": c.Query("result"), "from": c.Query("from"), "to": c.Query("to")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("checks", "Checks", d)
}

func (s *server) checkExport(c *web.Ctx) error {
	rows, err := s.svc.Checks(c.Query("q"), c.Query("result"), queryDate(c, "from"), dayAfter(queryDate(c, "to")))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		result := "passed"
		if !r.Passed {
			result = "failed"
		}
		out = append(out, []string{r.Number(), r.Fixture.Number, r.Fixture.Name, web.FormatDate(r.Date), whole(r.Cycles), r.Reason, result, count(r.Suspect), r.Gauges, r.By, r.Note})
	}
	return c.CSV("checks.csv", []string{"check", "fixture", "name", "date", "cycles", "reason", "result", "uses_in_doubt", "gauges", "by", "note"}, out)
}

type issuePage struct {
	F       *web.Form
	Fixture domain.FixtureView
}

func (s *server) issueForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"part": c.Query("part"), "part_rev": c.Query("part_rev"), "op": c.Query("op"), "person": c.User.Name})
	if f.Get("part") == "" && len(v.Fits) == 1 {
		f.Values.Set("part", v.Fits[0].Part)
		f.Values.Set("part_rev", v.Fits[0].PartRev)
		f.Values.Set("op", v.Fits[0].Op)
	}
	return c.Render("issue", "Hand out", issuePage{f, v})
}

func (s *server) issueSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.Loan{
		FixtureID: id,
		Machine:   f.Text("machine", "Machine", 60, true),
		Job:       f.Text("job", "Job", 60, true),
		Part:      f.Text("part", "Part number", 60, true),
		PartRev:   f.Text("part_rev", "Part revision", 20, false),
		Op:        f.Text("op", "Operation", 20, true),
		Person:    f.Text("person", "Taken by", 80, true),
		Planned:   f.Int("planned", "Planned cycles", 0, maxCycles, false),
		DueBack:   f.Date("due_back", "Back by", false),
	}
	if f.OK() {
		loan, err := s.svc.Issue(c.Actor(), in)
		if err == nil {
			return c.Redirect(path("/loans/%d", loan), "ok", "Handed out.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("issue", "Hand out", issuePage{f, v})
}

var loanStates = []web.Option{{Value: "out", Label: "Out"}, {Value: "late", Label: "Late"}, {Value: "back", Label: "Back"}}

// loanState shows what is out unless another state was chosen.
func loanState(c *web.Ctx) string {
	if !c.R.URL.Query().Has("state") {
		return "out"
	}
	return c.Query("state")
}

func (s *server) loanList(c *web.Ctx) error {
	rows, err := s.svc.Loans(c.Query("q"), loanState(c), queryDate(c, "from"), dayAfter(queryDate(c, "to")))
	if err != nil {
		return err
	}
	d := listPage[domain.LoanRow]{States: loanStates, Export: exportLink(c, "/loans/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "state": loanState(c), "from": c.Query("from"), "to": c.Query("to")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("loans", "In use", d)
}

func (s *server) loanExport(c *web.Ctx) error {
	rows, err := s.svc.Loans(c.Query("q"), loanState(c), queryDate(c, "from"), dayAfter(queryDate(c, "to")))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			r.Fixture.Number, r.Fixture.Name, r.Machine, r.Job, r.Part, r.PartRev, r.Op, r.Person, stamp(r.CreatedAt),
			web.FormatDate(r.DueBack), stamp(r.ReturnedAt), whole(r.Cycles), r.Condition, r.Note,
		})
	}
	return c.CSV("fixture-use.csv", []string{
		"fixture", "name", "machine", "job", "part", "part_revision", "operation", "taken_by", "out_utc", "back_by", "returned_utc", "cycles", "condition", "note",
	}, out)
}

var conditionOptions = []web.Option{
	{Value: domain.ConditionGood, Label: "Good"},
	{Value: domain.ConditionWorn, Label: "Worn, can still be used"},
	{Value: domain.ConditionDamaged, Label: "Damaged, must not be used"},
}

type loanPage struct {
	F          *web.Form
	Loan       domain.LoanRow
	Conditions []web.Option
}

func (s *server) loanPage(c *web.Ctx, id int64, f *web.Form) error {
	v, err := s.svc.LoanByID(id)
	if err != nil {
		return err
	}
	if f == nil {
		f = web.NewForm(map[string]string{"cycles": whole(v.Cycles), "location": v.Fixture.Location, "condition": domain.ConditionGood})
	}
	d := loanPage{f, v, conditionOptions}
	if f.OK() {
		return c.Render("loan", "Use of "+v.Fixture.Number, d)
	}
	return c.RenderInvalid("loan", "Use of "+v.Fixture.Number, d)
}

func (s *server) loanView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.loanPage(c, id, nil)
}

func (s *server) loanCycles(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	n := f.Int("add", "Cycles", 1, maxCycles, true)
	if err := formFault(f); err != nil {
		return err
	}
	r, _, err := s.svc.AddCycles(c.Actor(), id, n, "")
	if err != nil {
		return err
	}
	if r.DueText == "Overdue" {
		return c.Redirect(path("/loans/%d", id), "ok", "Counted. The check of this fixture is due now: bring it back.")
	}
	return c.Redirect(path("/loans/%d", id), "ok", "Counted.")
}

func (s *server) loanReturn(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.ReturnInput{
		Cycles:    f.Int("cycles", "Cycles in this use", 0, maxCycles, true),
		Condition: f.Choice("condition", "Condition", conditionOptions, true),
		Note:      f.Text("note", "What is worn or damaged", 300, false),
		Location:  f.Text("location", "Place", 40, true),
	}
	if f.OK() {
		repair, err := s.svc.Return(c.Actor(), id, in)
		if err == nil {
			if repair != 0 {
				return c.Redirect(path("/repairs/%d", repair), "ok", "Booked in. This repair was ordered.")
			}
			return c.Redirect(path("/loans/%d", id), "ok", "Booked in.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return s.loanPage(c, id, f)
}

var repairKinds = []web.Option{{Value: domain.KindRepair, Label: "Repair"}, {Value: domain.KindModify, Label: "Modification (new revision)"}}

var repairStates = []web.Option{
	{Value: "open", Label: "Open"},
	{Value: domain.RepairWorking, Label: "In work"},
	{Value: domain.RepairDone, Label: "Done"},
	{Value: domain.RepairCancelled, Label: "Cancelled"},
}

type repairFormPage struct {
	F       *web.Form
	Fixture domain.FixtureView
	Kinds   []web.Option
}

func (s *server) repairForm(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	return c.Render("repair_form", "Order a repair", repairFormPage{web.NewForm(map[string]string{"kind": domain.KindRepair, "blocks": "on"}), v, repairKinds})
}

func (s *server) repairCreate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.Repair{
		FixtureID: id,
		Kind:      f.Choice("kind", "Kind", repairKinds, true),
		Problem:   f.Text("problem", "What has to be done", 500, true),
		Blocks:    f.Bool("blocks"),
	}
	if f.OK() {
		repair, err := s.svc.OpenRepair(c.Actor(), in)
		if err == nil {
			return c.Redirect(path("/repairs/%d", repair), "ok", "Ordered.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	v, err := s.svc.FixtureByID(id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("repair_form", "Order a repair", repairFormPage{f, v, repairKinds})
}

func (s *server) repairList(c *web.Ctx) error {
	rows, err := s.svc.Repairs(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	d := listPage[domain.RepairRow]{States: repairStates, Export: exportLink(c, "/repairs/export.csv")}
	d.F = web.NewForm(map[string]string{"q": c.Query("q"), "state": c.Query("state")})
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("repairs", "Repairs", d)
}

func (s *server) repairExport(c *web.Ctx) error {
	rows, err := s.svc.Repairs(c.Query("q"), c.Query("state"))
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{
			r.Number(), r.Fixture.Number, r.Fixture.Name, r.KindText(), r.Problem, r.Source, r.StatusText(), r.Toolmaker, stamp(r.CreatedAt),
			stamp(r.StartedAt), stamp(r.EndedAt), whole(r.Minutes), money(r.LabourCost), money(r.Material), money(r.Cost()), r.Work,
		})
	}
	return c.CSV("fixture-repairs.csv", []string{
		"repair", "fixture", "name", "kind", "problem", "source", "status", "toolmaker", "ordered_utc", "started_utc", "ended_utc",
		"minutes", "labour_cost", "material", "total_cost", "work",
	}, out)
}

type repairPage struct {
	F      *web.Form
	Repair domain.RepairRow
}

func (s *server) repairPage(c *web.Ctx, id int64, f *web.Form) error {
	v, err := s.svc.RepairByID(id)
	if err != nil {
		return err
	}
	if f.OK() {
		return c.Render("repair", v.Number(), repairPage{f, v})
	}
	return c.RenderInvalid("repair", v.Number(), repairPage{f, v})
}

func (s *server) repairView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	return s.repairPage(c, id, web.NewForm(map[string]string{"toolmaker": c.User.Name}))
}

func (s *server) repairStart(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	who := f.Text("toolmaker", "Toolmaker", 80, true)
	if f.OK() {
		err := s.svc.StartRepair(c.Actor(), id, who)
		if err == nil {
			return c.Redirect(path("/repairs/%d", id), "ok", "Work started.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return s.repairPage(c, id, f)
}

func (s *server) repairFinish(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	in := domain.RepairResult{
		Work:     f.Text("work", "Work done", 1000, true),
		Minutes:  f.Int("minutes", "Working time", 0, 100_000, true),
		Material: f.Float("material", "Material", 0, maxMoney, false),
		Revision: f.Text("revision", "New revision", 20, false),
	}
	if f.OK() {
		err := s.svc.FinishRepair(c.Actor(), id, in)
		if err == nil {
			return c.Redirect(path("/repairs/%d", id), "ok", "Work finished. The fixture needs a passed check before it is used.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return s.repairPage(c, id, f)
}

func (s *server) repairCancel(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	reason := f.Text("reason", "Reason", 300, true)
	if err := formFault(f); err != nil {
		return err
	}
	if err := s.svc.CancelRepair(c.Actor(), id, reason); err != nil {
		return err
	}
	return c.Redirect(path("/repairs/%d", id), "ok", "Cancelled.")
}
