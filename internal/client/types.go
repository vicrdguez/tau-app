package client

// IDs for entries, conversations, and tasks are scoped to a project. Zero is absent.
type (
	ProjectID      string
	ConversationID uint64
	EntryID        uint64
	TaskID         uint64
	SubmissionID   uint64
	DecisionID     string
	SubjectID      string
	ChoiceID       string
	DeviceID       string
	CallID         string
	ExtensionID    string
	ModelID        string
	WriteID        string
	MetricName     string
	MetricSource   string
)

type ConvRef struct {
	Project ProjectID
	ID      ConversationID
}

type DecisionRef struct {
	Project ProjectID
	ID      DecisionID
}

// Stamp is a Unix millisecond time. Zero milliseconds is distinct from absent.
type Stamp struct {
	Millis  int64
	Present bool
}

type RunState string

const (
	UnknownRunState RunState = ""
	Idle            RunState = "idle"
	Running         RunState = "running"
	Failed          RunState = "failed"
	Stopped         RunState = "stopped"
)

type EntryKind uint8

const (
	Input EntryKind = iota + 1
	Agent
	Result
	Chrome
	Record
	Deferred // known position; the server did not send a body
)

type BlockKind uint8

const (
	TextBlock BlockKind = iota + 1
	ThinkingBlock
	ToolCallBlock
	ImageBlock
	ToolAddedBlock
	ToolRemovedBlock
)

type SelectionMode uint8

const (
	ProjectDefault SelectionMode = iota
	SelectionOnly
	SelectionChange
)

type SelectionKind string

const (
	Selected SelectionKind = "only"
	Added    SelectionKind = "add"
	Removed  SelectionKind = "remove"
)

type NoteScope uint8

const (
	WholeNote NoteScope = iota
	PassageNote
	// A requested range could not be mapped to the held basis. It is not a whole note.
	UnmappedNote
)

type ScalarKind uint8

const (
	MissingScalar ScalarKind = iota
	NullScalar
	StringScalar
	BoolScalar
	NumberScalar
)

// Scalar retains the type of an option or attribute; numbers use exact decimal text.
type Scalar struct {
	Kind   ScalarKind
	Text   string
	Bool   bool
	Number string
}

type MetricRange uint8

const (
	Hour1 MetricRange = iota + 1
	Hours24
	Days7
)

// Query identifies a metric read, including the time basis for its chart buckets.
type Query struct {
	Project       ProjectID
	Metric        MetricName
	Range         MetricRange
	OffsetMinutes int
}

// AttributeSet is the comparable identity of a sample's scalar attributes.
// Read the corresponding Attribute rows to inspect its values.
type AttributeSet struct{ key string }

type LinkState uint8

const (
	Connecting LinkState = iota
	LiveLink
	Retrying
	Offline
	Revoked
)

// Slot is one of the two places that can hold an open conversation stream.
type Slot uint8

const (
	Stage Slot = iota
	Peek
)
