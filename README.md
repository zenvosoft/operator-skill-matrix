# Operator Skill Matrix

Matches certified operators to stations. It records who is certified for what and until when, shows which stations depend on too few people, and staffs a shift only with people who are qualified on that day.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data. It has not been used in production and not been
connected to a real machine or HR system: try it with your own data first.

## Features

- **Skill matrix** with four levels, for today or any day in the past, by team and category, with print and CSV.
- **Certifications** with assessor, method, evidence and last valid day. Nothing is overwritten.
- **Validity rules per skill**: ends after a number of months, or lapses after a number of days without practice.
- **Station requirements**: any number of skills, each with a minimum level.
- **Coverage**: qualified people against the target, stations without a full crew, skills that depend on one person, and who is closest to being qualified.
- **Shift plan** that refuses people who are absent, planned twice or not qualified on that day.
- **Automatic staffing** that also finds exchanges, for example moving one person so that another can take the free position.
- **Trainees** can be planned only next to a person who can train them.
- **Exceptions** with a reason and a time limit, never for skills marked as strict.
- **Training plans**, finished automatically by the certification, and a list of renewals.
- **JSON API** to ask at a machine login whether a person may work there.

## Levels

| Level | Meaning |
|---|---|
| 1 | in training |
| 2 | works with support |
| 3 | works alone at the required speed and quality |
| 4 | can also train others |

## Rules

- A person is qualified for a station if every skill it asks for is valid on that day at the minimum level or above. A station that asks for nothing accepts everybody, and says so.
- The newest assessment of a skill counts, also if its level is lower. An entry marked as a mistake never counted; a revoked one ends the skill until the next assessment.
- 12 months from 15 March end on 15 March of the next year, which is the last valid day. If the month is shorter, it is the last day of that month.
- Practice is counted when a shift is confirmed or when the API reports it, and only if the person was qualified on that day. It keeps all skills of that station alive.
- Automatic staffing fills stations in the order of their priority. It keeps what is already planned and never uses exceptions or trainees. No other choice of the free people would fill more positions; moving somebody who is already planned might.
- A person is planned once a day. A shift that is confirmed can no longer be changed.
- Nobody can certify themselves or allow an exception for themselves. This works only if the user name is entered at the person.
- Reports for past months use today's people, stations and requirements, so they show the effect of training only.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8018 and enter the setup code printed in the terminal. Then name the shifts, add skills, stations and people, and certify them or import older records.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8018` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Overview | `/dashboard` | Viewer |
| Matrix | `/matrix` | Viewer |
| Shift plan | `/plan` | Viewer |
| People | `/operators` | Viewer |
| Stations | `/stations` | Viewer |
| Skills | `/skills` | Viewer |
| Renewals | `/renewals` | Viewer |
| Training | `/trainings` | Viewer |
| Reports | `/reports` | Viewer |
| Import | `/import` | Assessor |
| Rules | `/settings` | Assessor |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Viewer | see everything, export |
| Planner | also plan and confirm shifts, enter absences, plan trainings |
| Assessor | also certify, revoke, allow exceptions, manage people, skills, stations and rules |
| Administrator | also users, API tokens, audit trail, backup |

## Import

Paste lines from a spreadsheet under Import. Columns: personnel number, skill code, level, day of the assessment, assessor and, if wanted, the last valid day.

    number,skill,level,day,assessor,until
    102,TEST,3,2026-05-31,J. Krause
    103,TEST,3,2026-05-31,J. Krause,2027-05-31

## API

Create a token under API tokens. Reading needs a viewer token, practice a planner token, people an assessor token.

    TOKEN=...
    BASE=http://127.0.0.1:8018/api/v1

    # may this person work at this station today?
    curl "$BASE/clearance?operator=101&station=F1" -H "Authorization: Bearer $TOKEN"
    {"allowed":true,"exception":false,"missing":[],"operator":"101","reason":"Qualified.","station":"F1"}

    # who may work at a station today
    curl $BASE/stations/W1/operators -H "Authorization: Bearer $TOKEN"

    # the plan of a shift
    curl "$BASE/plan?day=2026-12-22&shift=Early" -H "Authorization: Bearer $TOKEN"

    # a person worked at a station; a repeated message changes nothing
    curl -X POST $BASE/practice -H "Authorization: Bearer $TOKEN" -d '{"operator":"101","station":"W1"}'

    # add or change a person from the HR system
    curl -X POST $BASE/operators -H "Authorization: Bearer $TOKEN" -d '{"number":"106","name":"Finn Berg","team":"C"}'

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/clearance` | Viewer |
| GET | `/api/v1/stations/{code}/operators` | Viewer |
| GET | `/api/v1/plan` | Viewer |
| POST | `/api/v1/practice` | Planner |
| POST | `/api/v1/operators` | Assessor |
<!-- /endpoints -->

## Limits

- The clearance answer is information. It is not a safety function and must not be the only thing that keeps people from a dangerous machine.
- The software does not know which licences, medical checks or intervals the law asks for. Set them per skill and check them with the authority or insurer responsible for your site.
- Working time, rest between days, wages and wishes are not checked. The plan only prevents two shifts on one day.
- Every signed-in user can see the skills and absences of everybody. Data about employees may need the agreement of a works council and a retention rule: people can be deactivated, but not erased.
- No reason is stored for an absence. Do not write health data into other fields.
- No email. Renewals and gaps are shown in the application and exported as CSV.
- Certificates are not stored as files, only their number or place.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
