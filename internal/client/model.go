// Package client holds the domain values for one paired server.
package client

// Model is the read snapshot. Its slices (including slices inside Conv, Project
// and Series) are immutable once published. A writer must replace a changed
// slice, not edit, append into, sort, or delete from its old backing array:
// store selectors can retain that array for their next equality check.
type Model struct {
	Link             Link
	Projects         []Project
	ProjectsAt       Stamp
	ProjectsFailed   bool // non-auth failure since the last successful projects read
	Inbox            []Decision
	InboxAt          Stamp
	Conversations    []ConvRow
	Open             []Conv
	Outbox           []Pending
	WriteFailure     WriteFailure
	WriteProblems    []WriteProblem
	Metrics          []Series
	Notices          []Notice
	Labels           []Label
	Authorization    Refusal // unauthorized is not proof of revocation
	HandshakeAt      Stamp
	Capabilities     Capabilities
	ServerChat       ServerChat
	TelemetryAt      Stamp
	TelemetryRefusal Refusal

	// Reducer bookkeeping. Like the visible rows, these slices are replaced on change.
	session       sessionState
	streams       []streamState
	reads         []readTask
	gaps          []gapRead
	homeModels    []homeModel
	activity      activityState
	activityHints []activityHint
	eventWatches  []eventWatch

	writeDevice    DeviceID
	bindExtensions []bindConflictExtension

	// Decision detail is cached separately from the inbox's liveness snapshot.
	Decisions        []Decision
	Choices          []Choice
	Notes            []Note
	Extensions       []Extension
	ExtensionsAt     Stamp
	Models           []ModelInfo
	ModelsAt         Stamp
	MetricDefs       []MetricDef
	MetricAttributes []MetricAttribute
	MetricValues     []MetricAttributeValue
}

// Capabilities come from the last successful authenticated handshake.
// Check HandshakeAt to distinguish an old server from no discovery yet.
type Capabilities struct {
	PutAttachment bool
	GetAttachment bool
	ServerChat    bool
}

type Link struct {
	State        LinkState
	At           Stamp // LiveLink: connected since; Retrying: next attempt; Offline: down since
	LastReceived Stamp // absent until a stream provides state, retained on cuts
	EndReason    string
}

type Notice struct {
	Code    string
	Project ProjectID
	Message string
	At      Stamp
}

// Pending is the flat outbox row. The exact persisted body stays in client.
type Pending struct {
	ID       WriteID
	Conv     ConvRef
	Decision DecisionRef
	Kind     string
	State    string
	At       Stamp
	Refusal  Refusal

	RetryMode       WriteRetryMode
	CanRetry        bool
	CanOpenDraft    bool
	Submission      SubmissionID
	Attachment      SnapshotID
	Queued          bool // the latest held queue contains the acknowledged submission
	Started         ConvRef
	StartModel      ModelID
	StartWorkflow   ExtensionID
	OptionExtension ExtensionID
	OptionProblem   OptionError

	optionPrivate bool // scope at submission; a later schema cannot make that patch public

	AnswerOutcome   AnswerOutcome
	AnswerCleared   bool
	AnswerRecovered bool
	AnswerPick      ChoiceID
	Continuation    TaskID
	Repeated        bool
	Replacement     DecisionRef

	body, draft, captures                    string
	startTransferred, skipAttachmentTransfer bool
	bindWorkdir                              string
	optionSuperseded                         bool
}

type Owner struct {
	Conv    ConversationID // in the same project as the owned conversation
	Task    TaskID
	Present bool
}

type failureReason string

type ConvRow struct {
	Ref   ConvRef
	Name  string
	Owner Owner
	State RunState // includes the classification of polled failures

	assignedModel    ModelID       // complete poll only; empty when omitted
	runFailureReason failureReason // complete poll only; empty when omitted
	polledFailed     bool          // raw poll state, before classification
	failureConfirmed bool          // State came from a conclusive open, not the poll
}

func polledRow(rows []ConvRow, ref ConvRef) ConvRow {
	if i := indexBy(rows, ref, func(r ConvRow) ConvRef { return r.Ref }); i >= 0 {
		return rows[i]
	}
	return ConvRow{}
}

// Label is the immutable first line of the first input (even if that line is empty).
type Label struct {
	Ref  ConvRef
	Text string
}

type Conv struct {
	Ref               ConvRef
	Name              string
	StreamLive        bool
	ReceivedAt        Stamp // first present even for an empty open or timeline frame
	StreamRefusal     Refusal
	OlderDone         bool   // the start of the transcript is held (or it really is empty)
	OlderPending      bool   // automatic recent history or explicit Older is outstanding
	OlderError        string // the last history attempt failed; Older can retry even with no entries
	older             olderWalk
	noInput           bool    // the complete held transcript has no deferred slot or input
	autoLoadedThrough EntryID // highest position already chosen for an automatic load
	Entries           []Entry
	Blocks            []Block
	Tail              []Block
	Live              Live
	Tools             []Tool
	Gap               Gap
	Queue             []QueueItem
	Agent             AgentSettings
	Settings          []SelectionRow

	awaitingFirstReply bool
}

type Entry struct {
	ID         EntryID
	Conv       ConvRef
	Kind       EntryKind
	At         Stamp
	Finished   bool   // an agent message ended with stop or length
	Spent      uint64 // agent duration in milliseconds; 0 when absent
	ByTask     TaskID
	Provider   string
	Model      string
	Error      string
	Call       CallID // for tool results
	Tool       string
	IsError    bool
	RecordKind string  // original kind for records and chrome
	Related    ConvRef // record's data.conversation, when present
	Decision   DecisionRef
	Data       string // display text for the entry inspector, not protocol input

	StoredBytes uint64 // nonzero only for Deferred; size of the stored record
	Loading     bool   // a deferred body is being fetched
	LoadError   string // the last body request failed; still retryable
}

// Block is keyed by (Entry, Index). In Tail, Entry is zero and Index is the key
// within the current generation. Indices do not shift when an unknown block is skipped.
type Block struct {
	Entry        EntryID
	Index        int
	Kind         BlockKind
	Text         string
	MIME         string
	ImageBytes   string // decoded bytes, kept immutable and comparable
	Call         CallID
	Name         string
	Arguments    string // formatted display text
	Argument     string // key of the only argument, when its value is a string
	ArgumentText string
}

type Live struct {
	State      RunState
	Task       TaskID
	First      EntryID
	Turns      uint64
	Reason     string
	Detail     string
	Writing    bool // a generation has a message, even if its content is empty
	Generation uint64
	TailAt     Stamp
}

type Tool struct {
	Call   CallID
	Task   TaskID
	Name   string
	Status string
	Output string
}

type Gap struct {
	After, Before EntryID
	Pending       bool
}

type QueueItem struct {
	ID   SubmissionID
	Mode string
	Text string
}

type AgentSettings struct {
	Model      ModelID
	Thinking   string
	Workdir    string
	Extensions SelectionMode
	Tools      SelectionMode
}

type SelectionRow struct {
	Name   string
	Kind   SelectionKind
	IsTool bool
}

type Decision struct {
	Ref              DecisionRef
	Conv             ConvRef
	Subject          SubjectID
	Title            string
	Status           string
	Basis            EntryID
	Text             string
	HasText          bool
	AnnotationImages bool
	publication      decisionPublication
	recordedNotes    string // authoritative annotation fields, including snapshot references
	syntheticClosed  bool   // absent from inbox; no decision reply established closure
	RequestedAt      Stamp
	AnsweredAt       Stamp
	Choice           ChoiceID
	By               DeviceID
	Continuation     TaskID
	Then             ThenTask
	ReplacedBy       DecisionRef
	Refusal          Refusal
}

type ThenTask struct {
	Kind    string
	Status  string
	Outcome string
	Error   string
}

type Choice struct {
	Decision DecisionRef
	ID       ChoiceID
	Index    int
}

type Note struct {
	Decision   DecisionRef
	Index      int
	Text       string
	Scope      NoteScope
	Start, End int // passage's half-open UTF-8 byte range in Decision.Text
}

type Fault struct {
	Task     TaskID
	Conv     ConvRef
	Kind     string
	Error    string
	EndedAt  Stamp
	Decision DecisionRef
}

type Refusal struct {
	Code    string
	Message string
}

type Problem struct {
	Path    string
	Keyword string
	Message string
}

type Project struct {
	ID                  ProjectID
	Workdir             string
	Extensions          []ProjectExtension
	Options             []Option
	OptionChoices       []OptionChoice
	OptionErrors        []OptionError
	Timeline            Conv
	Faults              []Fault
	ConversationsAt     Stamp
	ConversationsFailed bool // non-auth failure since the last complete successful poll
	FaultsAt            Stamp
	OptionsAt           Stamp
	OptionsRefusal      Refusal
	activity            projectActivity
}

// ProjectBinding is the existing binding supplied by a bind conflict.
type ProjectBinding struct {
	Project    ProjectID
	Workdir    string
	Extensions []ProjectExtension
}

type ProjectExtension struct {
	ID      ExtensionID
	Missing bool
}

type Extension struct {
	ID       ExtensionID
	Workflow bool
}

type ModelInfo struct {
	ID         ModelID
	Name       string
	ImageInput bool
}

type OptionKey struct {
	Extension ExtensionID
	Name      string
}

type Option struct {
	Key       OptionKey
	Type      string
	Format    string
	Title     string
	Help      string
	Required  bool
	MinLength uint64
	Value     Scalar
	Default   Scalar

	// Display-only schema and composite values; secret fields expose only
	// their type/format and the presence bit in Value.
	SchemaJSON  string
	ValueJSON   string
	DefaultJSON string
}

type OptionChoice struct {
	Key   OptionKey
	Index int
	Value Scalar
}

type OptionError struct {
	Extension ExtensionID
	Problem
}

type Series struct {
	Query      Query
	Kind       string
	Unit       string
	Samples    []Sample
	Attributes []Attribute
	ReceivedAt Stamp
	NoReplyAt  Stamp
	Refusal    Refusal
}

// Sample holds a single server interval, before any chart rollup.
type Sample struct {
	At            Stamp
	Attrs         AttributeSet
	Count         uint64
	Sum, Min, Max SampleValue
}

type SampleValue struct {
	V       string // exact numeric text, not rounded to float64 on decode
	Missing bool   // null (unknown), distinct from numeric zero
}

type Attribute struct {
	Set   AttributeSet
	Name  string
	Value Scalar
}

type MetricDef struct {
	Source      MetricSource
	Name        MetricName
	Kind        string
	Unit        string
	Description string
}

type MetricAttribute struct {
	Source      MetricSource
	Metric      MetricName
	Name        string
	Type        string
	Description string
	Cardinality string
	Required    bool
}

type MetricAttributeValue struct {
	Source MetricSource
	Metric MetricName
	Name   string
	Index  int
	Value  Scalar
}
