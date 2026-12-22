package domain

import (
	"fmt"
	"sort"
	"strings"

	"zenvosoft.com/operator-skill-matrix/internal/platform/audit"
	"zenvosoft.com/operator-skill-matrix/internal/platform/store"
)

// Cell is one person in one skill.
type Cell struct {
	SkillID int64
	Standing
}

// MatrixRow is one person with all skills.
type MatrixRow struct {
	Operator Operator
	Cells    []Cell
	Alone    int // skills at level 3 or 4
}

// SkillCount sums up a column of the matrix.
type SkillCount struct {
	Skill    Skill
	Alone    int // level 3 or 4 today
	Trainers int
	Ending   int // ends within the warning time
	Missing  int // to the target
}

// Matrix is the skill matrix on one day.
type Matrix struct {
	Day        string
	Teams      []string
	Categories []string
	Skills     []SkillCount
	Rows       []MatrixRow
}

func (b *book) count(k Skill) SkillCount {
	c := SkillCount{Skill: k}
	for _, o := range b.operators {
		st := b.standing(o.ID, k.ID)
		if st.Level() >= Alone {
			c.Alone++
		}
		if st.Level() == Trainer {
			c.Trainers++
		}
		if st.State == Soon {
			c.Ending++
		}
	}
	c.Missing = max(0, int(k.Target)-c.Alone)
	return c
}

func distinct(list []string) []string {
	var out []string
	sort.Strings(list)
	for _, x := range list {
		if x != "" && (len(out) == 0 || out[len(out)-1] != x) {
			out = append(out, x)
		}
	}
	return out
}

// MatrixOn builds the matrix for a day. The counts always cover everybody,
// whatever team is shown, because the targets apply to the whole site.
func (s *Service) MatrixOn(day, team, category string) (m Matrix, err error) {
	if !ValidDay(day) {
		day = Today()
	}
	m.Day = day
	err = s.db.View(func(tx *store.Tx) error {
		b := s.book(tx, day)
		var teams, categories []string
		for _, o := range b.operators {
			teams = append(teams, o.Team)
		}
		for _, k := range b.skills {
			categories = append(categories, k.Category)
			if category == "" || k.Category == category {
				m.Skills = append(m.Skills, b.count(k))
			}
		}
		m.Teams, m.Categories = distinct(teams), distinct(categories)
		for _, o := range b.operators {
			if team != "" && o.Team != team {
				continue
			}
			r := MatrixRow{Operator: o}
			for _, k := range m.Skills {
				st := b.standing(o.ID, k.Skill.ID)
				if st.Level() >= Alone {
					r.Alone++
				}
				r.Cells = append(r.Cells, Cell{k.Skill.ID, st})
			}
			m.Rows = append(m.Rows, r)
		}
		return nil
	})
	return m, err
}

// NeedRow is a requirement with its skill.
type NeedRow struct {
	Need  Need
	Skill Skill
}

// Nearly is a person who lacks little for a station.
type Nearly struct {
	Operator Operator
	Fit      Fit
	Steps    int64 // levels to gain, summed over all missing skills
}

// Text explains what is missing.
func (n Nearly) Text() string { return joinReasons(n.Fit) }

// Coverage states of a station.
const (
	Covered = "covered"
	Thin    = "thin"  // enough for one shift, below the target
	Short   = "short" // not enough people for one crew
)

// Coverage tells how well a station is secured.
type Coverage struct {
	Station   Station
	Needs     []NeedRow
	Qualified []Operator
	Ending    int // of them with a skill that ends soon
	Missing   int // to the target
	State     string
	Nearest   []Nearly // best people to train, when the target is missed
}

// Ratio is qualified / crew: how many crews the qualified people make up.
func (c Coverage) Ratio() string {
	return fmt.Sprintf("%.1f", float64(len(c.Qualified))/float64(c.Station.Crew))
}

func (b *book) coverage(st Station) Coverage {
	c := Coverage{Station: st, Qualified: b.qualified(st.ID), State: Covered}
	for _, n := range b.needs[st.ID] {
		c.Needs = append(c.Needs, NeedRow{n, b.skill[n.SkillID]})
	}
	for _, o := range c.Qualified {
		if len(b.fit(o.ID, st.ID).Soon) > 0 {
			c.Ending++
		}
	}
	c.Missing = max(0, int(st.Target)-len(c.Qualified))
	if c.Missing > 0 {
		c.State = Thin
	}
	if len(c.Qualified) < int(st.Crew) {
		c.State = Short
	}
	if c.Missing == 0 {
		return c
	}
	for _, o := range b.operators {
		f := b.fit(o.ID, st.ID)
		if f.Qualified {
			continue
		}
		n := Nearly{Operator: o, Fit: f}
		for _, g := range f.Gaps {
			n.Steps += g.Need - g.Have.Level()
		}
		c.Nearest = append(c.Nearest, n)
	}
	sort.SliceStable(c.Nearest, func(i, j int) bool { return c.Nearest[i].Steps < c.Nearest[j].Steps })
	if len(c.Nearest) > 5 {
		c.Nearest = c.Nearest[:5]
	}
	return c
}

// Renewal is a certification that ends soon or has ended.
type Renewal struct {
	Operator Operator
	Skill    Skill
	Standing Standing
	EndsOn   string   // last valid day
	Why      string   // what ends it
	Stations []string // stations that ask for it at a level the person had
	Planned  bool     // a training is open
}

func (s *Service) renewals(tx *store.Tx, b *book) []Renewal {
	open := map[pair]bool{}
	for _, p := range s.plans.List(tx, func(p Plan) bool { return p.Status == TrainingOpen }) {
		open[pair{p.OperatorID, p.SkillID}] = true
	}
	var out []Renewal
	for _, o := range b.operators {
		for _, k := range b.skills {
			st := b.standing(o.ID, k.ID)
			if st.State != Soon && st.State != Expired && st.State != Lapsed {
				continue
			}
			r := Renewal{Operator: o, Skill: k, Standing: st, EndsOn: st.Cert.Until, Why: "Validity", Planned: open[pair{o.ID, k.ID}]}
			if r.EndsOn == "" || (st.LapseOn != "" && st.LapseOn < r.EndsOn) {
				r.EndsOn, r.Why = st.LapseOn, "No practice"
			}
			for _, x := range b.stations {
				for _, n := range b.needs[x.ID] {
					if n.SkillID == k.ID && st.Cert.Level >= n.Level {
						r.Stations = append(r.Stations, x.Code)
					}
				}
			}
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].EndsOn < out[j].EndsOn })
	return out
}

// Renewals lists what has ended or ends within the warning time.
func (s *Service) Renewals() (out []Renewal, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.renewals(tx, s.book(tx, Today()))
		return nil
	})
	return out, err
}

// PlanInfo is a training with names.
type PlanInfo struct {
	Plan     Plan
	Operator Operator
	Skill    Skill
	Trainer  Operator
}

func (s *Service) planInfos(tx *store.Tx, match func(Plan) bool) []PlanInfo {
	people, skills := map[int64]Operator{}, map[int64]Skill{}
	for _, o := range s.operators.List(tx, nil) {
		people[o.ID] = o
	}
	for _, k := range s.skills.List(tx, nil) {
		skills[k.ID] = k
	}
	var out []PlanInfo
	for _, p := range s.plans.List(tx, match) {
		out = append(out, PlanInfo{p, people[p.OperatorID], skills[p.SkillID], people[p.TrainerID]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Plan.Due < out[j].Plan.Due })
	return out
}

// Trainings lists trainings with one status, by due day; "" lists all.
func (s *Service) Trainings(status string) (out []PlanInfo, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.planInfos(tx, func(p Plan) bool { return status == "" || p.Status == status })
		return nil
	})
	return out, err
}

// Overview is the start page.
type Overview struct {
	Operators int
	Skills    int
	Stations  []Coverage
	Covered   int
	Thin      int
	Short     int
	Single    []SkillCount // needed skills with one person at level 3 or more, or nobody
	Renewals  []Renewal
	Ended     int
	Late      []PlanInfo
	Shifts    []PlanView // today
}

// Overview collects what needs attention today.
func (s *Service) Overview() (v Overview, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		day := Today()
		b := s.book(tx, day)
		v.Operators, v.Skills = len(b.operators), len(b.skills)
		needed := map[int64]bool{}
		for _, st := range b.stations {
			c := b.coverage(st)
			switch c.State {
			case Covered:
				v.Covered++
			case Thin:
				v.Thin++
			default:
				v.Short++
			}
			v.Stations = append(v.Stations, c)
			for _, n := range c.Needs {
				needed[n.Skill.ID] = true
			}
		}
		for _, k := range b.skills {
			if c := b.count(k); needed[k.ID] && c.Alone < 2 {
				v.Single = append(v.Single, c)
			}
		}
		v.Renewals = s.renewals(tx, b)
		for _, r := range v.Renewals {
			if r.Standing.State != Soon {
				v.Ended++
			}
		}
		v.Late = s.planInfos(tx, func(p Plan) bool { return p.Late() })
		for _, shift := range s.rules(tx).Shifts {
			v.Shifts = append(v.Shifts, s.planView(tx, day, shift))
		}
		return nil
	})
	return v, err
}

// StationFit is a station with the judgement for one person.
type StationFit struct {
	Station Station
	Fit     Fit
}

// CertRow is an assessment with its skill.
type CertRow struct {
	Cert  Cert
	Skill Skill
}

// ExceptionRow is an exception with its station.
type ExceptionRow struct {
	Exception Exception
	Station   Station
	Current   bool
	CanEnd    bool
}

// AssignmentRow is an assignment with its station.
type AssignmentRow struct {
	Assignment Assignment
	Station    Station
}

// OperatorView is everything about one person.
type OperatorView struct {
	Operator   Operator
	Skills     []SkillStanding
	Stations   []StationFit
	Able       int // stations the person is qualified for
	Certs      []CertRow
	Exceptions []ExceptionRow
	Absences   []Absence
	Next       []AssignmentRow
	Trainings  []PlanInfo
	History    []audit.Entry
}

// SkillStanding is a skill with the standing of a person.
type SkillStanding struct {
	Skill    Skill
	Standing Standing
}

// OperatorDetail loads the page of a person.
func (s *Service) OperatorDetail(id int64) (v OperatorView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if v.Operator, err = s.operators.Get(tx, id); err != nil {
			return err
		}
		today := Today()
		b := s.book(tx, today)
		for _, k := range b.skills {
			if st := b.standing(id, k.ID); st.State != None {
				v.Skills = append(v.Skills, SkillStanding{k, st})
			}
		}
		for _, st := range b.stations {
			f := b.fit(id, st.ID)
			if f.Qualified {
				v.Able++
			}
			v.Stations = append(v.Stations, StationFit{st, f})
		}
		for _, c := range s.certs.List(tx, func(c Cert) bool { return c.OperatorID == id }) {
			v.Certs = append(v.Certs, CertRow{c, b.skill[c.SkillID]})
		}
		sort.SliceStable(v.Certs, func(i, j int) bool {
			x, y := v.Certs[i].Cert, v.Certs[j].Cert
			if x.Day != y.Day {
				return x.Day > y.Day
			}
			return x.ID > y.ID
		})
		names := map[int64]Station{}
		for _, st := range s.stations.List(tx, nil) {
			names[st.ID] = st
		}
		for _, e := range s.exceptions.List(tx, func(e Exception) bool { return e.OperatorID == id }) {
			v.Exceptions = append(v.Exceptions, ExceptionRow{e, names[e.StationID], e.On(today), e.EndedOn == "" && e.Until >= today})
		}
		v.Absences = s.absences.List(tx, func(a Absence) bool { return a.OperatorID == id && a.Until >= today })
		for _, a := range s.assignments.List(tx, func(a Assignment) bool { return a.OperatorID == id && a.Day >= today }) {
			v.Next = append(v.Next, AssignmentRow{a, names[a.StationID]})
		}
		sort.SliceStable(v.Next, func(i, j int) bool { return v.Next[i].Assignment.Day < v.Next[j].Assignment.Day })
		v.Trainings = s.planInfos(tx, func(p Plan) bool { return p.OperatorID == id && p.Status == TrainingOpen })
		v.History = s.audit.For(tx, "operator", id)
		return nil
	})
	return v, err
}

// Holder is a person with a standing.
type Holder struct {
	Operator Operator
	Standing Standing
}

// SkillView is everything about one skill.
type SkillView struct {
	Count    SkillCount
	Holders  []Holder
	Stations []NeedStation
	History  []audit.Entry
}

// NeedStation is a station that asks for a skill.
type NeedStation struct {
	Station Station
	Level   int64
}

// SkillDetail loads the page of a skill.
func (s *Service) SkillDetail(id int64) (v SkillView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		k, err := s.skills.Get(tx, id)
		if err != nil {
			return err
		}
		b := s.book(tx, Today())
		v.Count = b.count(k)
		for _, o := range b.operators {
			if st := b.standing(o.ID, id); st.State != None {
				v.Holders = append(v.Holders, Holder{o, st})
			}
		}
		sort.SliceStable(v.Holders, func(i, j int) bool { return v.Holders[i].Standing.Level() > v.Holders[j].Standing.Level() })
		for _, st := range b.stations {
			for _, n := range b.needs[st.ID] {
				if n.SkillID == id {
					v.Stations = append(v.Stations, NeedStation{st, n.Level})
				}
			}
		}
		v.History = s.audit.For(tx, "skill", id)
		return nil
	})
	return v, err
}

// StationView is everything about one station.
type StationView struct {
	Coverage Coverage
	People   []Candidate // qualified or covered by an exception
	History  []audit.Entry
}

// StationDetail loads the page of a station.
func (s *Service) StationDetail(id int64) (v StationView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		st, err := s.stations.Get(tx, id)
		if err != nil {
			return err
		}
		b := s.book(tx, Today())
		v.Coverage = b.coverage(st)
		for _, o := range b.operators {
			if f := b.fit(o.ID, id); f.Allowed {
				v.People = append(v.People, Candidate{Operator: o, Fit: f, Last: b.practised(o.ID, id)})
			}
		}
		v.History = s.audit.For(tx, "station", id)
		return nil
	})
	return v, err
}

// StationByCode finds a station for the API.
func (s *Service) StationByCode(code string) (st Station, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		var ok bool
		if st, ok = s.stations.First(tx, func(x Station) bool { return same(x.Code, code) }); !ok {
			return store.ErrNotFound
		}
		return nil
	})
	return st, err
}

// FlexRow is one person in the flexibility report.
type FlexRow struct {
	Operator Operator
	Able     int
	Stations string
}

// MonthPoint is the coverage at the end of a month.
type MonthPoint struct {
	Day     string
	Covered int
	Total   int
}

// Percent is covered / all stations x 100.
func (p MonthPoint) Percent() float64 {
	if p.Total == 0 {
		return 0
	}
	return float64(p.Covered) / float64(p.Total) * 100
}

// Report looks at coverage and flexibility.
type Report struct {
	Months  []MonthPoint
	People  []FlexRow
	Average float64 // stations per person
	Skills  []SkillCount
	Total   int // stations
}

// Report compares the last 12 months with today's people and requirements.
func (s *Service) Report() (r Report, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		today := Today()
		first := today[:8] + "01"
		days := []string{}
		for n := 11; n > 0; n-- {
			days = append(days, addDays(addMonths(first, 1-n), -1)) // last day of the month
		}
		days = append(days, today)
		for _, day := range days {
			b := s.book(tx, day)
			p := MonthPoint{Day: day, Total: len(b.stations)}
			for _, st := range b.stations {
				if len(b.qualified(st.ID)) >= int(st.Target) {
					p.Covered++
				}
			}
			r.Months = append(r.Months, p)
		}
		b := s.book(tx, today)
		r.Total = len(b.stations)
		sum := 0
		for _, o := range b.operators {
			row := FlexRow{Operator: o}
			var codes []string
			for _, st := range b.stations {
				if b.fit(o.ID, st.ID).Qualified {
					codes = append(codes, st.Code)
				}
			}
			row.Able, row.Stations = len(codes), strings.Join(codes, ", ")
			sum += row.Able
			r.People = append(r.People, row)
		}
		sort.SliceStable(r.People, func(i, j int) bool { return r.People[i].Able < r.People[j].Able })
		if len(b.operators) > 0 {
			r.Average = float64(sum) / float64(len(b.operators))
		}
		for _, k := range b.skills {
			r.Skills = append(r.Skills, b.count(k))
		}
		return nil
	})
	return r, err
}
