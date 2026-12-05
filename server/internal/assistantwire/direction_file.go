package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// MethodDirectionFile is the local node.sock and manager RPC method for `personad file-session` (#22440).
const MethodDirectionFile = "direction.file"

// DirectionFileStatus is the closed outcome status returned by direction.file.
type DirectionFileStatus string

const (
	DirectionFileOK          DirectionFileStatus = "ok"
	DirectionFileInvalid     DirectionFileStatus = "invalid"
	DirectionFileFailed      DirectionFileStatus = "failed"
	DirectionFileUnavailable DirectionFileStatus = "unavailable"
)

// DirectionFileRequest is `personad file-session`'s wire payload. MachineID may be omitted so the local node fills its
// own canonical machine id. Direction is a direction id, "" for explicitly on its own, or nil (JSON null) to remove
// the session's filing entry.
type DirectionFileRequest struct {
	MachineID wireids.MachineID `json:"machine_id,omitempty"`
	SessionID wireids.SessionID `json:"session_id"`
	Direction *string           `json:"direction"`
}

// DirectionFileReply is the node/manager answer to direction.file.
type DirectionFileReply struct {
	Status    DirectionFileStatus `json:"status"`
	Direction *string             `json:"direction,omitempty"`
	Previous  *string             `json:"previous,omitempty"`
	Changed   bool                `json:"changed,omitempty"`
	Code      string              `json:"code,omitempty"`
	Message   string              `json:"error,omitempty"`
}
