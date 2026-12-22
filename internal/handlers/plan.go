package handlers

import (
	"fmt"
	"net/http"
	"net/url"

	"zenvosoft.com/operator-skill-matrix/internal/domain"
	"zenvosoft.com/operator-skill-matrix/internal/platform/auth"
	"zenvosoft.com/operator-skill-matrix/internal/platform/fault"
	"zenvosoft.com/operator-skill-matrix/internal/platform/web"
)

func planPath(day, shift string) string {
	return "/plan?" + url.Values{"day": {day}, "shift": {shift}}.Encode()
}

func (h *handler) planPage(c *web.Ctx, name string) error {
	v, err := h.svc.PlanFor(c.Query("day"), c.Query("shift"))
	if err != nil {
		return err
	}
	return c.Render(name, "Shift plan", v)
}

func (h *handler) plan(c *web.Ctx) error      { return h.planPage(c, "plan") }
func (h *handler) planPrint(c *web.Ctx) error { return h.planPage(c, "plan_print") }

func (h *handler) addAssignment(c *web.Ctx, trainee bool) error {
	f := c.Form()
	a := domain.Assignment{Day: f.Text("day", "Day", 10, true), Shift: f.Text("shift", "Shift", 60, true), StationID: f.ID("station_id", "Station", true), OperatorID: f.ID("operator_id", "Person", true), Trainee: trainee}
	if !f.OK() {
		return formFault(f)
	}
	if err := h.svc.Assign(c.Actor(), a); err != nil {
		return err
	}
	return c.Redirect(planPath(a.Day, a.Shift), "ok", "Planned.")
}

func (h *handler) assign(c *web.Ctx) error        { return h.addAssignment(c, false) }
func (h *handler) assignTrainee(c *web.Ctx) error { return h.addAssignment(c, true) }

func (h *handler) unassign(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	a, err := h.svc.Unassign(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(planPath(a.Day, a.Shift), "ok", "Taken off the plan.")
}

func (h *handler) fill(c *web.Ctx) error {
	f := c.Form()
	day, shift := f.Get("day"), f.Get("shift")
	filled, open, err := h.svc.Fill(c.Actor(), day, shift)
	if err != nil {
		return err
	}
	text := count(filled, "position", "positions") + " filled."
	if open > 0 {
		text += fmt.Sprintf(" %d stay open, because too few of the free people are qualified. People who were already planned were not moved.", open)
	}
	return c.Redirect(planPath(day, shift), "ok", text)
}

func (h *handler) confirm(c *web.Ctx) error {
	f := c.Form()
	day, shift := f.Get("day"), f.Get("shift")
	n, err := h.svc.Confirm(c.Actor(), day, shift)
	if err != nil {
		return err
	}
	return c.Redirect(planPath(day, shift), "ok", "Confirmed. It counts as practice for "+count(n, "person", "people")+".")
}

func (h *handler) registerAPI(app *web.App) {
	app.API("GET /api/v1/clearance", auth.Viewer, h.apiClearance)
	app.API("GET /api/v1/stations/{code}/operators", auth.Viewer, h.apiStation)
	app.API("GET /api/v1/plan", auth.Viewer, h.apiPlan)
	app.API("POST /api/v1/practice", auth.Operator, h.apiPractice)
	app.API("POST /api/v1/operators", auth.Supervisor, h.apiOperator)
}

func (h *handler) apiClearance(c *web.Ctx) error {
	if c.Query("operator") == "" || c.Query("station") == "" {
		return fault.Invalid("", "Give operator (number) and station (code).")
	}
	v, err := h.svc.Clear(c.Query("operator"), c.Query("station"))
	if err != nil {
		return err
	}
	missing := make([]string, 0, len(v.Fit.Gaps))
	for _, g := range v.Fit.Gaps {
		missing = append(missing, g.Skill.Code)
	}
	return c.JSON(http.StatusOK, map[string]any{"operator": v.Operator.Number, "station": v.Station.Code, "allowed": v.Allowed, "exception": v.Allowed && !v.Fit.Qualified, "reason": v.Reason, "missing": missing})
}

type apiPerson struct {
	Number        string `json:"number"`
	Name          string `json:"name"`
	Exception     bool   `json:"exception"`
	LastPractised string `json:"last_practised"`
}

func (h *handler) apiStation(c *web.Ctx) error {
	st, err := h.svc.StationByCode(c.R.PathValue("code"))
	if err != nil {
		return err
	}
	v, err := h.svc.StationDetail(st.ID)
	if err != nil {
		return err
	}
	people := make([]apiPerson, 0, len(v.People))
	for _, p := range v.People {
		people = append(people, apiPerson{p.Operator.Number, p.Operator.Name, !p.Fit.Qualified, p.Last})
	}
	return c.JSON(http.StatusOK, map[string]any{"station": st.Code, "crew": st.Crew, "target": st.Target, "qualified": len(v.Coverage.Qualified), "state": v.Coverage.State, "operators": people})
}

type apiPlace struct {
	Station  string `json:"station"`
	Operator string `json:"operator"`
	Name     string `json:"name"`
	Trainee  bool   `json:"trainee"`
	Problem  string `json:"problem"`
}

func (h *handler) apiPlan(c *web.Ctx) error {
	if d := c.Query("day"); d != "" && !domain.ValidDay(d) {
		return fault.Invalid("day", "The day must look like 2026-05-31.")
	}
	v, err := h.svc.PlanFor(c.Query("day"), c.Query("shift"))
	if err != nil {
		return err
	}
	places := []apiPlace{}
	for _, r := range v.Rows {
		for _, p := range r.Placed {
			places = append(places, apiPlace{r.Station.Code, p.Operator.Number, p.Operator.Name, p.Assignment.Trainee, p.Problem})
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"day": v.Day, "shift": v.Shift, "positions": v.Seats, "open": v.Open, "confirmed": v.Confirmed, "assignments": places})
}

func (h *handler) apiPractice(c *web.Ctx) error {
	var in struct {
		Operator string `json:"operator"`
		Station  string `json:"station"`
		Day      string `json:"day"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	recorded, err := h.svc.RecordPractice(c.Actor(), in.Operator, in.Station, in.Day)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]any{"recorded": recorded})
}

func (h *handler) apiOperator(c *web.Ctx) error {
	in := struct {
		Number string `json:"number"`
		Name   string `json:"name"`
		Team   string `json:"team"`
		Active *bool  `json:"active"`
	}{}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len([]rune(in.Number)) > 20 || len([]rune(in.Name)) > 80 || len([]rune(in.Team)) > 40 {
		return fault.Invalid("", "The number is limited to 20 characters, the name to 80 and the team to 40.")
	}
	created, err := h.svc.UpsertOperator(c.Actor(), domain.Operator{Number: in.Number, Name: in.Name, Team: in.Team, Active: in.Active == nil || *in.Active})
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return c.JSON(status, map[string]any{"number": in.Number, "created": created})
}
