package handlers

import (
	"unicode/utf8"

	"zenvosoft.com/fixture-and-jig-register/internal/domain"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/fault"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/web"
)

type apiFixtureRow struct {
	Number      string   `json:"number"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Owner       string   `json:"owner,omitempty"`
	Status      string   `json:"status"`
	Usable      bool     `json:"usable"`
	Reasons     []string `json:"reasons"` // why it must not be handed out
	Place       string   `json:"place"`
	Machine     string   `json:"machine,omitempty"` // while it is in use
	Revision    string   `json:"revision"`
	WeightKg    float64  `json:"weight_kg"`
	Cycles      int64    `json:"cycles"`
	CheckState  string   `json:"check_state"`
	CheckDue    string   `json:"check_due,omitempty"`
	CheckCycles int64    `json:"check_due_cycles,omitempty"`
	CyclesLeft  int64    `json:"cycles_left"`
}

func apiRow(r domain.Row) apiFixtureRow {
	out := apiFixtureRow{
		Number: r.Number, Name: r.Name, Kind: r.Kind, Owner: r.Owner, Status: r.Status, Usable: r.Usable(), Reasons: r.Blocks,
		Place: r.Location, Machine: r.Loan.Machine, Revision: r.Revision, WeightKg: r.WeightKg, Cycles: r.Cycles, CheckState: r.DueText,
		CheckDue: web.FormatDate(r.DueDate()), CheckCycles: r.DueCycles(), CyclesLeft: r.CyclesLeft(),
	}
	if out.Reasons == nil {
		out.Reasons = []string{}
	}
	return out
}

// apiFixtures lists the register. Filters: q, status and due (overdue, soon).
func (s *server) apiFixtures(c *web.Ctx) error {
	rows, err := s.svc.Fixtures(c.Query("q"), c.Query("status"), c.Query("due"))
	if err != nil {
		return err
	}
	out := make([]apiFixtureRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, apiRow(r))
	}
	return c.JSON(200, map[string]any{"fixtures": out})
}

func (s *server) apiFixture(c *web.Ctx) error {
	r, err := s.svc.ByNumber(c.R.PathValue("number"))
	if err != nil {
		return err
	}
	return c.JSON(200, apiRow(r))
}

// apiFind answers which fixtures are made for a part, revision and operation.
func (s *server) apiFind(c *web.Ctx) error {
	if c.Query("part") == "" {
		return fault.Invalid("part", "Send part, and rev and op if you know them.")
	}
	rows, err := s.svc.Find(c.Query("part"), c.Query("rev"), c.Query("op"))
	if err != nil {
		return err
	}
	out := make([]apiFixtureRow, 0, len(rows))
	for _, m := range rows {
		out = append(out, apiRow(m.Row))
	}
	return c.JSON(200, map[string]any{"fixtures": out})
}

// apiCycles counts cycles from a machine. It answers 201 for a new report and
// 200 when the ref was counted before.
func (s *server) apiCycles(c *web.Ctx) error {
	var in struct {
		Fixture string `json:"fixture"`
		Cycles  int64  `json:"cycles"`
		Ref     string `json:"ref"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if in.Cycles < 1 || in.Cycles > maxCycles {
		return fault.Invalid("cycles", "Send between 1 and %d cycles.", maxCycles)
	}
	if utf8.RuneCountInString(in.Ref) > 100 {
		return fault.Invalid("ref", "The ref can have at most 100 characters.")
	}
	if in.Ref != "" { // a repeated message must succeed even after the return
		if r, ok, err := s.svc.Reported(in.Ref); err != nil {
			return err
		} else if ok {
			return c.JSON(200, apiRow(r))
		}
	}
	l, err := s.svc.OpenLoan(in.Fixture)
	if err != nil {
		return err
	}
	r, repeated, err := s.svc.AddCycles(c.Actor(), l.ID, in.Cycles, in.Ref)
	if err != nil {
		return err
	}
	if repeated {
		return c.JSON(200, apiRow(r))
	}
	return c.JSON(201, apiRow(r))
}

// apiFixtureCreate adds a fixture, for example when moving over from a
// spreadsheet. It starts on hold until its first check.
func (s *server) apiFixtureCreate(c *web.Ctx) error {
	var in struct {
		Number      string  `json:"number"`
		Name        string  `json:"name"`
		Kind        string  `json:"kind"`
		Owner       string  `json:"owner"`
		AssetTag    string  `json:"asset_tag"`
		Place       string  `json:"place"`
		WeightKg    float64 `json:"weight_kg"`
		Drawing     string  `json:"drawing"`
		Revision    string  `json:"revision"`
		Cost        float64 `json:"cost"`
		LifeCycles  int64   `json:"life_cycles"`
		EveryMonths int64   `json:"every_months"`
		EveryCycles int64   `json:"every_cycles"`
		Cycles      int64   `json:"cycles"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	// The same rules as on the page apply.
	f := web.NewForm(map[string]string{
		"number": in.Number, "name": in.Name, "kind": in.Kind, "owner": in.Owner, "asset_tag": in.AssetTag, "location": in.Place,
		"weight_kg": web.FormatFloat(in.WeightKg), "drawing": in.Drawing, "cost": web.FormatFloat(in.Cost), "life_cycles": whole(in.LifeCycles),
		"every_months": whole(in.EveryMonths), "every_cycles": whole(in.EveryCycles), "revision": in.Revision, "cycles": whole(in.Cycles),
	})
	v := readFixture(f)
	v.Revision = f.Text("revision", "Fixture revision", 20, false)
	v.Cycles = f.Int("cycles", "Cycles so far", 0, maxCycles, false)
	if err := formFault(f); err != nil {
		return err
	}
	if _, err := s.svc.SaveFixture(c.Actor(), 0, v); err != nil {
		return err
	}
	r, err := s.svc.ByNumber(v.Number)
	if err != nil {
		return err
	}
	return c.JSON(201, apiRow(r))
}
