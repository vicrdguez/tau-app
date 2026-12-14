package local

// A document file is bound to one server and one document. The private key
// fixes the name even for a zero-value handle; callers cannot retarget it or
// recover the Server from it. The shell still owns the codec and when to save.
type documentFile[K interface{ document() Document }] struct {
	_      [0]K // also prevents explicit conversions between handle types
	server Server
}

// Bound lets stores that support an unpaired shell keep edits in memory.
func (f documentFile[K]) Bound() bool { return f.server.url != "" }

func (f documentFile[K]) Read() ([]byte, error) {
	var key K
	return f.server.Read(key.document())
}

func (f documentFile[K]) Write(data []byte) error {
	var key K
	return f.server.Write(key.document(), data)
}

// Distinct private keys keep the handles non-interchangeable. The shell binds
// them at composition. Outbox and Labels are intentionally not shell handles.
type (
	ComposerDraftsFile = documentFile[composerDraftsDocument]
	NotesFile          = documentFile[notesDocument]
	StartFile          = documentFile[startDocument]
	MetricsFile        = documentFile[metricsDocument]
	ProjectOptionsFile = documentFile[projectOptionsDocument]
	WorkspaceFile      = documentFile[workspaceDocument]
	JumpsFile          = documentFile[jumpsDocument]
	PlacesFile         = documentFile[placesDocument]
	HomeFile           = documentFile[homeDocument]

	composerDraftsDocument struct{}
	notesDocument          struct{}
	startDocument          struct{}
	metricsDocument        struct{}
	projectOptionsDocument struct{}
	workspaceDocument      struct{}
	jumpsDocument          struct{}
	placesDocument         struct{}
	homeDocument           struct{}
)

func (composerDraftsDocument) document() Document { return ComposerDrafts }
func (notesDocument) document() Document          { return Notes }
func (startDocument) document() Document          { return Start }
func (metricsDocument) document() Document        { return Metrics }
func (projectOptionsDocument) document() Document { return ProjectOptions }
func (workspaceDocument) document() Document      { return Workspace }
func (jumpsDocument) document() Document          { return Jumps }
func (placesDocument) document() Document         { return Places }
func (homeDocument) document() Document           { return Home }

func (s Server) ComposerDraftsFile() ComposerDraftsFile { return ComposerDraftsFile{server: s} }
func (s Server) NotesFile() NotesFile                   { return NotesFile{server: s} }
func (s Server) StartFile() StartFile                   { return StartFile{server: s} }
func (s Server) MetricsFile() MetricsFile               { return MetricsFile{server: s} }
func (s Server) ProjectOptionsFile() ProjectOptionsFile { return ProjectOptionsFile{server: s} }
func (s Server) WorkspaceFile() WorkspaceFile           { return WorkspaceFile{server: s} }
func (s Server) JumpsFile() JumpsFile                   { return JumpsFile{server: s} }
func (s Server) PlacesFile() PlacesFile                 { return PlacesFile{server: s} }
func (s Server) HomeFile() HomeFile                     { return HomeFile{server: s} }
