// Command fixture-and-jig-register runs a fixture store: which fixture fits
// which operation, where it is, whether it may be used, how it wears and what
// has to be repaired.
package main

import (
	"log"

	"zenvosoft.com/fixture-and-jig-register/internal/domain"
	"zenvosoft.com/fixture-and-jig-register/internal/handlers"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/auth"
	"zenvosoft.com/fixture-and-jig-register/internal/platform/web"
	"zenvosoft.com/fixture-and-jig-register/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Fixture Register",
		Tagline:   "The right fixture for the job, in its place, checked and fit for use.",
		Accent:    "#3f4f9d",
		Port:      8022,
		RoleNames: map[string]string{auth.Operator: "Setter or store keeper", auth.Supervisor: "Toolroom lead"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Find a fixture", Path: "/find", Role: auth.Viewer},
			{Label: "Register", Path: "/fixtures", Role: auth.Viewer},
			{Label: "In use", Path: "/loans", Role: auth.Viewer},
			{Label: "Due list", Path: "/due", Role: auth.Viewer},
			{Label: "Checks", Path: "/checks", Role: auth.Viewer},
			{Label: "Repairs", Path: "/repairs", Role: auth.Viewer},
			{Label: "Stocktake", Path: "/stocktake", Role: auth.Viewer},
			{Label: "Reports", Path: "/reports", Role: auth.Viewer},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
