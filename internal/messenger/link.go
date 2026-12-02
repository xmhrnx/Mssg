package messenger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/invite"
	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// MaxDevices bounds an account's devices.
const MaxDevices = 16

// LinkWait is a new device waiting for one of the account's devices to
// approve it.
type LinkWait struct {
	// Code is what the other device scans or types.
	Code string
	// Done reports once the account arrived (nil) or the wait failed.
	Done <-chan error
}

// StartLink offers this device to an account: another device of the
// account reads the code, the user approves, and the account arrives
// through a second wormhole whose code only the request carried.
func (s *Service) StartLink(ctx context.Context, deviceName string) (LinkWait, error) {
	if s.HasAccount() {
		return LinkWait{}, errors.New("this device already has an account")
	}
	req := wire.LinkRequest{Device: s.DeviceID(), Name: clip(deviceName, 64), Addrs: s.node.Addrs(), ReturnCode: invite.NewReturnCode()}
	offer, err := invite.SendLink(ctx, req)
	if err != nil {
		return LinkWait{}, err
	}
	done := make(chan error, 1)
	go func() {
		var b wire.LinkBundle
		if err := invite.ReceiveLink(ctx, req.ReturnCode, &b); err != nil {
			done <- err
			return
		}
		done <- s.adoptAccount(b)
	}()
	return LinkWait{Code: offer.Code, Done: done}, nil
}

// adoptAccount makes this device one of the account's devices.
func (s *Service) adoptAccount(b wire.LinkBundle) error {
	k, err := crypto.UnmarshalPrivateKey(b.AccountKey)
	if err != nil {
		return errors.New("the account didn't arrive intact")
	}
	id, err := peer.IDFromPrivateKey(k)
	if err != nil {
		return err
	}
	if !verifyDevices(id.String(), &b.Devices) || !b.Devices.Has(s.DeviceID()) {
		return errors.New("the account didn't arrive intact")
	}
	if err := s.st.SaveAccount(b.AccountKey); err != nil {
		return err
	}
	if err := s.st.SaveDevices(b.Devices); err != nil {
		return err
	}
	if err := s.setAccount(k); err != nil {
		return err
	}
	prof := store.Profile{Name: b.Profile.Name, Avatar: b.Profile.Avatar, Rev: b.Profile.Rev}
	if err := s.st.SaveProfile(prof); err != nil {
		return err
	}
	s.mu.Lock()
	s.profile = prof
	s.mu.Unlock()
	for _, c := range b.Contacts {
		if c.PeerID == "" || c.PeerID == id.String() {
			continue
		}
		c.InviteToken = ""
		if c.Devices != nil && !verifyDevices(c.PeerID, c.Devices) {
			c.Devices = nil
		}
		if err := s.st.PutContact(c); err != nil {
			return err
		}
		if pid, err := peer.Decode(c.PeerID); err == nil {
			s.node.AddAddrs(pid, c.Addrs)
		}
	}
	set := s.Settings()
	set.Relays = b.Relays
	if err := s.SaveSettings(set); err != nil {
		return err
	}
	s.setOwnDevices(b.Devices)
	if from, err := peer.Decode(b.From); err == nil {
		s.node.AddAddrs(from, b.FromAddrs)
		s.st.SaveDeviceAddrs(b.From, b.FromAddrs)
	}
	s.relayChanged()
	s.emitContacts()
	s.Refresh()
	return nil
}

// ReadLinkRequest reads a new device's request from its code, for the
// user to approve.
func (s *Service) ReadLinkRequest(ctx context.Context, code string) (wire.LinkRequest, error) {
	if !s.HasAccount() {
		return wire.LinkRequest{}, errors.New("set up this device first")
	}
	var req wire.LinkRequest
	if err := invite.ReceiveLink(ctx, code, &req); err != nil {
		return req, err
	}
	if _, err := peer.Decode(req.Device); err != nil || req.ReturnCode == "" {
		return req, errors.New("this code isn't for linking a device")
	}
	if req.Device == s.DeviceID() {
		return req, errors.New("that's this device's own code")
	}
	return req, nil
}

// ApproveLink adds the requesting device to the account and sends it
// the account: the key, profile, contacts and mailboxes, then the
// recent conversations directly.
func (s *Service) ApproveLink(ctx context.Context, req wire.LinkRequest) error {
	b, err := s.linkBundle(req)
	if err != nil {
		return err
	}
	offer, err := invite.SendLink(ctx, b, req.ReturnCode)
	if err != nil {
		return err
	}
	if err := <-offer.Done; err != nil {
		return fmt.Errorf("the other device didn't take the account: %w", err)
	}
	return s.commitLink(req, b.Devices)
}

// linkBundle makes what a new device gets: the account with it added.
func (s *Service) linkBundle(req wire.LinkRequest) (wire.LinkBundle, error) {
	s.mu.Lock()
	acct := s.acct
	s.mu.Unlock()
	if acct == nil {
		return wire.LinkBundle{}, errors.New("set up this device first")
	}
	l := s.OwnDevices()
	if !l.Has(req.Device) {
		if len(l.Devices) >= MaxDevices {
			return wire.LinkBundle{}, fmt.Errorf("an account can have up to %d devices", MaxDevices)
		}
		l.Devices = append(append([]store.Device(nil), l.Devices...), store.Device{ID: req.Device, Name: req.Name, Added: time.Now().Unix()})
	}
	l.Rev = max(l.Rev+1, time.Now().UnixMilli())
	signed, err := signDevices(acct, l)
	if err != nil {
		return wire.LinkBundle{}, err
	}
	key, err := crypto.MarshalPrivateKey(acct)
	if err != nil {
		return wire.LinkBundle{}, err
	}
	contacts, err := s.st.Contacts()
	if err != nil {
		return wire.LinkBundle{}, err
	}
	for i := range contacts {
		// Pictures follow with the history; the wormhole carries little.
		contacts[i].Avatar, contacts[i].InviteToken = nil, ""
	}
	p := s.Profile()
	return wire.LinkBundle{
		AccountKey: key,
		Profile:    wire.Profile{Name: p.Name, Avatar: p.Avatar, Rev: p.Rev},
		Devices:    signed,
		Contacts:   contacts,
		Relays:     s.Settings().Relays,
		From:       s.DeviceID(),
		FromAddrs:  s.node.Addrs(),
	}, nil
}

// commitLink applies the new device list once the device has the
// account, and tells the contacts and the new device.
func (s *Service) commitLink(req wire.LinkRequest, signed store.DeviceList) error {
	if err := s.st.SaveDevices(signed); err != nil {
		return err
	}
	s.setOwnDevices(signed)
	if id, err := peer.Decode(req.Device); err == nil {
		s.node.AddAddrs(id, req.Addrs)
		s.st.SaveDeviceAddrs(req.Device, req.Addrs)
	}
	s.queueHistory(req.Device)
	if err := s.broadcastProfile(); err != nil {
		return err
	}
	s.devicesChanged()
	return nil
}

// RemoveDevice takes a device off the account: contacts stop sending to
// it, and it's told it was removed.
func (s *Service) RemoveDevice(id string) error {
	if id == s.DeviceID() {
		return errors.New("remove this device from another one")
	}
	l := s.OwnDevices()
	if !l.Has(id) {
		return nil
	}
	kept := make([]store.Device, 0, len(l.Devices))
	for _, d := range l.Devices {
		if d.ID != id {
			kept = append(kept, d)
		}
	}
	l.Devices = kept
	if err := s.saveOwnDevices(l); err != nil {
		return err
	}
	l = s.OwnDevices() // as signed
	s.dropQueuedFor(id)
	s.queueDevice("sync-removed@"+id, id, wire.Frame{Type: wire.TSync, Sync: &wire.Sync{}, Devices: &l})
	if err := s.broadcastProfile(); err != nil {
		return err
	}
	s.devicesChanged()
	return nil
}

// RenameDevice changes a device's name on the account's list.
func (s *Service) RenameDevice(id, name string) error {
	l := s.OwnDevices()
	l.Devices = append([]store.Device(nil), l.Devices...)
	for i := range l.Devices {
		if l.Devices[i].ID == id {
			l.Devices[i].Name = clip(name, 64)
		}
	}
	if err := s.saveOwnDevices(l); err != nil {
		return err
	}
	l = s.OwnDevices() // as signed
	s.queueSiblings("sync-devices", wire.Frame{Type: wire.TSync, Sync: &wire.Sync{}, Devices: &l})
	s.devicesChanged()
	return nil
}

// dropQueuedFor removes what waits for a device that left.
func (s *Service) dropQueuedFor(device string) {
	items, err := s.st.Outbox(device)
	if err != nil {
		return
	}
	for _, it := range items {
		s.st.Dequeue(it.ID)
	}
}

func (s *Service) devicesChanged() {
	if s.ev.DevicesChanged != nil {
		s.ev.DevicesChanged()
	}
}
