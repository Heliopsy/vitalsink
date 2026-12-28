// Package ingest stores what sources send: first the unchanged original, then the
// readings and sessions a parser finds in it.
package ingest

import (
	"encoding/json"
	"time"
)

// Message is one upload or one fetched answer, exactly as it came.
type Message struct {
	Adapter  string
	Kind     string // which of the adapter's formats the body has
	DeviceID string // the credential that sent it, empty when there is none
	Subject  string // what was asked for, such as a day, if we fetched it
	Body     []byte

	// ReceivedAt is set by Receive. A parser may use it as the version of data that has
	// none, because it stays the same in a replay. The current time does not.
	ReceivedAt time.Time

	id string
}

// Parser turns the messages of one adapter into the common format.
type Parser struct {
	// Version is stored with each message, to find those an older parser handled.
	Version string
	// Parse must return the same batch for the same message every time. An error means that
	// the whole message is unusable. It may name a position, but never a value.
	Parse func(Message) (Batch, error)
	// Reread is for a new version that takes more from old originals.
	Reread Reread
}

// Batch is what every adapter maps its messages into.
type Batch struct {
	Readings  []Reading
	Sessions  []Session
	Deletions []Deletion
	Snapshots []Snapshot
	Unknown   map[string]int // types the parser does not know, and how often they occurred
}

// Source is where data comes from. Device and App are empty when unknown.
type Source struct{ Provider, Device, App string }

// Record is the unit in which a source changes and deletes data. It can hold many
// readings, and arrive in several parts that have the same version.
type Record struct {
	Source Source
	// ID stays the same when the source changes the record. A source that reports
	// deletions must not use an id twice within its provider.
	ID string
	// Version is when the source last changed the record.
	Version time.Time
}

// Reading is one value. Start and End are the same for a value measured at a moment.
type Reading struct {
	Record
	Metric        string // a name from the metric table
	Unit          string // the unit of Value, converted when it is stored
	Value         float64
	Start, End    time.Time
	OffsetMinutes *int // local time minus UTC, nil when the source does not say
}

// Session is one sleep or workout.
type Session struct {
	Record
	Kind          string // Sleep or Workout
	Activity      string
	Start, End    time.Time
	OffsetMinutes *int
	Details       json.RawMessage // an object with route, workout curve and totals
	Stages        []Stage
}

// Kinds of sessions.
const (
	Sleep   = "sleep"
	Workout = "workout"
)

// Stage is one part of a sleep session.
type Stage struct {
	Name       string
	Start, End time.Time
}

// Names of sleep stages. The summaries count Sleeping, Light, Deep and REM as sleep.
const (
	Awake        = "awake"
	AwakeInBed   = "awake_in_bed"
	OutOfBed     = "out_of_bed"
	InBed        = "in_bed"
	UnknownStage = "unknown"
	Sleeping     = "sleeping"
	Light        = "light"
	Deep         = "deep"
	REM          = "rem"
)

// Deletion hides a record. Phones report nothing but its id.
type Deletion struct{ Provider, RecordID string }

// Snapshot says that the batch holds every session of one source in a period. Older ones
// that lie fully inside and that the batch does not repeat get deleted. It is for sources that start again with new
// record ids and cannot name the old ones.
type Snapshot struct {
	Source     Source
	Kind       string // Sleep or Workout
	Start, End time.Time
	Version    time.Time // the version of the sessions in the batch
}

// Result says what became of the items of a stored and parsed message.
// Everything that is not listed was accepted.
type Result struct {
	// Found counts the valid readings and sessions, New those that were not known before.
	Found, New int
	Rejected   []Rejection
	Unknown    map[string]int
	// Expired counts readings of days that retention has deleted. They are not stored, and
	// sending them again does not help.
	Expired int
	// Outdated are records that were left out because a newer version or a deletion is known.
	Outdated []string
}

// Rejection is one item that was left out because it cannot be right.
type Rejection struct{ RecordID, Reason string }
