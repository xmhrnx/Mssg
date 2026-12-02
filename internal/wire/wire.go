// Package wire defines the frames peers exchange over their encrypted
// libp2p streams, and their length-prefixed JSON encoding.
package wire

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/xmhrnx/mssg/internal/store"
)

// Protocol IDs.
const (
	MsgProtocol  = "/mssg/msg/1.0.0"
	FileProtocol = "/mssg/file/1.0.0"
)

// MaxFrame bounds a frame so a peer can't make us allocate without limit.
const MaxFrame = 1 << 20

// Type names a frame.
type Type string

// Frame types.
const (
	TContactRequest Type = "contact_req" // redeem an invite
	TContactOK      Type = "contact_ok"
	TProfile        Type = "profile"
	TMessage        Type = "msg"
	TAck            Type = "ack"
	TRead           Type = "read"
	TTyping         Type = "typing"
	TCall           Type = "call"
	// TDelivered reports messages that arrived through the mailbox relay.
	TDelivered Type = "delivered"
	// TDelete withdraws messages the sender deleted for everyone.
	TDelete Type = "delete"
	// TSync keeps an account's own devices in step.
	TSync  Type = "sync"
	TError Type = "error"
)

// Relay is a mailbox relay: where to leave messages for a peer.
type Relay struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
	Pin   string `json:"pin,omitempty"` // the relay certificate's fingerprint
}

// Card is what an invite carries through the wormhole.
type Card struct {
	Version int      `json:"v"`
	PeerID  string   `json:"peer"`
	Name    string   `json:"name"`
	Addrs   []string `json:"addrs,omitempty"`
	Token   string   `json:"token,omitempty"`
	Relays  []Relay  `json:"relays,omitempty"`
	// Device is the device that issued the card (PeerID is the account);
	// Devices the account's signed device list.
	Device  string            `json:"device,omitempty"`
	Devices *store.DeviceList `json:"devices,omitempty"`
	// ReturnCode is a wormhole code the inviter waits on, for the other
	// side to send its own card back: the inviter learns who redeemed
	// its code even when nothing can reach it directly.
	ReturnCode string `json:"ret,omitempty"`
}

// Profile is a peer's display name, picture and mailbox.
type Profile struct {
	Name    string            `json:"name"`
	Avatar  []byte            `json:"avatar,omitempty"`
	Rev     int64             `json:"rev"`
	Relays  []Relay           `json:"relays,omitempty"`
	Devices *store.DeviceList `json:"devices,omitempty"`
}

// Sync keeps an account's devices in step: what one device sent, read,
// added or removed, and the history a newly linked device starts with.
type Sync struct {
	Peer      string         `json:"peer,omitempty"` // the contact it's about
	Sent      *Message       `json:"sent,omitempty"`
	Read      []string       `json:"read,omitempty"`
	Delivered []string       `json:"delivered,omitempty"`
	Contact   *store.Contact `json:"contact,omitempty"`
	Removed   bool           `json:"removed,omitempty"`
	History   []Past         `json:"history,omitempty"`
	Deleted   []string       `json:"deleted,omitempty"` // deleted for everyone
	Profile   *Profile       `json:"profile,omitempty"`
	// Relays, when set, are the account's mailboxes (SetRelays true).
	Relays    []store.RelayLink `json:"relays,omitempty"`
	SetRelays bool              `json:"setRelays,omitempty"`
}

// Past is a message of the history sent to a newly linked device.
type Past struct {
	Message
	Outgoing bool   `json:"out,omitempty"`
	Status   int    `json:"status,omitempty"`
	From     string `json:"fromDevice,omitempty"`
	Hidden   bool   `json:"hidden,omitempty"`
	Deleted  bool   `json:"deleted,omitempty"`
}

// LinkRequest is what a new device offers through the wormhole: who it
// is, and the code it waits on for the account.
type LinkRequest struct {
	Device     string   `json:"device"`
	Name       string   `json:"name"`
	Addrs      []string `json:"addrs,omitempty"`
	ReturnCode string   `json:"ret"`
}

// LinkBundle is what the approving device sends back: the account.
type LinkBundle struct {
	AccountKey []byte            `json:"accountKey"`
	Profile    Profile           `json:"profile"`
	Devices    store.DeviceList  `json:"devices"`
	Contacts   []store.Contact   `json:"contacts"`
	Relays     []store.RelayLink `json:"relays,omitempty"`
	From       string            `json:"from"` // the approving device
	FromAddrs  []string          `json:"fromAddrs,omitempty"`
}

// Message is a chat message as sent; attachments carry no local path.
type Message struct {
	ID         string            `json:"id"`
	Time       int64             `json:"time"` // unix ms
	Kind       store.Kind        `json:"kind"`
	Text       string            `json:"text,omitempty"`
	Attachment *store.Attachment `json:"att,omitempty"`
	Call       *store.CallInfo   `json:"call,omitempty"`
}

// CallAction is a step of call signaling.
type CallAction string

// Call signaling actions.
const (
	CallOffer  CallAction = "offer"
	CallAnswer CallAction = "answer"
	CallEnd    CallAction = "end"
	CallReject CallAction = "reject"
	CallBusy   CallAction = "busy"
	CallRing   CallAction = "ringing"
	CallMedia  CallAction = "media" // camera turned on or off
	// CallCandidate carries one ICE candidate in SDP, sent as it's found.
	CallCandidate CallAction = "candidate"
)

// Call is a call signaling frame.
type Call struct {
	ID     string     `json:"id"`
	Action CallAction `json:"action"`
	Video  bool       `json:"video,omitempty"`
	SDP    string     `json:"sdp,omitempty"`
	// Elsewhere, on a CallEnd, tells a device that rang that another
	// device of the same account answered.
	Elsewhere bool `json:"elsewhere,omitempty"`
}

// Frame is one unit on a message stream.
type Frame struct {
	Type    Type     `json:"t"`
	Card    *Card    `json:"card,omitempty"`
	Profile *Profile `json:"profile,omitempty"`
	Message *Message `json:"msg,omitempty"`
	IDs     []string `json:"ids,omitempty"`
	Call    *Call    `json:"call,omitempty"`
	Sync    *Sync    `json:"sync,omitempty"`
	// Devices, on frames from a linked device, proves it speaks for the
	// account: the account's signed device list.
	Devices *store.DeviceList `json:"devices,omitempty"`
	Error   string            `json:"err,omitempty"`
}

// FileRequest asks a peer for an attachment's bytes from Offset.
type FileRequest struct {
	ID     string `json:"id"`
	Offset int64  `json:"off"`
}

// FileResponse precedes the bytes of a file stream.
type FileResponse struct {
	Size  int64  `json:"size"`
	Error string `json:"err,omitempty"`
}

// Write writes v as one length-prefixed JSON frame.
func Write(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > MaxFrame {
		return fmt.Errorf("wire: frame of %d bytes is too large", len(b))
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b)))
	if _, err := w.Write(n[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// ErrTooLarge is returned for frames over MaxFrame.
var ErrTooLarge = errors.New("wire: frame too large")

// Read reads one frame written by Write into v.
func Read(r *bufio.Reader, v any) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > MaxFrame {
		return ErrTooLarge
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
