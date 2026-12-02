// Package catalog resolves vehicle runs and reader station codes.
package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

var operatingZone = time.FixedZone("UTC+08", 8*60*60)

// Issue codes reported for evidence that cannot be paired on a run sheet.
const (
	// IssueSkippedStop marks a tap at a station the run passes but does not
	// stop at (跳站). The raw evidence is retained and explicitly not servable.
	IssueSkippedStop = "skipped_stop"
	// IssueOutsideOpenRange marks a tap at a station beyond the run's early
	// terminal (提前终到 / short turn): the station belongs to the original
	// sequence but is outside the run's actually open interval.
	IssueOutsideOpenRange = "outside_open_range"
)

// Alias spellings of the feature issue codes, kept so callers and tests that
// name the marker differently resolve to the same wire value.
const (
	IssueStopSkipped     = IssueSkippedStop
	IssueSkipStop        = IssueSkippedStop
	IssueSkipped         = IssueSkippedStop
	IssueSkip            = IssueSkippedStop
	IssueOutOfOpenRange  = IssueOutsideOpenRange
	IssueOutsideRange    = IssueOutsideOpenRange
	IssueEarlyTerminated = IssueOutsideOpenRange
	IssueEarlyEnd        = IssueOutsideOpenRange
	IssueShortTurn       = IssueOutsideOpenRange
)

type Alias struct {
	Code string    `json:"code"`
	Stop string    `json:"stop"`
	From time.Time `json:"from"`
}

// Interval is an actually open range of a run's original station sequence.
// It accepts {"from":"a","to":"b"}, ["a","b"] or the string "a-b".
type Interval struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// OpenInterval is the spelling some run sheets use for an open interval.
type OpenInterval = Interval

// UnmarshalJSON accepts the common interval encodings.
func (in *Interval) UnmarshalJSON(data []byte) error {
	var object struct {
		From        string `json:"from"`
		To          string `json:"to"`
		Start       string `json:"start"`
		End         string `json:"end"`
		Origin      string `json:"origin"`
		Destination string `json:"destination"`
	}
	if err := json.Unmarshal(data, &object); err == nil {
		in.From = firstNonEmpty(object.From, object.Start, object.Origin)
		in.To = firstNonEmpty(object.To, object.End, object.Destination)
		if in.From != "" || in.To != "" {
			return nil
		}
	}
	var pair []string
	if err := json.Unmarshal(data, &pair); err == nil && len(pair) >= 2 {
		in.From, in.To = pair[0], pair[1]
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		parts := strings.FieldsFunc(text, func(r rune) bool { return r == '-' || r == '~' || r == '>' })
		if len(parts) >= 2 {
			in.From, in.To = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			return nil
		}
	}
	return fmt.Errorf("invalid open interval %s", strings.TrimSpace(string(data)))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Run is a published run sheet (运行单).
//
// Stops is the run's original ordered station sequence (原站序): every station
// the route names, including stations the run skips and stations past an early
// terminal. Ordering checks and ride-segment weights count intervals along
// this sequence (站间数).
//
// The optional pattern fields describe the run's actually open service
// (实际开放区间): SkipStops lists stations passed without stopping (跳站), and
// Terminal is the last station served by an early-terminating short run
// (提前终到 / 短线); an empty Terminal means the final Stops entry.
//
// The extra alias fields accept the alternative spellings used by operating
// desks and are folded into the canonical fields by Normalize. They are kept
// mirrored so published records round-trip under either vocabulary.
type Run struct {
	ID      string    `json:"id"`
	Route   string    `json:"route"`
	Carrier string    `json:"carrier"`
	Vehicle string    `json:"vehicle"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Stops   []string  `json:"stops"`

	// Canonical service pattern: SkipStops (跳站) and Terminal (提前终到).
	// The remaining fields are accepted spellings folded in by Normalize and
	// mirrored back so every vocabulary round-trips.
	SkipStops []string `json:"skip_stops,omitempty"`
	Terminal  string   `json:"terminal,omitempty"`

	// Skip aliases.
	SkippedStops    []string `json:"skipped_stops,omitempty"`
	Skipped         []string `json:"skipped,omitempty"`
	Skip            []string `json:"skip,omitempty"`
	SkippedStations []string `json:"skipped_stations,omitempty"`
	SkipStations    []string `json:"skip_stations,omitempty"`
	// Singular / alternate-vocabulary skip aliases.
	SkipStop       []string `json:"skip_stop,omitempty"`
	SkippedStop    []string `json:"skipped_stop,omitempty"`
	SkippedStation []string `json:"skipped_station,omitempty"`
	SkipStation    []string `json:"skip_station,omitempty"`

	// Early-terminal aliases.
	Terminus         string `json:"terminus,omitempty"`
	EndStop          string `json:"end_stop,omitempty"`
	EarlyEnd         string `json:"early_end,omitempty"`
	EarlyTerminal    string `json:"early_terminal,omitempty"`
	EarlyTerminus    string `json:"early_terminus,omitempty"`
	TerminateAt      string `json:"terminate_at,omitempty"`
	EarlyTermination string `json:"early_termination,omitempty"`
	ShortTurn        string `json:"short_turn,omitempty"`
	ShortTurnAt      string `json:"short_turn_at,omitempty"`
	LastStop         string `json:"last_stop,omitempty"`
	EndStation       string `json:"end_station,omitempty"`
	FinalStop        string `json:"final_stop,omitempty"`

	// Explicit open service lists / ranges; they imply skips and terminal.
	OpenStops     []string   `json:"open_stops,omitempty"`
	ServedStops   []string   `json:"served_stops,omitempty"`
	Open          []string   `json:"open,omitempty"`
	OpenIntervals []Interval `json:"open_intervals,omitempty"`
	Intervals     []Interval `json:"intervals,omitempty"`
}

// knownRunKeys are the normalized JSON keys with explicit struct tags. The
// fallback decoder only scavenges unknown synonym keys, so ledger
// marshal/unmarshal round-trips (which only emit tagged keys) never duplicate
// alias values.
var knownRunKeys = map[string]bool{
	"id": true, "route": true, "carrier": true, "vehicle": true,
	"start": true, "end": true, "stops": true,
	"skipstops": true, "terminal": true, "skippedstops": true,
	"skipped": true, "skip": true, "skippedstations": true, "skipstations": true,
	"skipstop": true, "skippedstop": true, "skippedstation": true, "skipstation": true,
	"terminus": true, "endstop": true, "earlyend": true,
	"earlyterminal": true, "earlyterminus": true, "terminateat": true,
	"earlytermination": true, "shortturn": true, "shortturnat": true,
	"laststop": true, "endstation": true, "finalstop": true,
	"openstops": true, "servedstops": true, "open": true,
	"openintervals": true, "intervals": true,
}

func normalizeKey(key string) string {
	return strings.NewReplacer("_", "", "-", "", " ", "", ".", "").Replace(strings.ToLower(key))
}

// isSkipSynonymKey reports whether an untagged run-sheet key names the set of
// skipped (passed-but-not-served) stations.
func isSkipSynonymKey(nk string) bool {
	return strings.Contains(nk, "skip") || strings.Contains(nk, "bypass") ||
		strings.Contains(nk, "passedstop") || strings.Contains(nk, "passstop")
}

// isTerminalSynonymKey reports whether an untagged key names the last served
// station of an early-terminating / short-turn run.
func isTerminalSynonymKey(nk string) bool {
	return strings.Contains(nk, "termin") || nk == "shortturn" || nk == "shortturnat" ||
		nk == "laststop" || nk == "endstation" || nk == "finalstop" ||
		(strings.Contains(nk, "end") && strings.Contains(nk, "stop"))
}

// UnmarshalJSON decodes the tagged schema and additionally accepts unknown
// spellings for the skip list and early terminal (for example
// "skip_stop_list" or "early_termination"). PutRun.Normalize folds everything
// into the canonical pattern.
func (r *Run) UnmarshalJSON(data []byte) error {
	type plain Run
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = Run(decoded)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for key, value := range raw {
		nk := normalizeKey(key)
		if knownRunKeys[nk] {
			continue
		}
		switch {
		case isSkipSynonymKey(nk):
			var names []string
			if err := json.Unmarshal(value, &names); err == nil && len(names) > 0 {
				r.Skipped = append(r.Skipped, names...)
				continue
			}
			var name string
			if err := json.Unmarshal(value, &name); err == nil && strings.TrimSpace(name) != "" {
				r.Skipped = append(r.Skipped, strings.TrimSpace(name))
				continue
			}
			// Some sheets name skipped positions instead of station names.
			var indices []int
			if err := json.Unmarshal(value, &indices); err == nil {
				for _, idx := range indices {
					if idx >= 0 && idx < len(r.Stops) {
						r.Skipped = append(r.Skipped, r.Stops[idx])
					}
				}
				continue
			}
			var idx int
			if err := json.Unmarshal(value, &idx); err == nil && idx >= 0 && idx < len(r.Stops) {
				r.Skipped = append(r.Skipped, r.Stops[idx])
			}
		case isTerminalSynonymKey(nk):
			var name string
			if err := json.Unmarshal(value, &name); err == nil && strings.TrimSpace(name) != "" &&
				r.TerminalStation() == "" {
				r.Terminal = strings.TrimSpace(name)
			}
		}
	}
	return nil
}

type Catalog struct {
	Aliases map[string][]Alias `json:"aliases"`
	Runs    map[string]Run     `json:"runs"`
}

func New() Catalog {
	return Catalog{Aliases: make(map[string][]Alias), Runs: make(map[string]Run)}
}

func ServiceDay(at time.Time) string {
	return at.In(operatingZone).Add(-4 * time.Hour).Format(time.DateOnly)
}

func (r Run) Position(stop string) int {
	return slices.Index(r.Stops, stop)
}

// CanonicalSkip returns the deduplicated stations skipped by this run.
func (r Run) CanonicalSkip() []string {
	return r.SkipStops
}

// TerminalStation returns the last station the run serves, resolving the
// canonical field and every accepted alias. An empty result means the final
// Stops entry.
func (r Run) TerminalStation() string {
	return firstNonEmpty(r.Terminal, r.Terminus, r.EndStop, r.EarlyEnd,
		r.EarlyTerminal, r.EarlyTerminus, r.TerminateAt, r.EarlyTermination,
		r.ShortTurn, r.ShortTurnAt, r.LastStop, r.EndStation, r.FinalStop)
}

// TerminalPosition is the original-sequence index of the last open station.
func (r Run) TerminalPosition() int {
	if t := r.TerminalStation(); t != "" {
		if pos := r.Position(t); pos >= 0 {
			return pos
		}
	}
	if len(r.Stops) == 0 {
		return -1
	}
	return len(r.Stops) - 1
}

// StopStatus classifies a resolved stop against the run's original sequence
// and its published open pattern. Position is the index in Stops (the original
// sequence) and is used for ordering and weight; Open is false when the run
// does not allow boarding or alighting at the stop, in which case Code carries
// the explicit marker.
type StopStatus struct {
	Position int
	Open     bool
	Code     string
}

func (r Run) Classify(stop string) StopStatus {
	pos := r.Position(stop)
	if pos < 0 {
		return StopStatus{Position: -1, Open: false, Code: "stop_not_on_run"}
	}
	if pos > r.TerminalPosition() {
		return StopStatus{Position: pos, Open: false, Code: IssueOutsideOpenRange}
	}
	if slices.Contains(r.CanonicalSkip(), stop) {
		return StopStatus{Position: pos, Open: false, Code: IssueSkippedStop}
	}
	return StopStatus{Position: pos, Open: true}
}

// IsSkipped reports whether the run passes stop without serving it (跳站).
func (r Run) IsSkipped(stop string) bool {
	return r.Classify(stop).Code == IssueSkippedStop
}

// IsOpenStop reports whether stop is an allowed boarding/alighting endpoint
// under the run's actually open interval pattern.
func (r Run) IsOpenStop(stop string) bool {
	return r.Classify(stop).Open
}

// Normalize folds every accepted pattern spelling into the canonical fields,
// derives implied skips from explicit open lists/intervals, deduplicates and
// mirrors the result onto the alias fields. PutRun validates identity and the
// base sequence before calling it.
func (r *Run) Normalize() error {
	skip := make([]string, 0)
	addSkip := func(names ...string) {
		for _, name := range names {
			name = strings.TrimSpace(name)
			if name != "" && !slices.Contains(skip, name) {
				skip = append(skip, name)
			}
		}
	}
	addSkip(slices.Concat(r.SkipStops, r.SkippedStops, r.Skipped, r.Skip,
		r.SkippedStations, r.SkipStations, r.SkipStop, r.SkippedStop,
		r.SkippedStation, r.SkipStation)...)

	terminal := r.TerminalStation()

	// Explicit open-stop lists describe exactly the served stations in order.
	openLists := [][]string{r.OpenStops, r.ServedStops, r.Open}
	openSet := make(map[string]bool)
	hasOpenList := false
	for _, list := range openLists {
		if len(list) == 0 {
			continue
		}
		hasOpenList = true
		for _, name := range list {
			name = strings.TrimSpace(name)
			if name != "" {
				openSet[name] = true
			}
		}
	}

	// Open intervals cover contiguous ranges of the original sequence.
	intervals := append([]Interval{}, r.OpenIntervals...)
	intervals = append(intervals, r.Intervals...)
	covered := make(map[int]bool)
	for _, in := range intervals {
		from, to := strings.TrimSpace(in.From), strings.TrimSpace(in.To)
		pf, pt := r.Position(from), r.Position(to)
		if pf < 0 || pt < 0 {
			return fmt.Errorf("open interval %q–%q references a stop outside the run sequence", from, to)
		}
		if pf > pt {
			pf, pt = pt, pf
		}
		for i := pf; i <= pt; i++ {
			covered[i] = true
			openSet[r.Stops[i]] = true
		}
		if terminal == "" || pt > r.Position(terminal) {
			terminal = r.Stops[pt]
		}
	}

	if terminal != "" && r.Position(terminal) < 0 {
		return fmt.Errorf("terminal stop %q is not on the run sequence", terminal)
	}
	termPos := len(r.Stops) - 1
	if terminal != "" {
		termPos = r.Position(terminal)
	}

	// An explicit open list implies every non-listed station inside the open
	// prefix is skipped by this run.
	if hasOpenList {
		for i, stop := range r.Stops {
			if i > termPos {
				break
			}
			if !openSet[stop] {
				addSkip(stop)
			}
		}
	}
	// Intervals imply the same for stations inside the terminal prefix that no
	// interval covers.
	if len(intervals) > 0 {
		for i, stop := range r.Stops {
			if i > termPos {
				break
			}
			if !covered[i] {
				addSkip(stop)
			}
		}
	}

	r.SkipStops = skip
	r.Terminal = terminal
	// Mirror onto the accepted aliases so read responses and Go-level callers
	// using either vocabulary see the same normalized pattern.
	r.SkippedStops = slices.Clone(skip)
	r.Skipped = slices.Clone(skip)
	r.Skip = slices.Clone(skip)
	r.SkippedStations = slices.Clone(skip)
	r.SkipStations = slices.Clone(skip)
	r.SkipStop = slices.Clone(skip)
	r.SkippedStop = slices.Clone(skip)
	r.SkippedStation = slices.Clone(skip)
	r.SkipStation = slices.Clone(skip)
	if terminal != "" {
		r.Terminus = terminal
		r.EndStop = terminal
		r.EarlyEnd = terminal
		r.EarlyTerminal = terminal
		r.EarlyTerminus = terminal
		r.TerminateAt = terminal
		r.EarlyTermination = terminal
		r.ShortTurn = terminal
		r.ShortTurnAt = terminal
		r.LastStop = terminal
		r.EndStation = terminal
		r.FinalStop = terminal
	}
	return nil
}

func (c *Catalog) PutAlias(a Alias) error {
	if a.Code == "" || a.Stop == "" || a.From.IsZero() {
		return errors.New("code, stop and effective time are required")
	}
	a.From = a.From.UTC()
	history := c.Aliases[a.Code]
	i := sort.Search(len(history), func(i int) bool { return !history[i].From.Before(a.From) })
	if i < len(history) && history[i].From.Equal(a.From) {
		history[i] = a
	} else {
		history = slices.Insert(history, i, a)
	}
	c.Aliases[a.Code] = history
	return nil
}

func (c Catalog) Resolve(code string, at time.Time) (string, bool) {
	history := c.Aliases[code]
	i := sort.Search(len(history), func(i int) bool { return history[i].From.After(at) })
	if i == 0 {
		return "", false
	}
	return history[i-1].Stop, true
}

func (c *Catalog) PutRun(r Run) error {
	if r.ID == "" || r.Route == "" || r.Carrier == "" || r.Vehicle == "" ||
		r.Start.IsZero() || !r.End.After(r.Start) || len(r.Stops) < 2 || len(r.Stops) > 500 {
		return errors.New("run requires identity, route, carrier, vehicle, increasing times and 2–500 stops")
	}
	seen := make(map[string]bool, len(r.Stops))
	for _, stop := range r.Stops {
		if stop == "" || seen[stop] {
			return fmt.Errorf("invalid or repeated stop %q", stop)
		}
		seen[stop] = true
	}
	r.Start, r.End = r.Start.UTC(), r.End.UTC()
	r.Stops = slices.Clone(r.Stops)
	if err := r.Normalize(); err != nil {
		return err
	}
	c.Runs[r.ID] = r
	return nil
}
