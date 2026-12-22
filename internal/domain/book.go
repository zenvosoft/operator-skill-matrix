package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/operator-skill-matrix/internal/platform/store"
)

// States of a skill of a person on a day.
const (
	None    = "none"
	Valid   = "valid"
	Soon    = "soon"    // valid, but ends within the warning time
	Expired = "expired" // the certification has run out
	Lapsed  = "lapsed"  // not practised for too long
	Revoked = "revoked"
)

// Standing is what a certification is worth on a day.
type Standing struct {
	State   string
	Cert    Cert
	LastUse string // last assessment or practice
	LapseOn string // last day before it lapses without practice, "" = never
}

// Level is the level that counts: the certified one while it is valid, else 0.
func (s Standing) Level() int64 {
	if s.State == Valid || s.State == Soon {
		return s.Cert.Level
	}
	return 0
}

// Text explains the standing.
func (s Standing) Text() string {
	switch s.State {
	case Valid, Soon:
		t := "level " + LevelLabel(s.Cert.Level)
		if s.Cert.Until != "" {
			t += ", until " + s.Cert.Until
		}
		return t
	case Expired:
		return "expired on " + s.Cert.Until
	case Lapsed:
		return "lapsed, last practised on " + s.LastUse
	case Revoked:
		return "revoked on " + s.Cert.RevokedOn
	}
	return "not certified"
}

type pair struct{ a, b int64 }

// book holds everything needed to judge people on one day. It is built once
// per request, so that a whole matrix needs one pass over the data.
type book struct {
	day        string
	warn       int
	operators  []Operator // active, by name
	skills     []Skill    // active, by category and code
	stations   []Station  // active, by priority, line and code
	skill      map[int64]Skill
	needs      map[int64][]Need // by station
	certs      map[pair]Cert    // operator, skill -> newest assessment up to the day
	used       map[pair]string  // operator, skill -> last practice up to the day
	exceptions map[pair]Exception
	absent     map[int64]Absence
}

func (s *Service) book(tx *store.Tx, day string) *book {
	b := &book{day: day, warn: int(s.rules(tx).WarnDays), skill: map[int64]Skill{}, needs: map[int64][]Need{}, certs: map[pair]Cert{}, used: map[pair]string{},
		exceptions: map[pair]Exception{}, absent: map[int64]Absence{}}
	b.operators = s.operators.List(tx, func(o Operator) bool { return o.Active })
	sort.SliceStable(b.operators, func(i, j int) bool { return b.operators[i].Name < b.operators[j].Name })
	for _, k := range s.skills.List(tx, nil) {
		b.skill[k.ID] = k
		if k.Active {
			b.skills = append(b.skills, k)
		}
	}
	sortSkills(b.skills)
	b.stations = s.stations.List(tx, func(x Station) bool { return x.Active })
	sortStations(b.stations)
	for _, n := range s.needs.List(tx, nil) {
		if b.skill[n.SkillID].Active {
			b.needs[n.StationID] = append(b.needs[n.StationID], n)
		}
	}
	for _, list := range b.needs {
		sort.SliceStable(list, func(i, j int) bool { return b.skill[list[i].SkillID].Code < b.skill[list[j].SkillID].Code })
	}
	// The list is in ID order, so of two assessments on one day the one that
	// was entered later wins.
	for _, c := range s.certs.List(tx, func(c Cert) bool { return !c.Void && c.Day <= day }) {
		key := pair{c.OperatorID, c.SkillID}
		if old, ok := b.certs[key]; !ok || c.Day >= old.Day {
			b.certs[key] = c
		}
	}
	for _, p := range s.practice.List(tx, func(p Practice) bool { return p.Day <= day }) {
		for _, n := range b.needs[p.StationID] {
			if key := (pair{p.OperatorID, n.SkillID}); p.Day > b.used[key] {
				b.used[key] = p.Day
			}
		}
	}
	for _, e := range s.exceptions.List(tx, func(e Exception) bool { return e.On(day) }) {
		b.exceptions[pair{e.OperatorID, e.StationID}] = e
	}
	for _, a := range s.absences.List(tx, func(a Absence) bool { return a.From <= day && day <= a.Until }) {
		b.absent[a.OperatorID] = a
	}
	return b
}

func sortSkills(list []Skill) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Category != list[j].Category {
			return list[i].Category < list[j].Category
		}
		return list[i].Code < list[j].Code
	})
}

func sortStations(list []Station) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Code < b.Code
	})
}

// standing judges one skill of one person.
func (b *book) standing(operator, skill int64) Standing {
	c, ok := b.certs[pair{operator, skill}]
	if !ok {
		return Standing{State: None}
	}
	st := Standing{State: Valid, Cert: c, LastUse: max(c.Day, b.used[pair{operator, skill}])}
	k := b.skill[skill]
	if k.Lapse > 0 {
		st.LapseOn = addDays(st.LastUse, int(k.Lapse))
	}
	switch {
	case c.RevokedOn != "" && c.RevokedOn <= b.day:
		st.State = Revoked
	case c.Until != "" && c.Until < b.day:
		st.State = Expired
	case st.LapseOn != "" && st.LapseOn < b.day:
		st.State = Lapsed
	case c.Until != "" && daysBetween(b.day, c.Until) <= b.warn, st.LapseOn != "" && daysBetween(b.day, st.LapseOn) <= min(b.warn, int(k.Lapse)/4):
		st.State = Soon
	}
	return st
}

// Gap is a skill that a person lacks for a station.
type Gap struct {
	Skill Skill
	Need  int64
	Have  Standing
}

// Text explains the gap.
func (g Gap) Text() string {
	return fmt.Sprintf("%s: level %d needed, %s", g.Skill.Code, g.Need, g.Have.Text())
}

// Fit tells whether a person may work at a station on a day.
type Fit struct {
	Qualified bool // every required skill at the required level
	Allowed   bool // qualified, or covered by an exception
	Gaps      []Gap
	Exception Exception
	Soon      []string // skills that end soon
}

// Reasons lists what is missing.
func (f Fit) Reasons() []string {
	out := make([]string, 0, len(f.Gaps))
	for _, g := range f.Gaps {
		out = append(out, g.Text())
	}
	return out
}

func (b *book) fit(operator, station int64) Fit {
	f := Fit{Qualified: true}
	strict := false
	for _, n := range b.needs[station] {
		k, st := b.skill[n.SkillID], b.standing(operator, n.SkillID)
		if st.Level() < n.Level {
			f.Qualified = false
			strict = strict || k.Strict
			f.Gaps = append(f.Gaps, Gap{k, n.Level, st})
		} else if st.State == Soon {
			f.Soon = append(f.Soon, k.Code)
		}
	}
	f.Allowed = f.Qualified
	if e, ok := b.exceptions[pair{operator, station}]; ok && !f.Qualified {
		f.Exception = e
		f.Allowed = !strict
	}
	return f
}

// canTrain reports whether a person can train somebody at a station: allowed
// to work there without an exception, and trainer level in each skill that the
// trainee lacks.
func (b *book) canTrain(trainer, station int64, gaps []Gap) bool {
	if !b.fit(trainer, station).Qualified {
		return false
	}
	for _, g := range gaps {
		if b.standing(trainer, g.Skill.ID).Level() < Trainer {
			return false
		}
	}
	return true
}

// qualified lists the people who meet every need of a station.
func (b *book) qualified(station int64) []Operator {
	var out []Operator
	for _, o := range b.operators {
		if b.fit(o.ID, station).Qualified {
			out = append(out, o)
		}
	}
	return out
}

// practised gives the last day a person used the skills of a station: the
// oldest last use among the required skills.
func (b *book) practised(operator, station int64) string {
	oldest := ""
	for _, n := range b.needs[station] {
		if u := b.standing(operator, n.SkillID).LastUse; oldest == "" || u < oldest {
			oldest = u
		}
	}
	return oldest
}

// match fills open positions with people. seats lists a station ID per open
// position, most important first; free lists the people who can still be used.
//
// It is Kuhn's algorithm for the maximum matching in a bipartite graph: when
// everybody who fits a seat is taken, it looks for a chain of moves that frees
// one of them. A seat that was filled stays filled, so an important station is
// never given up for a later one, and no other plan fills more seats. People
// who fit few stations are tried first, which leaves the flexible ones free.
func (b *book) match(seats []int64, free []Operator) map[int]int64 {
	reach := map[int64]int{}
	fits := map[pair]bool{}
	for _, o := range free {
		for _, s := range b.stations {
			if b.fit(o.ID, s.ID).Qualified {
				fits[pair{o.ID, s.ID}] = true
				reach[o.ID]++
			}
		}
	}
	people := append([]Operator(nil), free...)
	sort.SliceStable(people, func(i, j int) bool { return reach[people[i].ID] < reach[people[j].ID] })
	seatOf := map[int64]int{}
	var place func(seat int, tried map[int64]bool) bool
	place = func(seat int, tried map[int64]bool) bool {
		for _, o := range people {
			if tried[o.ID] || !fits[pair{o.ID, seats[seat]}] {
				continue
			}
			tried[o.ID] = true
			held, busy := seatOf[o.ID]
			if !busy || place(held, tried) {
				seatOf[o.ID] = seat
				return true
			}
		}
		return false
	}
	for i := range seats {
		place(i, map[int64]bool{})
	}
	out := map[int]int64{}
	for person, seat := range seatOf {
		out[seat] = person
	}
	return out
}
