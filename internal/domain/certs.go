package domain

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"zenvosoft.com/operator-skill-matrix/internal/platform/fault"
	"zenvosoft.com/operator-skill-matrix/internal/platform/store"
)

// notSelf refuses decisions of people about themselves.
func notSelf(actor string, o Operator) error {
	if o.User != "" && same(o.User, actor) {
		return fault.Denied("Nobody can decide about their own skills. Ask another assessor.")
	}
	return nil
}

func (s *Service) certify(tx *store.Tx, actor string, c Cert) (Cert, error) {
	o, err := s.operators.Get(tx, c.OperatorID)
	if err != nil || !o.Active {
		return c, fault.Invalid("operator_id", "Choose an active person.")
	}
	if err := notSelf(actor, o); err != nil {
		return c, err
	}
	k, err := s.skills.Get(tx, c.SkillID)
	if err != nil || !k.Active {
		return c, fault.Invalid("skill_id", "Choose an active skill.")
	}
	switch {
	case c.Level < Training || c.Level > MaxLevel:
		return c, fault.Invalid("level", "Choose a level between 1 and 4.")
	case !ValidDay(c.Day):
		return c, fault.Invalid("day", "Enter the day of the assessment.")
	case c.Day > Today():
		return c, fault.Invalid("day", "The assessment cannot be in the future.")
	case !contains(Methods, c.Method):
		return c, fault.Invalid("method", "Choose how the skill was assessed.")
	case c.Method == "external" && c.Evidence == "":
		return c, fault.Invalid("evidence", "Enter the number or the place of the external certificate.")
	case c.Assessor == "":
		return c, fault.Invalid("assessor", "Enter who assessed.")
	case same(c.Assessor, o.Name):
		return c, fault.Invalid("assessor", "Nobody can assess themselves.")
	}
	if c.Until == "" && k.Months > 0 {
		c.Until = addMonths(c.Day, int(k.Months))
	}
	if c.Until != "" && (!ValidDay(c.Until) || c.Until < c.Day) {
		return c, fault.Invalid("until", "The last valid day must be a day after the assessment.")
	}
	c.EnteredBy = actor
	if err := s.certs.Insert(tx, &c); err != nil {
		return c, err
	}
	for _, p := range s.plans.List(tx, func(p Plan) bool {
		return p.OperatorID == c.OperatorID && p.SkillID == c.SkillID && p.Status == TrainingOpen && p.Level <= c.Level
	}) {
		p.Status, p.EndedOn = TrainingDone, c.Day
		if err := s.plans.Update(tx, &p); err != nil {
			return c, err
		}
	}
	detail := fmt.Sprintf("%s: %s on %s by %s", k.Code, c.LevelText(), c.Day, c.Assessor)
	if c.Until != "" {
		detail += ", until " + c.Until
	}
	return c, s.audit.Add(tx, actor, "certified", "operator", o.ID, detail)
}

// Certify records an assessment. It replaces the earlier one of the same skill
// and finishes the open training that aimed at this level.
func (s *Service) Certify(actor string, c Cert) (out Cert, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		out, err = s.certify(tx, actor, c)
		return err
	})
	return out, err
}

// EndCert revokes a certification from today on, or voids one that was entered
// by mistake. A voided one never counted, so the one before it applies again.
func (s *Service) EndCert(actor string, id int64, void bool, reason string) (operator int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		c, err := s.certs.Get(tx, id)
		if err != nil {
			return err
		}
		operator = c.OperatorID
		o, err := s.operators.Get(tx, c.OperatorID)
		if err != nil {
			return err
		}
		if err := notSelf(actor, o); err != nil {
			return err
		}
		if c.Void || (c.RevokedOn != "" && !void) {
			return fault.Invalid("", "This certification has already ended.")
		}
		current := s.book(tx, Today()).certs[pair{c.OperatorID, c.SkillID}]
		if !void && current.ID != c.ID {
			return fault.Invalid("", "A newer assessment of this skill exists. Revoke that one.")
		}
		k, err := s.skills.Get(tx, c.SkillID)
		if err != nil {
			return err
		}
		action := "revoked"
		if void {
			action, c.Void = "voided", true
		} else {
			c.RevokedOn = Today()
		}
		c.RevokedBy, c.Reason = actor, reason
		if err := s.certs.Update(tx, &c); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, action, "operator", o.ID, fmt.Sprintf("%s %s of %s: %s", k.Code, c.LevelText(), c.Day, reason))
	})
	return operator, err
}

// ImportCerts takes over older records from a spreadsheet: personnel number,
// skill code, level, day of the assessment, assessor and, if wanted, the last
// valid day. Either every line is stored or none.
func (s *Service) ImportCerts(actor, text string) (n int, err error) {
	text = strings.TrimPrefix(strings.TrimSpace(text), "\ufeff")
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.TrimLeadingSpace = -1, true
	for _, sep := range []rune{'\t', ';', ','} {
		if strings.ContainsRune(first, sep) {
			r.Comma = sep
			break
		}
	}
	err = s.db.Update(func(tx *store.Tx) error {
		people, skills := map[string]int64{}, map[string]int64{}
		for _, o := range s.operators.List(tx, nil) {
			people[strings.ToLower(o.Number)] = o.ID
		}
		for _, k := range s.skills.List(tx, nil) {
			skills[strings.ToLower(k.Code)] = k.ID
		}
		var faults []string
		for {
			row, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return fault.Invalid("text", "The text cannot be read as a table: %v", err)
			}
			line, _ := r.FieldPos(0)
			for i := range row {
				row[i] = strings.TrimSpace(row[i])
			}
			if line == 1 && strings.EqualFold(row[0], "number") {
				continue // heading
			}
			if len(row) < 5 || len(row) > 6 {
				faults = append(faults, fmt.Sprintf("Line %d: 5 or 6 columns are expected, found %d.", line, len(row)))
				continue
			}
			c := Cert{OperatorID: people[strings.ToLower(row[0])], SkillID: skills[strings.ToLower(row[1])], Day: row[3], Assessor: row[4], Method: "transfer"}
			c.Level, _ = strconv.ParseInt(row[2], 10, 64)
			if len(row) == 6 {
				c.Until = row[5]
			}
			switch {
			case c.OperatorID == 0:
				faults = append(faults, fmt.Sprintf("Line %d: there is no person %s.", line, row[0]))
			case c.SkillID == 0:
				faults = append(faults, fmt.Sprintf("Line %d: there is no skill %s.", line, row[1]))
			case len(row[4]) > 80:
				faults = append(faults, fmt.Sprintf("Line %d: the assessor is too long.", line))
			default:
				if _, err := s.certify(tx, actor, c); err != nil {
					f, ok := fault.As(err)
					if !ok {
						return err
					}
					faults = append(faults, fmt.Sprintf("Line %d: %s", line, f.Error()))
					continue
				}
				n++
			}
		}
		if len(faults) > 0 {
			more := ""
			if len(faults) > 8 {
				more = fmt.Sprintf(" And %d more.", len(faults)-8)
				faults = faults[:8]
			}
			return fault.Invalid("text", "Nothing was stored. %s%s", strings.Join(faults, " "), more)
		}
		if n == 0 {
			return fault.Invalid("text", "There are no lines to import.")
		}
		return nil
	})
	return n, err
}

// AddException lets a person work at a station for a short time.
func (s *Service) AddException(actor string, e Exception) (operator int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		o, err := s.operators.Get(tx, e.OperatorID)
		if err != nil || !o.Active {
			return fault.Invalid("operator_id", "Choose an active person.")
		}
		if err := notSelf(actor, o); err != nil {
			return err
		}
		st, err := s.stations.Get(tx, e.StationID)
		if err != nil || !st.Active {
			return fault.Invalid("station_id", "Choose an active station.")
		}
		longest := int(s.rules(tx).ExceptionDays)
		switch {
		case !ValidDay(e.From) || e.From < Today():
			return fault.Invalid("from", "The exception can start today or later.")
		case !ValidDay(e.Until) || e.Until < e.From:
			return fault.Invalid("until", "The last day must not be before the first day.")
		case daysBetween(e.From, e.Until)+1 > longest:
			return fault.Invalid("until", "An exception can last %d days at most.", longest)
		}
		b := s.book(tx, e.From)
		fit := b.fit(o.ID, st.ID)
		if fit.Qualified {
			return fault.Invalid("station_id", "%s is qualified for %s and needs no exception.", o.Name, st.Code)
		}
		for _, g := range fit.Gaps {
			if g.Skill.Strict {
				return fault.Invalid("station_id", "%s allows no exception: %s.", g.Skill.Code, g.Have.Text())
			}
		}
		if x, dup := s.exceptions.First(tx, func(x Exception) bool {
			return x.OperatorID == e.OperatorID && x.StationID == e.StationID && x.EndedOn == "" && x.From <= e.Until && e.From <= x.Until
		}); dup {
			return fault.Invalid("from", "There is already an exception from %s to %s.", x.From, x.Until)
		}
		e.By, operator = actor, o.ID
		if err := s.exceptions.Insert(tx, &e); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "allowed exception", "operator", o.ID, fmt.Sprintf("%s from %s to %s: %s", st.Code, e.From, e.Until, e.Reason))
	})
	return operator, err
}

// EndException ends an exception from today on.
func (s *Service) EndException(actor string, id int64) (operator int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		e, err := s.exceptions.Get(tx, id)
		if err != nil {
			return err
		}
		operator = e.OperatorID
		if e.EndedOn != "" || e.Until < Today() {
			return fault.Invalid("", "This exception has already ended.")
		}
		e.EndedOn = Today()
		if err := s.exceptions.Update(tx, &e); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "ended exception", "operator", operator, e.From+" to "+e.Until)
	})
	return operator, err
}

// PlanTraining plans the training of a person in a skill.
func (s *Service) PlanTraining(actor string, p Plan) error {
	return s.db.Update(func(tx *store.Tx) error {
		o, err := s.operators.Get(tx, p.OperatorID)
		if err != nil || !o.Active {
			return fault.Invalid("operator_id", "Choose an active person.")
		}
		k, err := s.skills.Get(tx, p.SkillID)
		if err != nil || !k.Active {
			return fault.Invalid("skill_id", "Choose an active skill.")
		}
		b := s.book(tx, Today())
		st := b.standing(o.ID, k.ID)
		switch {
		case p.Level < Training || p.Level > MaxLevel:
			return fault.Invalid("level", "Choose a level between 1 and 4.")
		case st.State == Valid && st.Level() >= p.Level:
			return fault.Invalid("level", "%s already has %s at level %d.", o.Name, k.Code, st.Level())
		case !ValidDay(p.Due) || p.Due < Today():
			return fault.Invalid("due", "The training must be finished today or later.")
		}
		if p.TrainerID != 0 {
			t, err := s.operators.Get(tx, p.TrainerID)
			if err != nil || !t.Active || t.ID == o.ID {
				return fault.Invalid("trainer_id", "Choose another active person as trainer.")
			}
			if b.standing(t.ID, k.ID).Level() < Trainer {
				return fault.Invalid("trainer_id", "%s does not have %s at level 4 and cannot train others.", t.Name, k.Code)
			}
		}
		if _, dup := s.plans.First(tx, func(x Plan) bool { return x.OperatorID == o.ID && x.SkillID == k.ID && x.Status == TrainingOpen }); dup {
			return fault.Invalid("skill_id", "A training of %s in %s is already open.", o.Name, k.Code)
		}
		p.Status, p.By, p.EndedOn = TrainingOpen, actor, ""
		if err := s.plans.Insert(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "planned training", "operator", o.ID, fmt.Sprintf("%s to %s until %s", k.Code, p.LevelText(), p.Due))
	})
}

// CancelTraining gives up an open training.
func (s *Service) CancelTraining(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.plans.Get(tx, id)
		if err != nil {
			return err
		}
		if p.Status != TrainingOpen {
			return fault.Invalid("", "This training is not open.")
		}
		k, err := s.skills.Get(tx, p.SkillID)
		if err != nil {
			return err
		}
		p.Status, p.EndedOn = TrainingCancelled, Today()
		if err := s.plans.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "cancelled training", "operator", p.OperatorID, k.Code)
	})
}
