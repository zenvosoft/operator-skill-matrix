package domain

import (
	"fmt"
	"sort"
	"strings"

	"zenvosoft.com/operator-skill-matrix/internal/platform/audit"
	"zenvosoft.com/operator-skill-matrix/internal/platform/fault"
	"zenvosoft.com/operator-skill-matrix/internal/platform/store"
)

// Service is the entry point to all operations.
type Service struct {
	db          *store.DB
	audit       *audit.Log
	settings    *store.Table[Settings, *Settings]
	operators   *store.Table[Operator, *Operator]
	skills      *store.Table[Skill, *Skill]
	stations    *store.Table[Station, *Station]
	needs       *store.Table[Need, *Need]
	certs       *store.Table[Cert, *Cert]
	exceptions  *store.Table[Exception, *Exception]
	practice    *store.Table[Practice, *Practice]
	absences    *store.Table[Absence, *Absence]
	assignments *store.Table[Assignment, *Assignment]
	plans       *store.Table[Plan, *Plan]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, audit: log,
		settings:    store.NewTable[Settings](db, "settings"),
		operators:   store.NewTable[Operator](db, "operators"),
		skills:      store.NewTable[Skill](db, "skills"),
		stations:    store.NewTable[Station](db, "stations"),
		needs:       store.NewTable[Need](db, "needs"),
		certs:       store.NewTable[Cert](db, "certs"),
		exceptions:  store.NewTable[Exception](db, "exceptions"),
		practice:    store.NewTable[Practice](db, "practice"),
		absences:    store.NewTable[Absence](db, "absences"),
		assignments: store.NewTable[Assignment](db, "assignments"),
		plans:       store.NewTable[Plan](db, "plans"),
	}
}

func (s *Service) rules(tx *store.Tx) Settings {
	if v, ok := s.settings.First(tx, nil); ok {
		return v
	}
	return defaults()
}

// Settings returns the site rules.
func (s *Service) Settings() (v Settings, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		v = s.rules(tx)
		return nil
	})
	return v, err
}

// SaveSettings replaces the site rules.
func (s *Service) SaveSettings(actor string, v Settings) error {
	var shifts []string
	for _, x := range v.Shifts {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		for _, y := range shifts {
			if same(x, y) {
				return fault.Invalid("shifts", "%s is listed twice.", x)
			}
		}
		shifts = append(shifts, x)
	}
	if len(shifts) == 0 || len(shifts) > 12 {
		return fault.Invalid("shifts", "Name between 1 and 12 shifts.")
	}
	v.Shifts = shifts
	return s.db.Update(func(tx *store.Tx) error {
		old, exists := s.settings.First(tx, nil)
		var err error
		if exists {
			v.Meta = old.Meta
			err = s.settings.Update(tx, &v)
		} else {
			err = s.settings.Insert(tx, &v)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "settings", v.ID, fmt.Sprintf("Shifts %s; warn %d days before; exceptions up to %d days", strings.Join(shifts, ", "), v.WarnDays, v.ExceptionDays))
	})
}

func (s *Service) saveOperator(tx *store.Tx, actor string, o Operator) (int64, error) {
	if strings.TrimSpace(o.Number) == "" || strings.TrimSpace(o.Name) == "" {
		return 0, fault.Invalid("number", "Number and name are required.")
	}
	if _, dup := s.operators.First(tx, func(x Operator) bool { return x.ID != o.ID && same(x.Number, o.Number) }); dup {
		return 0, fault.Invalid("number", "Number %s is already used.", o.Number)
	}
	if o.User != "" {
		if x, dup := s.operators.First(tx, func(x Operator) bool { return x.ID != o.ID && same(x.User, o.User) }); dup {
			return 0, fault.Invalid("user", "User %s belongs to %s.", o.User, x.Name)
		}
	}
	action := "created"
	if o.ID == 0 {
		o.Active = true
		if err := s.operators.Insert(tx, &o); err != nil {
			return 0, err
		}
	} else {
		old, err := s.operators.Get(tx, o.ID)
		if err != nil {
			return 0, err
		}
		o.Meta, action = old.Meta, "changed"
		if err := s.operators.Update(tx, &o); err != nil {
			return 0, err
		}
		if old.Active && !o.Active {
			action = "deactivated"
			today := Today()
			for _, a := range s.assignments.List(tx, func(a Assignment) bool { return a.OperatorID == o.ID && a.Day >= today && !a.Worked }) {
				if err := s.assignments.Delete(tx, a.ID); err != nil {
					return 0, err
				}
			}
			for _, p := range s.plans.List(tx, func(p Plan) bool { return p.OperatorID == o.ID && p.Status == TrainingOpen }) {
				p.Status, p.EndedOn = TrainingCancelled, today
				if err := s.plans.Update(tx, &p); err != nil {
					return 0, err
				}
			}
		}
	}
	return o.ID, s.audit.Add(tx, actor, action, "operator", o.ID, o.Label())
}

// SaveOperator adds a person when o.ID is zero and changes it otherwise. A
// person who leaves is taken out of future plans and open trainings.
func (s *Service) SaveOperator(actor string, o Operator) (id int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		id, err = s.saveOperator(tx, actor, o)
		return err
	})
	return id, err
}

// UpsertOperator adds or updates a person by number, for an HR system.
func (s *Service) UpsertOperator(actor string, in Operator) (created bool, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		if old, ok := s.operators.First(tx, func(o Operator) bool { return same(o.Number, in.Number) }); ok {
			in.ID, in.User = old.ID, old.User
		} else {
			created = true
			if !in.Active {
				return fault.Invalid("active", "There is no person %s who could be deactivated.", in.Number)
			}
		}
		_, err := s.saveOperator(tx, actor, in)
		return err
	})
	return created, err
}

// Operators lists people by name.
func (s *Service) Operators(activeOnly bool) (out []Operator, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.operators.List(tx, func(o Operator) bool { return !activeOnly || o.Active })
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// Operator returns one person.
func (s *Service) Operator(id int64) (o Operator, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		o, err = s.operators.Get(tx, id)
		return err
	})
	return o, err
}

// SaveSkill adds a skill when k.ID is zero and changes it otherwise. A changed
// validity applies to assessments made from then on.
func (s *Service) SaveSkill(actor string, k Skill) (int64, error) {
	if strings.ContainsAny(k.Code, " ,;") {
		return 0, fault.Invalid("code", "The code cannot contain spaces, commas or semicolons.")
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.skills.First(tx, func(x Skill) bool { return x.ID != k.ID && same(x.Code, k.Code) }); dup {
			return fault.Invalid("code", "Skill %s already exists.", k.Code)
		}
		if k.ID == 0 {
			k.Active = true
			if err := s.skills.Insert(tx, &k); err != nil {
				return err
			}
			return s.audit.Add(tx, actor, "created", "skill", k.ID, k.Label())
		}
		old, err := s.skills.Get(tx, k.ID)
		if err != nil {
			return err
		}
		if old.Active && !k.Active {
			if n, used := s.needs.First(tx, func(n Need) bool { return n.SkillID == k.ID }); used {
				st, err := s.stations.Get(tx, n.StationID)
				if err != nil {
					return err
				}
				return fault.Invalid("active", "Station %s asks for this skill. Remove it there first.", st.Code)
			}
		}
		k.Meta = old.Meta
		if err := s.skills.Update(tx, &k); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "skill", k.ID, fmt.Sprintf("%s: valid %d months, lapses after %d days, strict %t, target %d, active %t", k.Label(), k.Months, k.Lapse, k.Strict, k.Target, k.Active))
	})
	return k.ID, err
}

// Skills lists skills by category and code.
func (s *Service) Skills(activeOnly bool) (out []Skill, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.skills.List(tx, func(k Skill) bool { return !activeOnly || k.Active })
		return nil
	})
	sortSkills(out)
	return out, err
}

// Skill returns one skill.
func (s *Service) Skill(id int64) (k Skill, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		k, err = s.skills.Get(tx, id)
		return err
	})
	return k, err
}

// SaveStation adds a station when v.ID is zero and changes it otherwise.
func (s *Service) SaveStation(actor string, v Station) (int64, error) {
	if strings.ContainsAny(v.Code, " /") {
		return 0, fault.Invalid("code", "The code cannot contain spaces or slashes.")
	}
	if v.Target < v.Crew {
		return 0, fault.Invalid("target", "At least %d people should be qualified, because a shift needs that many.", v.Crew)
	}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.stations.First(tx, func(x Station) bool { return x.ID != v.ID && same(x.Code, v.Code) }); dup {
			return fault.Invalid("code", "Station %s already exists.", v.Code)
		}
		action := "changed"
		if v.ID == 0 {
			action, v.Active = "created", true
			if err := s.stations.Insert(tx, &v); err != nil {
				return err
			}
		} else {
			old, err := s.stations.Get(tx, v.ID)
			if err != nil {
				return err
			}
			if old.Active && !v.Active {
				if a, busy := s.assignments.First(tx, func(a Assignment) bool { return a.StationID == v.ID && a.Day >= Today() && !a.Worked }); busy {
					return fault.Invalid("active", "People are planned here on %s. Take them off first.", a.Day)
				}
			}
			v.Meta = old.Meta
			if err := s.stations.Update(tx, &v); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, action, "station", v.ID, fmt.Sprintf("%s: crew %d, target %d, priority %d, active %t", v.Label(), v.Crew, v.Target, v.Priority, v.Active))
	})
	return v.ID, err
}

// Stations lists stations in order of priority.
func (s *Service) Stations(activeOnly bool) (out []Station, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		out = s.stations.List(tx, func(x Station) bool { return !activeOnly || x.Active })
		return nil
	})
	sortStations(out)
	return out, err
}

// Station returns one station.
func (s *Service) Station(id int64) (v Station, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		v, err = s.stations.Get(tx, id)
		return err
	})
	return v, err
}

// SetNeed makes a station ask for a skill at a level, or changes the level.
// It returns how many people lose the station by this.
func (s *Service) SetNeed(actor string, stationID, skillID, level int64) (lost int, err error) {
	if level < Training || level > MaxLevel {
		return 0, fault.Invalid("level", "Choose a level between 1 and 4.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		st, err := s.stations.Get(tx, stationID)
		if err != nil {
			return err
		}
		k, err := s.skills.Get(tx, skillID)
		if err != nil || !k.Active {
			return fault.Invalid("skill_id", "Choose an active skill.")
		}
		before := len(s.book(tx, Today()).qualified(stationID))
		n, exists := s.needs.First(tx, func(n Need) bool { return n.StationID == stationID && n.SkillID == skillID })
		if exists && n.Level == level {
			return fault.Invalid("level", "%s already asks for %s at level %d.", st.Code, k.Code, level)
		}
		n.StationID, n.SkillID, n.Level = stationID, skillID, level
		if exists {
			err = s.needs.Update(tx, &n)
		} else {
			err = s.needs.Insert(tx, &n)
		}
		if err != nil {
			return err
		}
		lost = max(0, before-len(s.book(tx, Today()).qualified(stationID)))
		return s.audit.Add(tx, actor, "asks for", "station", stationID, fmt.Sprintf("%s at level %d", k.Label(), level))
	})
	return lost, err
}

// DropNeed removes a skill from a station and returns the station.
func (s *Service) DropNeed(actor string, id int64) (station int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		n, err := s.needs.Get(tx, id)
		if err != nil {
			return err
		}
		station = n.StationID
		k, err := s.skills.Get(tx, n.SkillID)
		if err != nil {
			return err
		}
		if err := s.needs.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "no longer asks for", "station", station, k.Label())
	})
	return station, err
}

// AddAbsence takes a person out of the plan for a period and removes the
// assignments in it. It returns how many were removed.
func (s *Service) AddAbsence(actor string, a Absence) (removed int, err error) {
	if !ValidDay(a.From) || !ValidDay(a.Until) || a.Until < a.From {
		return 0, fault.Invalid("until", "Choose a valid period.")
	}
	if daysBetween(a.From, a.Until) > 400 {
		return 0, fault.Invalid("until", "The period is longer than 400 days. Deactivate the person instead.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		o, err := s.operators.Get(tx, a.OperatorID)
		if err != nil {
			return err
		}
		if x, dup := s.absences.First(tx, func(x Absence) bool { return x.OperatorID == a.OperatorID && x.From <= a.Until && a.From <= x.Until }); dup {
			return fault.Invalid("from", "%s is already absent from %s to %s.", o.Name, x.From, x.Until)
		}
		a.By = actor
		if err := s.absences.Insert(tx, &a); err != nil {
			return err
		}
		for _, x := range s.assignments.List(tx, func(x Assignment) bool {
			return x.OperatorID == a.OperatorID && x.Day >= a.From && x.Day <= a.Until && !x.Worked
		}) {
			if err := s.assignments.Delete(tx, x.ID); err != nil {
				return err
			}
			removed++
		}
		return s.audit.Add(tx, actor, "absent", "operator", o.ID, fmt.Sprintf("%s to %s, %s removed", a.From, a.Until, plural(removed, "assignment", "assignments")))
	})
	return removed, err
}

// DeleteAbsence removes an absence and returns the person.
func (s *Service) DeleteAbsence(actor string, id int64) (operator int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		a, err := s.absences.Get(tx, id)
		if err != nil {
			return err
		}
		operator = a.OperatorID
		if err := s.absences.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "removed absence", "operator", operator, a.From+" to "+a.Until)
	})
	return operator, err
}
