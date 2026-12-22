// Command operator-skill-matrix records who is certified for what and matches
// operators to stations.
package main

import (
	"log"

	"zenvosoft.com/operator-skill-matrix/internal/domain"
	"zenvosoft.com/operator-skill-matrix/internal/handlers"
	"zenvosoft.com/operator-skill-matrix/internal/platform/auth"
	"zenvosoft.com/operator-skill-matrix/internal/platform/web"
	"zenvosoft.com/operator-skill-matrix/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Operator Skill Matrix",
		Tagline: "Match certified operators to stations",
		Accent:  "#0f766e",
		Port:    8018,
		RoleNames: map[string]string{
			auth.Viewer:     "Viewer",
			auth.Operator:   "Planner",
			auth.Supervisor: "Assessor",
		},
		Nav: []web.NavItem{
			{Label: "Overview", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Matrix", Path: "/matrix", Role: auth.Viewer},
			{Label: "Shift plan", Path: "/plan", Role: auth.Viewer},
			{Label: "People", Path: "/operators", Role: auth.Viewer},
			{Label: "Stations", Path: "/stations", Role: auth.Viewer},
			{Label: "Skills", Path: "/skills", Role: auth.Viewer},
			{Label: "Renewals", Path: "/renewals", Role: auth.Viewer},
			{Label: "Training", Path: "/trainings", Role: auth.Viewer},
			{Label: "Reports", Path: "/reports", Role: auth.Viewer},
			{Label: "Import", Path: "/import", Role: auth.Supervisor},
			{Label: "Rules", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
