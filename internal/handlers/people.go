package handlers

import (
	"strings"

	"zenvosoft.com/operator-skill-matrix/internal/domain"
	"zenvosoft.com/operator-skill-matrix/internal/platform/web"
)

func (h *handler) operatorList(c *web.Ctx) error {
	list, err := h.svc.Operators(false)
	if err != nil {
		return err
	}
	q := strings.ToLower(c.Query("q"))
	var found []domain.Operator
	for _, o := range list {
		if q == "" || strings.Contains(strings.ToLower(o.Number+" "+o.Name+" "+o.Team), q) {
			found = append(found, o)
		}
	}
	items, pager := web.Paginate(c, found, 50)
	return c.Render("operators", "People", struct {
		Search string
		Rows   []domain.Operator
		Pager  web.Pager
	}{c.Query("q"), items, pager})
}

type operatorForm struct {
	F  *web.Form
	ID int64
}

func operatorTitle(id int64) string {
	if id == 0 {
		return "Add a person"
	}
	return "Edit person"
}

func (h *handler) operatorNew(c *web.Ctx) error {
	return c.Render("operator_form", operatorTitle(0), operatorForm{web.NewForm(nil), 0})
}

func (h *handler) operatorEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	o, err := h.svc.Operator(id)
	if err != nil {
		return err
	}
	return c.Render("operator_form", operatorTitle(id), operatorForm{web.NewForm(map[string]string{"number": o.Number, "name": o.Name, "team": o.Team, "user": o.User, "active": web.Checked(o.Active)}), id})
}

func (h *handler) operatorSave(c *web.Ctx) error {
	id, err := pathOrZero(c)
	if err != nil {
		return err
	}
	f := c.Form()
	o := domain.Operator{Number: f.Text("number", "Number", 20, true), Name: f.Text("name", "Name", 80, true), Team: f.Text("team", "Team", 40, false), User: f.Text("user", "User", 60, false), Active: f.Bool("active")}
	o.ID = id
	if f.OK() {
		saved, err := h.svc.SaveOperator(c.Actor(), o)
		if err == nil {
			return c.Redirect(operatorPath(saved), "ok", "Person saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("operator_form", operatorTitle(id), operatorForm{f, id})
}

func (h *handler) loadOperator(c *web.Ctx) (domain.OperatorView, error) {
	id, err := c.PathID()
	if err != nil {
		return domain.OperatorView{}, err
	}
	return h.svc.OperatorDetail(id)
}

func (h *handler) operatorShow(c *web.Ctx) error {
	v, err := h.loadOperator(c)
	if err != nil {
		return err
	}
	return c.Render("operator", v.Operator.Name, v)
}

func (h *handler) operatorCard(c *web.Ctx) error {
	v, err := h.loadOperator(c)
	if err != nil {
		return err
	}
	return c.Render("card", "Skill card, "+v.Operator.Name, struct {
		domain.OperatorView
		Day string
	}{v, domain.Today()})
}

type certForm struct {
	F                       *web.Form
	Operator                domain.Operator
	Skills, Levels, Methods []web.Option
}

func (h *handler) certForm(c *web.Ctx, f *web.Form) (certForm, error) {
	d := certForm{F: f, Levels: levelOptions()}
	for _, m := range domain.Methods {
		d.Methods = append(d.Methods, web.Option{Value: m, Label: domain.MethodLabel(m)})
	}
	id, err := c.PathID()
	if err != nil {
		return d, err
	}
	if d.Operator, err = h.svc.Operator(id); err != nil {
		return d, err
	}
	d.Skills, err = h.skillOptions()
	return d, err
}

func (h *handler) certifyForm(c *web.Ctx) error {
	d, err := h.certForm(c, web.NewForm(map[string]string{"skill_id": c.Query("skill"), "day": domain.Today(), "level": number(domain.Alone), "assessor": c.Actor(), "method": "observed"}))
	if err != nil {
		return err
	}
	return c.Render("cert_form", "Certify "+d.Operator.Name, d)
}

func (h *handler) certify(c *web.Ctx) error {
	d, err := h.certForm(c, c.Form())
	if err != nil {
		return err
	}
	f := d.F
	cert := domain.Cert{
		OperatorID: d.Operator.ID, SkillID: f.ID("skill_id", "Skill", true), Level: f.Int("level", "Level", domain.Training, domain.MaxLevel, true),
		Day: f.Text("day", "Day", 10, true), Until: f.Text("until", "Last valid day", 10, false), Assessor: f.Text("assessor", "Assessor", 80, true),
		Method: f.Choice("method", "Method", d.Methods, true), Evidence: f.Text("evidence", "Evidence", 300, false),
	}
	if f.OK() {
		saved, err := h.svc.Certify(c.Actor(), cert)
		if err == nil {
			text := "Certified without an end."
			if saved.Until != "" {
				text = "Certified until " + saved.Until + "."
			}
			return c.Redirect(operatorPath(d.Operator.ID), "ok", text)
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("cert_form", "Certify "+d.Operator.Name, d)
}

func (h *handler) endCert(c *web.Ctx, void bool, message string) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	reason := f.Text("reason", "Reason", 300, true)
	if !f.OK() {
		return formFault(f)
	}
	operator, err := h.svc.EndCert(c.Actor(), id, void, reason)
	if err != nil {
		return err
	}
	return c.Redirect(operatorPath(operator), "ok", message)
}

func (h *handler) certRevoke(c *web.Ctx) error {
	return h.endCert(c, false, "Certification revoked from today on.")
}

func (h *handler) certVoid(c *web.Ctx) error {
	return h.endCert(c, true, "The entry no longer counts. The assessment before it applies again.")
}

type exceptionForm struct {
	F        *web.Form
	Operator domain.Operator
	Stations []web.Option
	Longest  int64
}

func (h *handler) exceptionPage(c *web.Ctx, f *web.Form) error {
	d := exceptionForm{F: f}
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if d.Operator, err = h.svc.Operator(id); err != nil {
		return err
	}
	if d.Stations, err = h.stationOptions(); err != nil {
		return err
	}
	set, err := h.svc.Settings()
	if err != nil {
		return err
	}
	d.Longest = set.ExceptionDays
	if !f.OK() {
		return c.RenderInvalid("exception_form", "Allow an exception", d)
	}
	return c.Render("exception_form", "Allow an exception", d)
}

func (h *handler) exceptionForm(c *web.Ctx) error {
	return h.exceptionPage(c, web.NewForm(map[string]string{"from": domain.Today(), "until": domain.Today()}))
}

func (h *handler) exceptionSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	e := domain.Exception{OperatorID: id, StationID: f.ID("station_id", "Station", true), From: f.Text("from", "From", 10, true), Until: f.Text("until", "Last day", 10, true), Reason: f.Text("reason", "Reason", 300, true)}
	if f.OK() {
		_, err := h.svc.AddException(c.Actor(), e)
		if err == nil {
			return c.Redirect(operatorPath(id), "ok", "Exception allowed until "+e.Until+".")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.exceptionPage(c, f)
}

func (h *handler) exceptionEnd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	operator, err := h.svc.EndException(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(operatorPath(operator), "ok", "Exception ended.")
}

func (h *handler) absenceAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	a := domain.Absence{OperatorID: id, From: f.Text("from", "From", 10, true), Until: f.Text("until", "Last day", 10, true)}
	if !f.OK() {
		return formFault(f)
	}
	removed, err := h.svc.AddAbsence(c.Actor(), a)
	if err != nil {
		return err
	}
	text := "Absence saved."
	if removed > 0 {
		text += " " + count(removed, "assignment was", "assignments were") + " removed from the plan. Fill the gap."
	}
	return c.Redirect(operatorPath(id), "ok", text)
}

func (h *handler) absenceDelete(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	operator, err := h.svc.DeleteAbsence(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(operatorPath(operator), "ok", "Absence removed.")
}

func (h *handler) importForm(c *web.Ctx) error {
	return c.Render("import", "Import certifications", web.NewForm(nil))
}

func (h *handler) importSave(c *web.Ctx) error {
	f := c.Form()
	text := f.Text("text", "Table", 200000, true)
	if f.OK() {
		n, err := h.svc.ImportCerts(c.Actor(), text)
		if err == nil {
			return c.Redirect("/matrix", "ok", count(n, "certification", "certifications")+" imported.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("import", "Import certifications", f)
}
