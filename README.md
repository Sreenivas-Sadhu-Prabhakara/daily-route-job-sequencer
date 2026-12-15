# Daily Route &amp; Job Sequencer

A free, single-binary tool that puts a small service firm's day on one board: who is going where, in what order, and what each customer has been told to expect — with the assumptions behind every arrival time written next to it.

It runs on your own machine, serves a small web interface from the binary itself, and stores everything in one local JSON file.

**It is not a routing engine, and it never pretends to be one.** It has no map, no address lookup, no coordinates and no network access of any kind. Every travel time in it is a figure *you* typed in for a pair of localities you know. Every arrival time it shows is arithmetic on those figures plus your own estimate of how long each call takes. Nothing here was measured.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free, open-source software for micro and small businesses.

## What it does

A dispatcher with five technicians and thirty calls does four things badly on the phone, and this tool does each of them visibly instead.

- **It suggests an order.** Group your city into localities, tell it roughly how long it takes to get between them, and it lays each technician's calls out in an order that respects the windows you promised. Under every call it tells you **why that call is there** — which window closes first, which hop it used and whose estimate that is, where the waiting time came from. Disagree with it and pin a call to a position of your own.
- **It fails loudly.** A call that cannot be fitted is never quietly moved to the afternoon or dropped off the sheet. It appears in red above the plan, named, with the thing that stopped it: the window closed at 11:00 and the first free moment is 11:40; the call needs 90 minutes and its window is 60 wide; your technician is on shift to 17:00 and this would run to 17:50; **there is no travel estimate for that pair of localities and this tool will not guess one.**
- **It treats an arrival time as a promise.** It writes the message, labels it an estimate, shows the assumptions behind it, and hands you a WhatsApp or SMS link to tap on your own phone. It cannot send anything and it never shows as sent what you did not send. When a call overruns, every promise behind it is recalculated and the ones that have gone stale are flagged with the reason — *"Bina was told 11:10–11:40, the plan now says 11:45–12:15, 35 min later (Anand ran 35 min over). Write to her again."*
- **It corrects your own estimates.** Technicians press start and stop; those captured times are the only facts on the board. The tool shows, per service type, what the work actually took against what you estimated, and tells you plainly when to raise a figure.

### The order it suggests, and what it is not

Ordering calls across a city with promised arrival windows is the **vehicle routing problem with time windows**. It is NP-hard: nobody computes the true best order for twenty calls on a laptop in a morning, and a tool that said "optimal" would be lying to you — worse, it would invite you to stop thinking about a sequence you know more about than it does.

So this is the rule it uses, and it says so on every screen:

> **whichever call's window closes first, nearest locality breaking the tie**

That is the rule a good dispatcher uses on paper. It is a suggestion, it shows its working, and you override it whenever you like.

## Who it's for

Service firms with roughly **3 to 20 field technicians** in India and the Philippines: AC and refrigeration, appliance repair, plumbing, electrical, pest control, water purifiers, inverter and solar maintenance, lift servicing, aircon cleaning. The firms where the dispatcher is also the owner, the phone is also the booking system, and nobody is going to buy fleet software.

## The rules it implements

There is no statute behind any of this. The figures are yours; these are the tool's own conventions, every one of them visible and changeable.

| Rule | Where it comes from | Yours to change? |
| --- | --- | --- |
| Travel time between two localities | **A figure you typed in**, with your name on it and the date you entered it. Never measured, never interpolated, never defaulted. | Yes — People & localities |
| Travel inside one locality | That locality's own within-locality figure, which you set. **A locality with no figure makes its calls unsequenceable and says so.** | Yes — per locality |
| An estimate entered one way round | Used in the opposite direction too, labelled "used in reverse". Enter the reverse separately and the exact figure wins. | Yes — enter both directions |
| How long a call takes | The service type's estimate, which you set and the start/stop capture checks against. | Yes — per service type |
| Order of calls | Whichever call's window closes first; nearest locality breaks the tie. A call you pin by hand is taken in your order and never shuffled around. | Yes — pin any call |
| Wrap-up between calls | A flat allowance after every call for paperwork, loading and signing off. Default 10 min, none before the first call of the day. | Yes — Settings |
| Arrival window given to the customer | The estimated start, **rounded down to the nearest 5 minutes**, through that plus your window width. Rounding down can only widen the promise, never narrow it. Default width 30 min. | Yes — Settings |
| When a promise is called stale | Once the recalculated arrival moves more than your tolerance from what the customer was told. Default 15 min. | Yes — Settings |
| Shifts | One calendar day. A shift that crosses midnight is refused rather than scheduled into negative time. | No |

## Install &amp; run

One binary, nothing outside the Go standard library. With Go 1.25 or later:

```sh
# build it once, then run the binary anywhere
go build -o daily-route-job-sequencer .
./daily-route-job-sequencer

# or run it straight from the source directory
go run .

# choose a different port or data file
./daily-route-job-sequencer -addr 127.0.0.1:8336 -data ~/dispatch.json

# run the tests
go test ./...
```

Then open `http://127.0.0.1:8080/`. It binds to the loopback address, so it is not reachable from your network unless you deliberately change `-addr`.

Start under **People &amp; localities**: describe your city as four or five localities, give each one a within-locality hop time, enter the drive times between the pairs you actually use, then add your technicians and your service types. Then put the day's calls on under **Calls**.

## What it stores, and who can read it

One JSON file at the path given by `-data`, printed when the tool starts and shown in the interface.

It holds **personal data**: your customers' names, addresses and telephone numbers, and your technicians' names and telephone numbers. Be clear about who that is readable by:

- The file is written with **owner-only permissions (0600)**. On an ordinary machine that means **the user account that runs the tool**, and the system administrator or anybody with `root`.
- Anybody with physical access to an unlocked machine, or to an unencrypted backup of it, can read it. If the machine is shared, give the dispatcher their own account.
- **Anybody who can reach the port the tool listens on** can read everything through the interface — there are no accounts and no password. It binds to `127.0.0.1` for exactly that reason. Do not move it to `0.0.0.0` on an office network.
- Nobody else. The tool makes **no outbound network request of any kind**: no telemetry, no analytics, no update check, no map tiles, no geocoding, no messaging gateway, no third-party script or font.

The exported day sheet (`day-plan.csv`) contains the same personal data, because a technician's sheet needs the customer's name and number. Its filename carries no customer, job or technician identifier.

Back it up by copying that one file. Delete it to delete everything.

## Scope and accuracy — what it does NOT do

- **It does not know where anywhere is.** No map, no geocoder, no coordinates, no addresses it understands. The address field is a note to a human. Localities are whatever groupings you say they are.
- **It does not measure drive times and cannot.** Every travel figure is yours. If traffic changes, your figures are wrong until you change them, and the tool has no way of noticing.
- **It never claims an optimal route.** See above. The order is a suggestion from one rule, shown under every call.
- **It does not send messages.** It prepares them and gives you a link. "Prepared" and "sent" are separate states and it will not mark the second for you.
- **It does not match skills to calls.** The skills field is a note for you to read.
- **It does not assume a missing travel estimate is a short drive.** This is the behaviour most likely to surprise you and it is deliberate: an unestimated pair of localities blocks the calls that need it and is listed for you to fill in. A guessed number that looks authoritative is worse than a gap you can see.
- **It does not handle shifts across midnight**, multiple days on one board, or vehicle capacity.
- **It is not a statutory record.** The captured start and stop times are the facts it holds, but it is a working board, not a wages or attendance register: a start or a stop can only be captured once, and a mistyped time is corrected through the edit form, visibly.
- **It does not know whether a technician actually went.** It knows what somebody pressed.

## Licence

MIT. See [LICENSE](LICENSE).
