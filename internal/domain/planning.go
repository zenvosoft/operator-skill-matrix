package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/operator-skill-matrix/internal/platform/fault"
	"zenvosoft.com/operator-skill-matrix/internal/platform/store"
)

const (
	planBack  = 7  // days back in which a plan can still be corrected
	planAhead = 90 // days ahead that can be planned
)

func (s *Service) checkShift(tx *store.Tx, day, shift string) error {
	if !ValidDay(day) || day < addDays(Today(), -planBack) || day > addDays(Today(), planAhead) {
		return fault.Invalid("day", "Plans can be changed from %d days back to %d days ahead.", planBack, planAhead)
	}
	if !contains(s.rules(tx).Shifts, shift) {
		return fault.Invalid("shift", "Choose one of the shifts.")
	}
	return nil
}

func (s *Service) shiftList(tx *store.Tx, day, shift string) []Assignment {
	return s.assignments.List(tx, func(a Assignment) bool { return a.Day == day && a.Shift == shift })
}

// trainerFor finds a person of the crew who can train somebody at a station.
func (b *book) trainerFor(list []Assignment, station int64, trainee int64) bool {
	gaps := b.fit(trainee, station).Gaps
	for _, a := range list {
		if a.StationID == station && !a.Trainee && a.OperatorID != trainee && b.canTrain(a.OperatorID, station, gaps) {
			return true
		}
	}
	return false
}

// Assign puts a person on a station. A person who is not allowed to work there
// can only come as a trainee, next to somebody who can train them.
func (s *Service) Assign(actor string, a Assignment) error {
	return s.db.Update(func(tx *store.Tx) error {
		if err := s.checkShift(tx, a.Day, a.Shift); err != nil {
			return err
		}
		o, err := s.operators.Get(tx, a.OperatorID)
		if err != nil || !o.Active {
			return fault.Invalid("operator_id", "Choose an active person.")
		}
		st, err := s.stations.Get(tx, a.StationID)
		if err != nil || !st.Active {
			return fault.Invalid("station_id", "Choose an active station.")
		}
		b := s.book(tx, a.Day)
		if x, away := b.absent[o.ID]; away {
			return fault.Invalid("operator_id", "%s is absent from %s to %s.", o.Name, x.From, x.Until)
		}
		if x, busy := s.assignments.First(tx, func(x Assignment) bool { return x.OperatorID == o.ID && x.Day == a.Day }); busy {
			at, err := s.stations.Get(tx, x.StationID)
			if err != nil {
				return err
			}
			return fault.Invalid("operator_id", "%s is already planned at %s in the shift %s on this day.", o.Name, at.Code, x.Shift)
		}
		list := s.shiftList(tx, a.Day, a.Shift)
		for _, x := range list {
			if x.Worked {
				return fault.Invalid("", "This shift is confirmed and can no longer be changed.")
			}
		}
		fit := b.fit(o.ID, st.ID)
		if a.Trainee {
			if fit.Qualified {
				return fault.Invalid("operator_id", "%s is qualified for %s and does not need training there.", o.Name, st.Code)
			}
			if !b.trainerFor(list, st.ID, o.ID) {
				return fault.Invalid("operator_id", "Nobody planned at %s can train %s. First plan a person with level 4 in the missing skills.", st.Code, o.Name)
			}
		} else {
			if !fit.Allowed {
				return fault.Invalid("operator_id", "%s may not work at %s. %s.", o.Name, st.Code, joinReasons(fit))
			}
			crew := 0
			for _, x := range list {
				if x.StationID == st.ID && !x.Trainee {
					crew++
				}
			}
			if crew >= int(st.Crew) {
				return fault.Invalid("station_id", "%s is already fully staffed.", st.Code)
			}
		}
		a.By, a.Worked = actor, false
		if err := s.assignments.Insert(tx, &a); err != nil {
			return err
		}
		role := ""
		if a.Trainee {
			role = " as trainee"
		}
		return s.audit.Add(tx, actor, "assigned", "station", st.ID, fmt.Sprintf("%s%s, %s %s", o.Name, role, a.Day, a.Shift))
	})
}

func joinReasons(f Fit) string {
	out := ""
	for i, r := range f.Reasons() {
		if i > 0 {
			out += "; "
		}
		out += r
	}
	return out
}

// Unassign takes a person off a station and returns the assignment.
func (s *Service) Unassign(actor string, id int64) (a Assignment, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		if a, err = s.assignments.Get(tx, id); err != nil {
			return err
		}
		if a.Worked {
			return fault.Invalid("", "This shift is confirmed and can no longer be changed.")
		}
		o, err := s.operators.Get(tx, a.OperatorID)
		if err != nil {
			return err
		}
		if err := s.assignments.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "took off", "station", a.StationID, fmt.Sprintf("%s, %s %s", o.Name, a.Day, a.Shift))
	})
	return a, err
}

// Fill staffs the open positions of a shift with qualified people. It keeps
// what is planned, never uses exceptions or trainees, and returns how many
// positions were filled and how many stay open.
func (s *Service) Fill(actor, day, shift string) (filled, open int, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		if err := s.checkShift(tx, day, shift); err != nil {
			return err
		}
		b := s.book(tx, day)
		crew := map[int64]int{}
		for _, a := range s.shiftList(tx, day, shift) {
			if a.Worked {
				return fault.Invalid("", "This shift is confirmed and can no longer be changed.")
			}
			if !a.Trainee {
				crew[a.StationID]++
			}
		}
		var seats []int64
		for _, st := range b.stations {
			for n := crew[st.ID]; n < int(st.Crew); n++ {
				seats = append(seats, st.ID)
			}
		}
		if len(seats) == 0 {
			return fault.Invalid("", "Every position of this shift is staffed.")
		}
		found := b.match(seats, s.free(tx, b, day))
		for i := range seats { // in order, so that IDs do not depend on chance
			person, ok := found[i]
			if !ok {
				continue
			}
			a := Assignment{Day: day, Shift: shift, StationID: seats[i], OperatorID: person, By: actor}
			if err := s.assignments.Insert(tx, &a); err != nil {
				return err
			}
			filled++
		}
		open = len(seats) - filled
		return s.audit.Add(tx, actor, "filled shift", "plan", 0, fmt.Sprintf("%s %s: %d filled, %d open", day, shift, filled, open))
	})
	return filled, open, err
}

// free lists the people who are present and not planned on the day.
func (s *Service) free(tx *store.Tx, b *book, day string) []Operator {
	busy := map[int64]bool{}
	for _, a := range s.assignments.List(tx, func(a Assignment) bool { return a.Day == day }) {
		busy[a.OperatorID] = true
	}
	var out []Operator
	for _, o := range b.operators {
		if _, away := b.absent[o.ID]; !away && !busy[o.ID] {
			out = append(out, o)
		}
	}
	return out
}

func (s *Service) addPractice(tx *store.Tx, operator, station int64, day, source string) (bool, error) {
	if _, dup := s.practice.First(tx, func(p Practice) bool {
		return p.OperatorID == operator && p.StationID == station && p.Day == day
	}); dup {
		return false, nil
	}
	return true, s.practice.Insert(tx, &Practice{OperatorID: operator, StationID: station, Day: day, Source: source})
}

// Confirm records that a shift was worked as planned. It counts as practice
// for everybody who was qualified; trainees and exceptions gain none.
func (s *Service) Confirm(actor, day, shift string) (n int, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		if err := s.checkShift(tx, day, shift); err != nil {
			return err
		}
		if day > Today() {
			return fault.Invalid("", "A shift can be confirmed on its day or later.")
		}
		list := s.shiftList(tx, day, shift)
		if len(list) == 0 {
			return fault.Invalid("", "Nobody is planned in this shift.")
		}
		b := s.book(tx, day)
		for _, a := range list {
			if a.Worked {
				return fault.Invalid("", "This shift is already confirmed.")
			}
			a.Worked = true
			if err := s.assignments.Update(tx, &a); err != nil {
				return err
			}
			if a.Trainee || !b.fit(a.OperatorID, a.StationID).Qualified {
				continue
			}
			if _, err := s.addPractice(tx, a.OperatorID, a.StationID, day, "plan"); err != nil {
				return err
			}
			n++
		}
		return s.audit.Add(tx, actor, "confirmed shift", "plan", 0, fmt.Sprintf("%s %s: %d people, practice counted for %d", day, shift, len(list), n))
	})
	return n, err
}

// RecordPractice stores that a person worked at a station, for example from a
// login at the machine. A repeated message changes nothing.
func (s *Service) RecordPractice(actor, number, station, day string) (recorded bool, err error) {
	if day == "" {
		day = Today()
	}
	if !ValidDay(day) || day > Today() || day < addDays(Today(), -365) {
		return false, fault.Invalid("day", "The day must be within the last year.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		o, st, err := s.find(tx, number, station)
		if err != nil {
			return err
		}
		if !s.book(tx, day).fit(o.ID, st.ID).Qualified {
			return fault.Invalid("operator", "%s was not qualified for %s on %s, so this does not count as practice.", o.Name, st.Code, day)
		}
		if recorded, err = s.addPractice(tx, o.ID, st.ID, day, "api"); err != nil || !recorded {
			return err
		}
		return s.audit.Add(tx, actor, "practised", "operator", o.ID, st.Code+" on "+day)
	})
	return recorded, err
}

func (s *Service) find(tx *store.Tx, number, station string) (Operator, Station, error) {
	o, ok := s.operators.First(tx, func(o Operator) bool { return same(o.Number, number) })
	if !ok {
		return o, Station{}, store.ErrNotFound
	}
	st, ok := s.stations.First(tx, func(x Station) bool { return same(x.Code, station) })
	if !ok {
		return o, st, store.ErrNotFound
	}
	return o, st, nil
}

// Clearance answers whether a person may work at a station today.
type Clearance struct {
	Operator Operator
	Station  Station
	Fit      Fit
	Allowed  bool
	Reason   string
}

// Clear checks one person against one station, for a machine login.
func (s *Service) Clear(number, station string) (c Clearance, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		c.Operator, c.Station, err = s.find(tx, number, station)
		if err != nil {
			return err
		}
		c.Fit = s.book(tx, Today()).fit(c.Operator.ID, c.Station.ID)
		switch {
		case !c.Operator.Active:
			c.Reason = "The person is not active."
		case !c.Station.Active:
			c.Reason = "The station is not active."
		case c.Fit.Qualified:
			c.Allowed, c.Reason = true, "Qualified."
		case c.Fit.Allowed:
			c.Allowed, c.Reason = true, "Exception until "+c.Fit.Exception.Until+". "+joinReasons(c.Fit)+"."
		default:
			c.Reason = joinReasons(c.Fit) + "."
		}
		return nil
	})
	return c, err
}

// Placed is a person on a station with the state of the qualification now.
type Placed struct {
	Assignment Assignment
	Operator   Operator
	Problem    string // why the plan no longer holds
	Exception  Exception
	Soon       []string
}

// Candidate is a person who could take an open position.
type Candidate struct {
	Operator Operator
	Fit      Fit
	Last     string // last practice of the skills of this station
	Others   int    // other stations with open positions the person fits
}

// PlanRow is a station in the plan of a shift.
type PlanRow struct {
	Station    Station
	Placed     []Placed
	Open       int
	Candidates []Candidate
	Trainees   []Candidate // people who could learn here in this shift
}

// PlanView is the plan of one shift.
type PlanView struct {
	Day, Shift    string
	Shifts        []string
	Before, After string // days
	Rows          []PlanRow
	Free          []Operator // present, not planned on this day
	Absent        []Operator
	Seats, Open   int
	Problems      int
	Confirmed     bool
	Editable      bool
	CanConfirm    bool
}

func (s *Service) planView(tx *store.Tx, day, shift string) PlanView {
	v := PlanView{Day: day, Shift: shift, Shifts: s.rules(tx).Shifts, Before: addDays(day, -1), After: addDays(day, 1)}
	b := s.book(tx, day)
	list := s.shiftList(tx, day, shift)
	v.Free = s.free(tx, b, day)
	for _, o := range b.operators {
		if _, away := b.absent[o.ID]; away {
			v.Absent = append(v.Absent, o)
		}
	}
	names := map[int64]Operator{}
	for _, o := range s.operators.List(tx, nil) {
		names[o.ID] = o
	}
	stations := b.stations
	for _, st := range s.stations.List(tx, func(x Station) bool { return !x.Active }) {
		for _, a := range list {
			if a.StationID == st.ID { // an old plan of a station that is gone
				stations = append(stations, st)
				break
			}
		}
	}
	for _, st := range stations {
		row := PlanRow{Station: st, Open: int(st.Crew)}
		v.Seats += int(st.Crew)
		for _, a := range list {
			if a.StationID != st.ID {
				continue
			}
			p := Placed{Assignment: a, Operator: names[a.OperatorID]}
			fit := b.fit(a.OperatorID, st.ID)
			if x, away := b.absent[a.OperatorID]; away {
				p.Problem = "Absent until " + x.Until
			} else if a.Trainee {
				if !fit.Qualified && !b.trainerFor(list, st.ID, a.OperatorID) {
					p.Problem = "No trainer in this shift"
				}
			} else if !fit.Allowed {
				p.Problem = joinReasons(fit)
			} else if !fit.Qualified {
				p.Exception = fit.Exception
			}
			p.Soon = fit.Soon
			if !a.Trainee {
				row.Open--
			}
			if p.Problem != "" {
				v.Problems++
			}
			v.Confirmed = v.Confirmed || a.Worked
			row.Placed = append(row.Placed, p)
		}
		row.Open = max(0, row.Open)
		v.Open += row.Open
		v.Rows = append(v.Rows, row)
	}
	today := Today()
	v.Editable = !v.Confirmed && day >= addDays(today, -planBack) && day <= addDays(today, planAhead) && contains(v.Shifts, shift)
	v.CanConfirm = v.Editable && day <= today && len(list) > 0
	if !v.Editable {
		return v
	}
	for i := range v.Rows {
		row := &v.Rows[i]
		if !row.Station.Active {
			continue
		}
		for _, o := range v.Free {
			c := Candidate{Operator: o, Fit: b.fit(o.ID, row.Station.ID)}
			if c.Fit.Allowed && row.Open > 0 {
				c.Last = b.practised(o.ID, row.Station.ID)
				for j, other := range v.Rows {
					if j != i && other.Open > 0 && b.fit(o.ID, other.Station.ID).Qualified {
						c.Others++
					}
				}
				row.Candidates = append(row.Candidates, c)
			}
			if !c.Fit.Qualified && b.trainerFor(list, row.Station.ID, o.ID) {
				row.Trainees = append(row.Trainees, c)
			}
		}
		// Qualified people first, then those who are not needed elsewhere, then
		// those who have not used the skill for the longest time.
		sort.SliceStable(row.Candidates, func(x, y int) bool {
			p, q := row.Candidates[x], row.Candidates[y]
			if p.Fit.Qualified != q.Fit.Qualified {
				return p.Fit.Qualified
			}
			if p.Others != q.Others {
				return p.Others < q.Others
			}
			return p.Last < q.Last
		})
	}
	return v
}

// PlanFor shows the plan of a shift. Without values it is today's first shift.
func (s *Service) PlanFor(day, shift string) (v PlanView, err error) {
	if !ValidDay(day) {
		day = Today()
	}
	err = s.db.View(func(tx *store.Tx) error {
		if shift == "" {
			shift = s.rules(tx).Shifts[0]
		}
		v = s.planView(tx, day, shift)
		return nil
	})
	return v, err
}
