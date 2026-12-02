# FareWeave

FareWeave is a small HTTP service for a synthetic bus network. It keeps raw vehicle taps, assigns them to scheduled runs, reconstructs paid and free-transfer legs, and posts cents owed to carriers. The checked-in service and its tests use synthetic data.

## Run

Go 1.23 or later is required. No third-party Go modules or external services are needed.

```sh
go build ./...
go test -count=1 ./...
go run ./cmd/fareweave -ledger var/demo.json -first-cycle 2026-01
```

With a fresh ledger, replay the example from another terminal using Python 3.

```sh
python3 samples/replay.py http://127.0.0.1:8080
```

The replay modifies and closes cycles in that ledger. Use a new path for each repetition. Restarting the server with the same path and first cycle restores its records.

## Operating desk

| Request | Effect |
| --- | --- |
| `GET /health` | Check service readiness. |
| `GET /catalog` | Read the alias history and current runs. |
| `PUT /catalog/aliases` | Publish a reader code → station mapping effective from a timestamp. Equal code and start replace that mapping. |
| `PUT /catalog/runs` | Publish or correct a run by ID. Run records carry a vehicle, route, carrier, inclusive time range and ordered unique stops. The stop list is the original station sequence; optional pattern fields express 跳站 (skipped stops) and 提前终到 (early terminal), see [Run patterns](#run-patterns-skipped-stops-and-early-termination). |
| `POST /taps` | Record one raw tap. New evidence returns 201, identical replay 200, and a competing payload with the same ID 409. |
| `GET /taps/{id}` | Read a raw tap together with current assignment or its issue. |
| `GET /journeys/{card}` | Reconstruct the card's journeys and list unresolved evidence. |
| `GET /cycles` | Read the next monthly cycle, closed months and ledger revision. |
| `GET /cycles/{cycle}/preview` | Calculate the next open month's changes without saving them. |
| `POST /cycles/{cycle}/close` | Post that month and store its receipt. Repeating a completed close returns its original receipt. |
| `GET /cycles/{cycle}` | Retrieve the immutable closed receipt. |
| `GET /cycles/{cycle}/reconciliation` | Compare frozen line items with cycle totals and read opening and closing balances. |

Requests use JSON. `samples/month-end.json` contains the exact method, path and payload for each step. Timestamps use RFC 3339. Money uses integer cents. Resolution follows the reader alias effective at the tap instant. Run start determines the operating date, using UTC+08:00 and a 04:00 cutoff. Unknown runs and bad assignments remain visible for future correction. Run corrections replace the current published version and replay raw taps while closed receipts stay fixed.

A positive boarding opens a new journey. A zero-paid boarding joins the current journey within 90 minutes of its first boarding when the previous leg has ended at the same station. Alights must be later than the corresponding boarding and farther along its run. For simultaneous records, alights sort before boards, then IDs sort lexically within each kind. A missing alight gives the leg one provisional station interval of weight. Aggregated carrier weights divide the first payment, with remaining cents going to the largest fractional remainders and carrier ID breaking ties.

During a month preview, eligible events come from that or an earlier operating month. The service subtracts cumulative frozen postings from the current target for each journey and carrier. A later month can carry positive and negative changes for an old journey, including a reversal when corrected evidence invalidates the original posting. The sample initially posts January's 500 cents entirely to Alder. The late alight lets Birch's February leg join that journey. February posts Alder −167 and Birch +167, producing cumulative balances of Alder 333 and Birch 167. March has no repeated adjustment.

## Run patterns: skipped stops and early termination

A run sheet's `stops` array is always the **original station sequence (原站序)**: every station on the route in order, including stations the run passes without stopping and stations past a short turn. The actually open service (实际开放区间) is described separately:

- `skip_stops`: station names the run passes but does not serve (跳站). Vouchers already recorded at these stations stay in the raw tap store.
- `terminal`: the last station the run serves when it terminates early (提前终到 / 短线). Stations later in `stops` are outside the open range. An empty `terminal` means the final `stops` entry.

The decoder also accepts the common desk spellings and folds them into the canonical fields on publish (the stored record mirrors every spelling): `skipped_stops`, `skipped`, `skip`, `skipped_stations`, `skip_stations`; `terminus`, `end_stop`, `early_end`, `early_terminal`, `early_terminus`, `terminate_at`. Explicit open lists `open_stops`, `served_stops` or `open` imply every other station inside the terminal prefix is skipped. `open_intervals` / `intervals` accept `{"from":"a","to":"b"}` (also `start`/`end`, `origin`/`destination`), the pair `["a","b"]`, or the text `"a-b"`; covered intervals extend the terminal and uncovered stations inside the prefix become skips. Unknown JSON keys whose name contains `skip` (or terminal/terminus) are scavenged with the same rules, so alternate vendor schemas are accepted without `DisallowUnknownFields` rejections. Every pattern endpoint must name a stop in `stops`, otherwise `PUT /catalog/runs` is rejected with 400.

Assignment classification reports the original-sequence index as `position` and one of two explicit issue codes for stops that cannot be used:

- `skipped_stop` — the station is on the sequence and in `skip_stops`; the assignment sets `open`, `boardable` and `boarding_allowed` to `false`, plus `closed: true` and `skipped: true`.
- `outside_open_range` — the station is after `terminal` in the original sequence; the same open markers are false with `closed: true` (and `skipped` stays false).

The raw tap is never deleted or rewritten: `GET /taps/{id}` returns the retained tap together with its current assignment and marker, and the card's journey issues list the tap ID and code. Rows carrying a pattern issue are excluded from leg pairing, so skipped or out-of-range stations can never be a board or alight endpoint; pairing follows the actually open intervals of the republished run.

Ride-segment weight is the **number of inter-station intervals (站间数) along the original sequence**: `alight.position - board.position`. Crossing a skipped station counts its intervals. For example stops `[north, quay, mill, junction, south]` with `skip_stops: ["mill"]` and `terminal: "junction"` pairs a north board (position 0) with a junction alight (position 3) at weight **3** (north→quay→mill→junction), even though only two served stops were crossed.

Because assignments and journey chains are rebuilt live from the stored raw taps on every read and every preview, republishing a run by the same ID immediately recomputes `GET /taps/{id}`, `GET /journeys/{card}` and `GET /cycles/{cycle}/preview`. If the correction makes a previously valid transfer invalid (for instance the transfer station becomes a skip), the recomputed chain drops the transfer leg and surfaces the affected vouchers as issues (`skipped_stop`, `unqualified_transfer`, `missing_board`, `missing_alight` as applicable). The next cycle's preview compares the recomputed clearing target against cumulative postings already frozen in closed receipts and emits reversal deltas (positive and negative per carrier) against the original origin cycle. Closed cycle receipts are byte-immutable and are never rewritten by a correction.

The on-disk file is owned by one server process. In that process requests read consistent snapshots and writes are serialized, then replace the ledger with a complete file. Keep the local files on the same filesystem and use the default loopback bind for the example. The built-in health endpoint and HTTP tests need no network beyond the optional replay against localhost.
