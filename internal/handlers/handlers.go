// Package handlers connects HTTP routes to the skill service.
package handlers

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"zenvosoft.com/operator-skill-matrix/internal/domain"
	"zenvosoft.com/operator-skill-matrix/internal/platform/auth"
	"zenvosoft.com/operator-skill-matrix/internal/platform/fault"
	"zenvosoft.com/operator-skill-matrix/internal/platform/web"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, h.overview)
	app.Page("GET /matrix", auth.Viewer, h.matrix)
	app.Page("GET /matrix.csv", auth.Viewer, h.matrixCSV)

	app.Page("GET /operators", auth.Viewer, h.operatorList)
	app.Page("GET /operators/new", auth.Supervisor, h.operatorNew)
	app.Page("POST /operators/new", auth.Supervisor, h.operatorSave)
	app.Page("GET /operators/{id}", auth.Viewer, h.operatorShow)
	app.Page("GET /operators/{id}/card", auth.Viewer, h.operatorCard)
	app.Page("GET /operators/{id}/edit", auth.Supervisor, h.operatorEdit)
	app.Page("POST /operators/{id}/edit", auth.Supervisor, h.operatorSave)
	app.Page("GET /operators/{id}/certify", auth.Supervisor, h.certifyForm)
	app.Page("POST /operators/{id}/certify", auth.Supervisor, h.certify)
	app.Page("POST /certs/{id}/revoke", auth.Supervisor, h.certRevoke)
	app.Page("POST /certs/{id}/void", auth.Supervisor, h.certVoid)
	app.Page("GET /operators/{id}/exception", auth.Supervisor, h.exceptionForm)
	app.Page("POST /operators/{id}/exception", auth.Supervisor, h.exceptionSave)
	app.Page("POST /exceptions/{id}/end", auth.Supervisor, h.exceptionEnd)
	app.Page("POST /operators/{id}/absence", auth.Operator, h.absenceAdd)
	app.Page("POST /absences/{id}/delete", auth.Operator, h.absenceDelete)
	app.Page("GET /import", auth.Supervisor, h.importForm)
	app.Page("POST /import", auth.Supervisor, h.importSave)

	app.Page("GET /skills", auth.Viewer, h.skillList)
	app.Page("GET /skills/new", auth.Supervisor, h.skillNew)
	app.Page("POST /skills/new", auth.Supervisor, h.skillSave)
	app.Page("GET /skills/{id}", auth.Viewer, h.skillShow)
	app.Page("GET /skills/{id}/edit", auth.Supervisor, h.skillEdit)
	app.Page("POST /skills/{id}/edit", auth.Supervisor, h.skillSave)

	app.Page("GET /stations", auth.Viewer, h.stationList)
	app.Page("GET /stations/new", auth.Supervisor, h.stationNew)
	app.Page("POST /stations/new", auth.Supervisor, h.stationSave)
	app.Page("GET /stations/{id}", auth.Viewer, h.stationShow)
	app.Page("GET /stations/{id}/edit", auth.Supervisor, h.stationEdit)
	app.Page("POST /stations/{id}/edit", auth.Supervisor, h.stationSave)
	app.Page("POST /stations/{id}/need", auth.Supervisor, h.needSet)
	app.Page("POST /needs/{id}/remove", auth.Supervisor, h.needDrop)

	app.Page("GET /renewals", auth.Viewer, h.renewals)
	app.Page("GET /renewals.csv", auth.Viewer, h.renewalsCSV)
	app.Page("GET /trainings", auth.Viewer, h.trainingList)
	app.Page("GET /trainings/new", auth.Operator, h.trainingNew)
	app.Page("POST /trainings/new", auth.Operator, h.trainingSave)
	app.Page("POST /trainings/{id}/cancel", auth.Operator, h.trainingCancel)

	app.Page("GET /plan", auth.Viewer, h.plan)
	app.Page("GET /plan/print", auth.Viewer, h.planPrint)
	app.Page("POST /plan/assign", auth.Operator, h.assign)
	app.Page("POST /plan/trainee", auth.Operator, h.assignTrainee)
	app.Page("POST /plan/fill", auth.Operator, h.fill)
	app.Page("POST /plan/confirm", auth.Operator, h.confirm)
	app.Page("POST /assignments/{id}/remove", auth.Operator, h.unassign)

	app.Page("GET /reports", auth.Viewer, h.reports)
	app.Page("GET /reports.csv", auth.Viewer, h.reportsCSV)
	app.Page("GET /settings", auth.Supervisor, h.settingsForm)
	app.Page("POST /settings", auth.Supervisor, h.settingsSave)

	h.registerAPI(app)
}

// formFault turns the errors of a small form into one message.
func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

func operatorPath(id int64) string { return fmt.Sprintf("/operators/%d", id) }
func stationPath(id int64) string  { return fmt.Sprintf("/stations/%d", id) }
func skillPath(id int64) string    { return fmt.Sprintf("/skills/%d", id) }

// pathOrZero returns the {id} of an edit route, or zero on an add route.
func pathOrZero(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

func exportLink(c *web.Ctx, path string) string {
	q := c.R.URL.Query()
	q.Del("page")
	if len(q) == 0 {
		return path
	}
	return path + "?" + url.Values(q).Encode()
}

func number(n int64) string { return strconv.FormatInt(n, 10) }

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func levelOptions() []web.Option {
	var out []web.Option
	for n := int64(domain.Training); n <= domain.MaxLevel; n++ {
		out = append(out, web.Option{Value: number(n), Label: domain.LevelLabel(n)})
	}
	return out
}

func (h *handler) operatorOptions() ([]web.Option, error) {
	list, err := h.svc.Operators(true)
	out := make([]web.Option, 0, len(list))
	for _, o := range list {
		out = append(out, web.Option{Value: web.IDString(o.ID), Label: o.Label()})
	}
	return out, err
}

func (h *handler) skillOptions() ([]web.Option, error) {
	list, err := h.svc.Skills(true)
	out := make([]web.Option, 0, len(list))
	for _, k := range list {
		out = append(out, web.Option{Value: web.IDString(k.ID), Label: k.Label()})
	}
	return out, err
}

func (h *handler) stationOptions() ([]web.Option, error) {
	list, err := h.svc.Stations(true)
	out := make([]web.Option, 0, len(list))
	for _, st := range list {
		out = append(out, web.Option{Value: web.IDString(st.ID), Label: st.Label()})
	}
	return out, err
}

func (h *handler) overview(c *web.Ctx) error {
	v, err := h.svc.Overview()
	if err != nil {
		return err
	}
	return c.Render("overview", "Overview", v)
}

func (h *handler) matrix(c *web.Ctx) error {
	team, category := c.Query("team"), c.Query("category")
	m, err := h.svc.MatrixOn(c.Query("day"), team, category)
	if err != nil {
		return err
	}
	return c.Render("matrix", "Skill matrix", struct {
		M              domain.Matrix
		Team, Category string
		Today          bool
		Export         string
	}{m, team, category, m.Day == domain.Today(), exportLink(c, "/matrix.csv")})
}

func (h *handler) matrixCSV(c *web.Ctx) error {
	m, err := h.svc.MatrixOn(c.Query("day"), c.Query("team"), c.Query("category"))
	if err != nil {
		return err
	}
	head := []string{"Number", "Name", "Team"}
	for _, k := range m.Skills {
		head = append(head, k.Skill.Code)
	}
	rows := make([][]string, 0, len(m.Rows))
	for _, r := range m.Rows {
		row := []string{r.Operator.Number, r.Operator.Name, r.Operator.Team}
		for _, x := range r.Cells {
			row = append(row, number(x.Level()))
		}
		rows = append(rows, row)
	}
	return c.CSV("skill-matrix-"+m.Day+".csv", head, rows)
}

func (h *handler) skillList(c *web.Ctx) error {
	list, err := h.svc.Skills(false)
	if err != nil {
		return err
	}
	return c.Render("skills", "Skills", list)
}

type skillForm struct {
	F  *web.Form
	ID int64
}

func skillTitle(id int64) string {
	if id == 0 {
		return "Add a skill"
	}
	return "Edit skill"
}

func (h *handler) skillNew(c *web.Ctx) error {
	return c.Render("skill_form", skillTitle(0), skillForm{web.NewForm(map[string]string{"months": "24", "lapse": "0", "target": "2"}), 0})
}

func (h *handler) skillEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	k, err := h.svc.Skill(id)
	if err != nil {
		return err
	}
	return c.Render("skill_form", skillTitle(id), skillForm{web.NewForm(map[string]string{"code": k.Code, "name": k.Name, "category": k.Category, "months": number(k.Months),
		"lapse": number(k.Lapse), "target": number(k.Target), "strict": web.Checked(k.Strict), "notes": k.Notes, "active": web.Checked(k.Active)}), id})
}

func (h *handler) skillSave(c *web.Ctx) error {
	id, err := pathOrZero(c)
	if err != nil {
		return err
	}
	f := c.Form()
	k := domain.Skill{
		Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 80, true), Category: f.Text("category", "Category", 40, false),
		Months: f.Int("months", "Months", 0, 240, true), Lapse: f.Int("lapse", "Days", 0, 3650, true), Target: f.Int("target", "Target", 0, 10000, true),
		Strict: f.Bool("strict"), Notes: f.Text("notes", "Notes", 2000, false), Active: f.Bool("active"),
	}
	k.ID = id
	if f.OK() {
		saved, err := h.svc.SaveSkill(c.Actor(), k)
		if err == nil {
			return c.Redirect(skillPath(saved), "ok", "Skill saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("skill_form", skillTitle(id), skillForm{f, id})
}

func (h *handler) skillShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.SkillDetail(id)
	if err != nil {
		return err
	}
	return c.Render("skill", v.Count.Skill.Label(), v)
}

func (h *handler) stationList(c *web.Ctx) error {
	list, err := h.svc.Stations(false)
	if err != nil {
		return err
	}
	return c.Render("stations", "Stations", list)
}

type stationForm struct {
	F  *web.Form
	ID int64
}

func stationTitle(id int64) string {
	if id == 0 {
		return "Add a station"
	}
	return "Edit station"
}

func (h *handler) stationNew(c *web.Ctx) error {
	return c.Render("station_form", stationTitle(0), stationForm{web.NewForm(map[string]string{"crew": "1", "target": "3", "priority": "5"}), 0})
}

func (h *handler) stationEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	st, err := h.svc.Station(id)
	if err != nil {
		return err
	}
	return c.Render("station_form", stationTitle(id), stationForm{web.NewForm(map[string]string{"code": st.Code, "name": st.Name, "line": st.Line, "crew": number(st.Crew),
		"target": number(st.Target), "priority": number(st.Priority), "active": web.Checked(st.Active)}), id})
}

func (h *handler) stationSave(c *web.Ctx) error {
	id, err := pathOrZero(c)
	if err != nil {
		return err
	}
	f := c.Form()
	st := domain.Station{
		Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 80, true), Line: f.Text("line", "Line", 40, false),
		Crew: f.Int("crew", "Crew", 1, 50, true), Target: f.Int("target", "Target", 1, 1000, true), Priority: f.Int("priority", "Priority", 1, 9, true), Active: f.Bool("active"),
	}
	st.ID = id
	if f.OK() {
		saved, err := h.svc.SaveStation(c.Actor(), st)
		if err == nil {
			return c.Redirect(stationPath(saved), "ok", "Station saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("station_form", stationTitle(id), stationForm{f, id})
}

func (h *handler) stationShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.StationDetail(id)
	if err != nil {
		return err
	}
	skills, err := h.skillOptions()
	if err != nil {
		return err
	}
	return c.Render("station", v.Coverage.Station.Label(), struct {
		domain.StationView
		F      *web.Form
		Skills []web.Option
		Levels []web.Option
	}{v, web.NewForm(map[string]string{"level": number(domain.Alone)}), skills, levelOptions()})
}

func (h *handler) needSet(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	skill, level := f.ID("skill_id", "Skill", true), f.Int("level", "Level", domain.Training, domain.MaxLevel, true)
	if !f.OK() {
		return formFault(f)
	}
	lost, err := h.svc.SetNeed(c.Actor(), id, skill, level)
	if err != nil {
		return err
	}
	text := "Requirement saved."
	if lost > 0 {
		text += " " + count(lost, "person is", "people are") + " no longer qualified for this station."
	}
	return c.Redirect(stationPath(id), "ok", text)
}

func (h *handler) needDrop(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	station, err := h.svc.DropNeed(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(stationPath(station), "ok", "Requirement removed.")
}

func (h *handler) renewals(c *web.Ctx) error {
	list, err := h.svc.Renewals()
	if err != nil {
		return err
	}
	set, err := h.svc.Settings()
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 50)
	return c.Render("renewals", "Renewals", struct {
		Rows  []domain.Renewal
		Warn  int64
		Pager web.Pager
	}{items, set.WarnDays, pager})
}

func (h *handler) renewalsCSV(c *web.Ctx) error {
	list, err := h.svc.Renewals()
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, r := range list {
		rows = append(rows, []string{r.EndsOn, r.Operator.Number, r.Operator.Name, r.Operator.Team, r.Skill.Code, r.Skill.Name, number(r.Standing.Cert.Level), r.Standing.State, r.Why, strings.Join(r.Stations, " ")})
	}
	return c.CSV("renewals.csv", []string{"Last valid day", "Number", "Name", "Team", "Skill", "Skill name", "Level", "State", "Ends by", "Stations"}, rows)
}

var trainingStates = []web.Option{{Value: domain.TrainingOpen, Label: "Open"}, {Value: domain.TrainingDone, Label: "Done"}, {Value: domain.TrainingCancelled, Label: "Cancelled"}}

func (h *handler) trainingList(c *web.Ctx) error {
	status := c.Query("status")
	if status == "" {
		status = domain.TrainingOpen
	}
	list, err := h.svc.Trainings(status)
	if err != nil {
		return err
	}
	items, pager := web.Paginate(c, list, 50)
	return c.Render("trainings", "Training", struct {
		Status string
		States []web.Option
		Rows   []domain.PlanInfo
		Pager  web.Pager
	}{status, trainingStates, items, pager})
}

type trainingForm struct {
	F                      *web.Form
	People, Skills, Levels []web.Option
}

func (h *handler) trainingPage(c *web.Ctx, f *web.Form) error {
	d := trainingForm{F: f, Levels: levelOptions()}
	var err error
	if d.People, err = h.operatorOptions(); err != nil {
		return err
	}
	if d.Skills, err = h.skillOptions(); err != nil {
		return err
	}
	if !f.OK() {
		return c.RenderInvalid("training_form", "Plan a training", d)
	}
	return c.Render("training_form", "Plan a training", d)
}

func (h *handler) trainingNew(c *web.Ctx) error {
	return h.trainingPage(c, web.NewForm(map[string]string{"operator_id": c.Query("operator"), "skill_id": c.Query("skill"), "level": number(domain.Alone)}))
}

func (h *handler) trainingSave(c *web.Ctx) error {
	f := c.Form()
	p := domain.Plan{
		OperatorID: f.ID("operator_id", "Person", true), SkillID: f.ID("skill_id", "Skill", true), Level: f.Int("level", "Level", domain.Training, domain.MaxLevel, true),
		TrainerID: f.ID("trainer_id", "Trainer", false), Due: f.Text("due", "Finished by", 10, true), Note: f.Text("note", "Note", 500, false),
	}
	if f.OK() {
		err := h.svc.PlanTraining(c.Actor(), p)
		if err == nil {
			return c.Redirect("/trainings", "ok", "Training planned. It is finished when the person is certified at this level.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.trainingPage(c, f)
}

func (h *handler) trainingCancel(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	if err := h.svc.CancelTraining(c.Actor(), id); err != nil {
		return err
	}
	return c.Redirect("/trainings", "ok", "Training cancelled.")
}

func (h *handler) reports(c *web.Ctx) error {
	r, err := h.svc.Report()
	if err != nil {
		return err
	}
	var months []web.Point
	for _, m := range r.Months {
		months = append(months, web.Point{Label: m.Day, Value: m.Percent(), Text: fmt.Sprintf("%.0f%% (%d of %d)", m.Percent(), m.Covered, m.Total)})
	}
	return c.Render("reports", "Reports", struct {
		R       domain.Report
		Months  []web.Point
		Average string
	}{r, months, fmt.Sprintf("%.1f", r.Average)})
}

func (h *handler) reportsCSV(c *web.Ctx) error {
	r, err := h.svc.Report()
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(r.People))
	for _, p := range r.People {
		rows = append(rows, []string{p.Operator.Number, p.Operator.Name, p.Operator.Team, strconv.Itoa(p.Able), p.Stations})
	}
	return c.CSV("flexibility.csv", []string{"Number", "Name", "Team", "Stations", "Codes"}, rows)
}

func (h *handler) settingsForm(c *web.Ctx) error {
	v, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("settings", "Rules", web.NewForm(map[string]string{"shifts": strings.Join(v.Shifts, ", "), "warn_days": number(v.WarnDays), "exception_days": number(v.ExceptionDays)}))
}

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	v := domain.Settings{Shifts: strings.Split(f.Text("shifts", "Shifts", 300, true), ","), WarnDays: f.Int("warn_days", "Days", 0, 730, true), ExceptionDays: f.Int("exception_days", "Days", 1, 365, true)}
	if f.OK() {
		err := h.svc.SaveSettings(c.Actor(), v)
		if err == nil {
			return c.Redirect("/settings", "ok", "Rules saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("settings", "Rules", f)
}
