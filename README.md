# Fixture and Jig Register

Finds the fixture for a part and operation, says whether it may be used today, and keeps its checks,
wear, care and repairs.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data. It has not been used in production and not been
connected to a real machine: try it with your own data first.

## Features

- **Find a fixture** by part number, revision and operation. Each match shows its place and, if it must not be used, why.
- **Hand-out and return** with machine, job and planned cycles. A fixture that is on hold, overdue, or not assigned to the operation is refused, and so is a job that would run past the next check.
- **Checks** with measured and visual points. One finding outside its limits puts the fixture on hold and orders a repair.
- **Check intervals** by months, by cycles or both. A check can be postponed once, within limits that you set.
- **Parts in doubt**: a failed check lists the jobs that ran in the fixture since its last pass.
- **Wear forecast** for each measured point: change per 1,000 cycles and the counter reading at which the limit is reached.
- **Repairs and modifications** with time and cost. Whatever was done, the fixture needs a passed check before it is used again. A modification gives it a new revision.
- **Care tasks**, such as greasing or changing a pin, by days or cycles.
- **Dashboard** with operations that have no usable fixture and fixtures that are producing although their check is due.
- **Customer property**: owner and owner's number, and a stocktake that lists what nobody has seen for a long time.
- **Reports** with use, failed checks, time on the bench and repair cost per 1,000 cycles, and CSV export of all lists.
- **JSON API** to look up fixtures and to count cycles from a machine.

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

Open http://127.0.0.1:8022. On the first start, the console prints a setup code for creating the
administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8022` | Address to listen on. Use `0.0.0.0:8022` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the database |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

## Set up

1. Open the settings: hourly rate of the toolroom, warning times, longest extension, weight for the lifting notice.
2. Add a fixture with its place, check interval and the cycles it has already done.
3. Assign it to part numbers and operations. An empty part revision means all revisions.
4. Add check points with their wear limits, as absolute sizes.
5. Record the first check. A pass releases the fixture.

## States

| State | Meaning | Way out |
| --- | --- | --- |
| On hold | new, failed, damaged, repaired or found again | passed check |
| In the store | may be handed out while its check is valid | hand-out |
| In use | at a machine | return |
| In repair | on the bench | finish or cancel the repair, then a passed check |
| Missing | not found, also from a machine | found again, then a passed check |
| Retired | out of service, history is kept | back in service, then a passed check |

## Rules and formulas

- One cycle is one clamping, however many parts the fixture holds.
- Next check = last pass + months, and counter at the last pass + cycles, whichever comes first. The date is still a valid day. A counter that has reached the limit is not.
- A month interval that starts on the 31st ends on the last day of a shorter month.
- Tolerance used = distance from the middle ÷ half the tolerance × 100.
- Wear is a straight line by least squares through at least three checks at different counter readings since the last finished repair. It is an estimate.
- Cycles sent by a machine are counted even beyond the limit, because the parts were made. The dashboard then shows the fixture.
- A return as "worn" orders a repair that does not block. A return as "damaged" orders one that does.
- Results keep the limits of their day. Later changes of a check point do not rewrite them.
- Repair cost = minutes ÷ 60 × hourly rate on the day the work was finished + material.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Find a fixture | `/find` | Viewer |
| Register | `/fixtures` | Viewer |
| In use | `/loans` | Viewer |
| Due list | `/due` | Viewer |
| Checks | `/checks` | Viewer |
| Repairs | `/repairs` | Viewer |
| Stocktake | `/stocktake` | Viewer |
| Reports | `/reports` | Viewer |
| Settings | `/settings` | Toolroom lead |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | Find fixtures and read everything |
| Setter or store keeper | Also hand out, take back, check, order and carry out repairs, do care tasks and the stocktake |
| Toolroom lead | Also add and change fixtures, assignments, check points and tasks, postpone checks, cancel repairs, change states and settings |
| Administrator | Also manage users, API tokens, the audit trail and backups |

## API

An administrator creates tokens under "API tokens". Counting cycles needs the role setter, adding fixtures the role toolroom lead.

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8022/api/v1/find?part=BR-200&rev=B&op=20"
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8022/api/v1/fixtures/FX-100
    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8022/api/v1/fixtures?due=overdue"

    curl -X POST http://127.0.0.1:8022/api/v1/cycles -H "Authorization: Bearer TOKEN" \
      -d '{"fixture":"FX-100","cycles":25,"ref":"vmc1-000881"}'

    curl -X POST http://127.0.0.1:8022/api/v1/fixtures -H "Authorization: Bearer TOKEN" \
      -d '{"number":"FX-101","name":"Cover fixture","kind":"Machining fixture","place":"R1-4","every_months":12,"every_cycles":5000,"cycles":1200}'

Cycles are added to the use that is open, so the fixture must have been handed out. Send a unique `ref`:
the same `ref` is answered with 200 and not counted again. `usable` tells whether a fixture can be handed
out now, and `reasons` why not. While it is in use, `usable` is false. A refused request answers 422
with an `error` text.

`kind` is one of: Machining fixture, Drill jig, Welding fixture, Assembly jig, Checking fixture, Press
nest, Chuck or jaws, Gripper, Other.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/fixtures` | Viewer |
| GET | `/api/v1/fixtures/{number}` | Viewer |
| POST | `/api/v1/fixtures` | Toolroom lead |
| GET | `/api/v1/find` | Viewer |
| POST | `/api/v1/cycles` | Setter or store keeper |
<!-- /endpoints -->

## Limits

- This is a register, not a safety function. It does not stop a machine, and the lifting notice does not replace a risk assessment. The weight for that notice is an example: set your own.
- No machine driver is included. Something on your side has to send the cycles to the API, or people enter them.
- No drawings, photos or documents are stored, only their numbers. No labels are printed and no barcodes are read.
- Gauges are named in a check, but their calibration is not managed.
- Several identical fixtures are several entries, each with its own number.
- Spare parts of fixtures are not kept in stock. Material is entered as an amount in one currency, which is not named.
- A recorded check, return or repair cannot be edited. Record a new one.
- No emails are sent. The due list and the dashboard show what is due.
- One server process per data folder. The database is held in memory, so it suits one plant rather than a whole group.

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
