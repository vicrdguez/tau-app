package client

import (
	"errors"
	"strings"
)

// This is a routing scope, not a project or a way to derive a conversation ID.
const serverChatProject ProjectID = "@tau"

// IsServerChat recognizes the routing scope, including in a restored Outbox
// row before lookup. It does not validate the ID or authorize an operation.
func (ref ConvRef) IsServerChat() bool { return ref.Project == serverChatProject }

type ServerChatPhase uint8

const (
	ServerChatDormant ServerChatPhase = iota
	ServerChatLoading
	ServerChatAvailable // a summary was read; the Stage stream may still be opening
	ServerChatUpdateRequired
	ServerChatError
)

type ServerChatModelStatus string

const (
	ServerChatModelUnset       ServerChatModelStatus = "unset"
	ServerChatModelReady       ServerChatModelStatus = "ready"
	ServerChatModelUnavailable ServerChatModelStatus = "unavailable"
)

// ServerChat is the last validated summary (retained during refresh), and the
// phase of the current lookup. Once open, Conv owns the live run and transcript.
// Ref is zero until resolved; it is never a project catalogue row.
type ServerChat struct {
	Phase            ServerChatPhase
	Ref              ConvRef
	ModelStatus      ServerChatModelStatus
	Model            ModelID
	Thinking         string
	State            RunState
	RunFailureReason string
	Message          string
	Refusal          Refusal
}

// ShowServerChat resolves the authenticated server-wide chat and uses Stage to
// watch it. Call on entry (or to refresh). Show(Stage, anotherRef) or a zero
// Stage releases the demand; the transcript stays cached like other opens.
func (c *Client) ShowServerChat() { c.dispatch(command{kind: showServerChat}) }

// ServerChatInputReady gates new text input and Continue, not SetModel, Stop
// or exact-body Outbox retries. A ready summary alone isn't a live open.
func (m *Model) ServerChatInputReady() bool {
	chat := m.ServerChat
	if chat.Phase != ServerChatAvailable || chat.ModelStatus != ServerChatModelReady || !m.ConversationWriteReady(chat.Ref) {
		return false
	}
	c, _ := m.conv(chat.Ref)
	return c.Agent.Model == chat.Model
}

func decodeServerChat(data []byte) (ServerChat, error) {
	o, err := decodeObject(data)
	if err != nil {
		return ServerChat{}, err
	}
	chat := ServerChat{
		Phase:       ServerChatAvailable,
		Ref:         ConvRef{ProjectID(str(o["project"])), ConversationID(unsigned(o["conversation"]))},
		ModelStatus: ServerChatModelStatus(str(o["modelStatus"])), Model: ModelID(str(o["model"])),
		Thinking: str(o["thinkingLevel"]), State: RunState(str(o["state"])), RunFailureReason: str(o["runFailureReason"]),
	}
	bad := errors.New("invalid server chat summary")
	if chat.Ref.Project != serverChatProject || chat.Ref.ID == 0 || chat.Ref.ID > 1<<53-1 {
		return ServerChat{}, bad
	}
	switch chat.State {
	case Idle, Running, Failed:
	default:
		return ServerChat{}, bad
	}
	switch chat.ModelStatus {
	case ServerChatModelUnset:
		if _, assigned := o["model"]; assigned {
			return ServerChat{}, bad
		}
	case ServerChatModelReady, ServerChatModelUnavailable:
		provider, id, _ := strings.Cut(string(chat.Model), "/")
		if provider == "" || id == "" {
			return ServerChat{}, bad
		}
	default:
		return ServerChat{}, bad
	}
	return chat, nil
}

func (m *Model) serverChatPhase(phase ServerChatPhase, msg string, refusal Refusal) {
	m.ServerChat.Phase, m.ServerChat.Message, m.ServerChat.Refusal = phase, msg, refusal
}

func (m *Model) refreshServerChat(at Stamp, fx *[]effect) {
	if !m.session.serverChat {
		return
	}
	if m.session.ready && !m.Capabilities.ServerChat {
		m.serverChatPhase(ServerChatUpdateRequired, "Update the server to use Tau Assistant.", Refusal{})
		return
	}
	m.serverChatPhase(ServerChatLoading, "", Refusal{})
	if m.session.ready {
		m.renewRead(readKey{kind: serverChatRead}, at, fx)
	}
}

func (m *Model) serverChatResult(v readResult, at Stamp, fx *[]effect) {
	if chat, ok := v.value.(ServerChat); ok {
		m.ServerChat = chat
		m.show(Stage, chat.Ref, at, fx)
		return
	}
	if v.refusal.Code == "unknown_call" {
		m.serverChatPhase(ServerChatUpdateRequired, "Update the server to use Tau Assistant.", v.refusal)
		return
	}
	m.serverChatError(v.message, v.refusal)
}

func (m *Model) serverChatError(message string, refusal Refusal) {
	if refusal.Message != "" {
		message = refusal.Message
	}
	if message == "" {
		message = "Could not resolve Tau Assistant."
	}
	m.serverChatPhase(ServerChatError, message, refusal)
}

func (m *Model) serverChatFrame(f streamFrame, reopening bool, before, after AgentSettings, at Stamp, fx *[]effect) {
	// The summary owns registry availability. Refresh when the watched
	// assignment changes out from under it or an open recovers after a cut.
	changed := before.Model != after.Model || before.Thinking != after.Thinking
	differs := after.Model != m.ServerChat.Model || after.Thinking != m.ServerChat.Thinking
	if f.first && reopening || f.parts&partAgent != 0 && (f.first || changed) && differs {
		m.refreshServerChat(at, fx)
	}
}

func serverChatLookupRefusal(code string) bool {
	return code == "unknown_model" || code == "unknown_conversation" || code == "unknown_call"
}

var (
	errServerChatModel = errors.New("Tau Assistant needs a ready shared model and live chat")
	errServerChatText  = errors.New("Tau Assistant accepts text only")
)

// CanSendServerChatInput also permits a text draft to enter the ordinary
// Outbox waiting path when the connection is down after a known-ready open.
// An inbox that is live but an assistant watch that is cut is read-only.
func (m *Model) CanSendServerChatInput() bool {
	if m.ServerChatInputReady() {
		return true
	}
	chat := m.ServerChat
	if !m.session.serverChat || m.session.closed || m.Link.State == Revoked || m.Authorization.Code != "" || m.WriteReady() ||
		chat.Phase == ServerChatUpdateRequired || chat.Phase == ServerChatError && m.session.ready || chat.ModelStatus != ServerChatModelReady {
		return false
	}
	c, ok := m.conv(chat.Ref)
	return ok && c.ReceivedAt.Present && c.Agent.Model == chat.Model
}
