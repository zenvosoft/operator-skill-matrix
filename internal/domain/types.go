// Package domain holds operators, skills, certifications and stations, and
// decides who may work where. It knows nothing about HTTP.
package domain

import (
	"fmt"
	"strings"
	"time"

	"zenvosoft.com/operator-skill-matrix/internal/platform/store"
)

const dayLayout = "2006-01-02"

// The level scale. A station asks for a minimum level per skill.
const (
	Training  = 1 // is learning, never alone
	Assisted  = 2 // works with somebody nearby
	Alone     = 3 // works alone at the required speed and quality
	Trainer   = 4 // can also train others
	MaxLevel  = Trainer
	dayLength = 24 * time.Hour
)

// LevelLabel names a level.
func LevelLabel(n int64) string {
	switch n {
	case Training:
		return "1 In training"
	case Assisted:
		return "2 With support"
	case Alone:
		return "3 Alone"
	case Trainer:
		return "4 Can train others"
	}
	return "0 None"
}

// Operator is a person who works at stations.
type Operator struct {
	store.Meta
	Number string `json:"number"` // personnel or badge number
	Name   string `json:"name"`
	Team   string `json:"team"`
	User   string `json:"user"` // user name in this application, if the person has one
	Active bool   `json:"active"`
}

// Label is the name with the number.
func (o Operator) Label() string { return o.Name + " (" + o.Number + ")" }

// Skill is something that can be assessed and certified.
type Skill struct {
	store.Meta
	Code     string `json:"code"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Months   int64  `json:"months"` // validity of a certification, 0 = no end
	Lapse    int64  `json:"lapse"`  // days without practice after which it lapses, 0 = never
	Strict   bool   `json:"strict"` // no exception allowed, e.g. a licence
	Target   int64  `json:"target"` // how many people should be able to work alone
	Notes    string `json:"notes"`  // how it is assessed
	Active   bool   `json:"active"`
}

// Label is the code with the name.
func (s Skill) Label() string { return s.Code + " " + s.Name }

// Station is a workplace that needs certified people.
type Station struct {
	store.Meta
	Code     string `json:"code"`
	Name     string `json:"name"`
	Line     string `json:"line"`
	Crew     int64  `json:"crew"`     // people needed in a shift
	Target   int64  `json:"target"`   // people who should be qualified for it
	Priority int64  `json:"priority"` // 1 is staffed first
	Active   bool   `json:"active"`
}

// Label is the code with the name.
func (s Station) Label() string { return s.Code + " " + s.Name }

// Need is a skill that a station asks for.
type Need struct {
	store.Meta
	StationID int64 `json:"station_id"`
	SkillID   int64 `json:"skill_id"`
	Level     int64 `json:"level"`
}

// Cert is one assessment of one skill. The newest one counts. Nothing is
// overwritten, so the matrix can be shown for any day in the past.
type Cert struct {
	store.Meta
	OperatorID int64  `json:"operator_id"`
	SkillID    int64  `json:"skill_id"`
	Level      int64  `json:"level"`
	Day        string `json:"day"`   // day of the assessment
	Until      string `json:"until"` // last valid day, empty = no end
	Assessor   string `json:"assessor"`
	Method     string `json:"method"`
	Evidence   string `json:"evidence"`
	EnteredBy  string `json:"entered_by"`
	RevokedOn  string `json:"revoked_on"`
	RevokedBy  string `json:"revoked_by"`
	Reason     string `json:"reason"`
	Void       bool   `json:"void"` // entered by mistake: treated as if it never existed
}

// LevelText is the level for people.
func (c Cert) LevelText() string { return LevelLabel(c.Level) }

// Methods of assessment.
var Methods = []string{"observed", "test", "course", "external", "transfer"}

// MethodLabel names an assessment method.
func MethodLabel(m string) string {
	return map[string]string{"observed": "Observed at the station", "test": "Test", "course": "Course", "external": "External certificate", "transfer": "Taken over from an older record"}[m]
}

// MethodText is the method for people.
func (c Cert) MethodText() string { return MethodLabel(c.Method) }

// Exception lets a person work at a station for a short time although a skill
// is missing. Skills marked as strict are never covered.
type Exception struct {
	store.Meta
	OperatorID int64  `json:"operator_id"`
	StationID  int64  `json:"station_id"`
	From       string `json:"from"`
	Until      string `json:"until"`
	Reason     string `json:"reason"`
	By         string `json:"by"`
	EndedOn    string `json:"ended_on"`
}

// On reports whether the exception applies on a day.
func (e Exception) On(day string) bool {
	return e.From <= day && day <= e.Until && (e.EndedOn == "" || day < e.EndedOn)
}

// Practice records that a person worked at a station on a day. It keeps the
// skills of that station alive.
type Practice struct {
	store.Meta
	OperatorID int64  `json:"operator_id"`
	StationID  int64  `json:"station_id"`
	Day        string `json:"day"`
	Source     string `json:"source"` // plan or api
}

// Absence is a period in which a person cannot be planned. No reason is
// stored, because it may be medical.
type Absence struct {
	store.Meta
	OperatorID int64  `json:"operator_id"`
	From       string `json:"from"`
	Until      string `json:"until"`
	By         string `json:"by"`
}

// Assignment puts a person on a station for one shift.
type Assignment struct {
	store.Meta
	Day        string `json:"day"`
	Shift      string `json:"shift"`
	StationID  int64  `json:"station_id"`
	OperatorID int64  `json:"operator_id"`
	Trainee    bool   `json:"trainee"` // learns here and does not count for the crew
	By         string `json:"by"`
	Worked     bool   `json:"worked"` // confirmed after the shift
}

// Training states.
const (
	TrainingOpen      = "open"
	TrainingDone      = "done"
	TrainingCancelled = "cancelled"
)

// Plan is a planned training of one person in one skill.
type Plan struct {
	store.Meta
	OperatorID int64  `json:"operator_id"`
	SkillID    int64  `json:"skill_id"`
	Level      int64  `json:"level"` // target
	TrainerID  int64  `json:"trainer_id"`
	Due        string `json:"due"`
	Status     string `json:"status"`
	Note       string `json:"note"`
	By         string `json:"by"`
	EndedOn    string `json:"ended_on"`
}

// LevelText is the target level for people.
func (p Plan) LevelText() string { return LevelLabel(p.Level) }

// Late reports whether the training should be finished by now.
func (p Plan) Late() bool { return p.Status == TrainingOpen && p.Due < Today() }

// Settings are the site rules.
type Settings struct {
	store.Meta
	Shifts        []string `json:"shifts"`
	WarnDays      int64    `json:"warn_days"`      // expiry is announced this long before
	ExceptionDays int64    `json:"exception_days"` // longest exception
}

func defaults() Settings {
	return Settings{Shifts: []string{"Early", "Late", "Night"}, WarnDays: 60, ExceptionDays: 14}
}

// Today is the current calendar day on the server.
func Today() string { return time.Now().Format(dayLayout) }

// ValidDay reports whether s is a calendar day.
func ValidDay(s string) bool {
	_, err := time.Parse(dayLayout, s)
	return err == nil
}

// addDays moves a calendar day.
func addDays(day string, n int) string {
	t, err := time.Parse(dayLayout, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, n).Format(dayLayout)
}

// daysBetween counts the days from a to b.
func daysBetween(a, b string) int {
	x, err1 := time.Parse(dayLayout, a)
	y, err2 := time.Parse(dayLayout, b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(y.Sub(x) / dayLength)
}

// addMonths gives the same day n months later, or the last day of that month
// if it is shorter: 31 January + 1 month = 28 or 29 February.
func addMonths(day string, n int) string {
	t, err := time.Parse(dayLayout, day)
	if err != nil {
		return ""
	}
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(t.Day(), last), 0, 0, 0, 0, time.UTC).Format(dayLayout)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
