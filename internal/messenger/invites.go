package messenger

import (
	"context"
	"fmt"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/xmhrnx/mssg/internal/invite"
	"github.com/xmhrnx/mssg/internal/store"
	"github.com/xmhrnx/mssg/internal/wire"
)

// InviteLifetime is how long a code's token stays redeemable.
const InviteLifetime = 24 * time.Hour

// card is this account's card as given by this device: the token is
// redeemable here only.
func (s *Service) card(token string) wire.Card {
	return wire.Card{
		Version: 1, PeerID: s.ID(), Name: s.Profile().Name, Addrs: s.node.Addrs(), Token: token, Relays: s.ownRelays(),
		Device: s.DeviceID(), Devices: s.ownDeviceList(),
	}
}

// CreateInvite opens a wormhole with this device's card and returns the
// code to share. ctx bounds how long the wormhole waits.
func (s *Service) CreateInvite(ctx context.Context) (invite.Offer, error) {
	token := newID()
	if err := s.st.PutInvite(token, time.Now().Add(InviteLifetime)); err != nil {
		return invite.Offer{}, err
	}
	card := s.card(token)
	card.ReturnCode = invite.NewReturnCode()
	offer, err := invite.Send(ctx, card)
	if err != nil {
		return offer, err
	}
	go s.awaitReturnCard(ctx, card.ReturnCode, token)
	return offer, nil
}

// awaitReturnCard waits for the redeemer to send its card back through
// the wormhole, so this device learns of them (and their relays) even
// when they can't reach it directly: behind a firewall, say.
func (s *Service) awaitReturnCard(ctx context.Context, code, token string) {
	card, err := invite.ReceiveReturn(ctx, code)
	if err != nil {
		if ctx.Err() == nil {
			s.ev.Logf("return card: %v", err)
		}
		return
	}
	id, err := cardDevice(card)
	if err != nil || card.Token != token || card.PeerID == s.ID() || !cardFrom(card, id) {
		s.ev.Logf("return card refused")
		return
	}
	if err := s.acceptRedeemer(id, card, nil); err != nil {
		s.ev.Logf("return card: %v", err)
	}
}

// RedeemInvite reads a contact's card from a code, adds them, and sends
// them this device's card over libp2p to finish the handshake.
func (s *Service) RedeemInvite(ctx context.Context, code string) (store.Contact, error) {
	card, err := invite.Receive(ctx, code)
	if err != nil {
		return store.Contact{}, err
	}
	id, err := cardDevice(card)
	if err != nil || !cardFrom(card, id) {
		return store.Contact{}, fmt.Errorf("the invite has a bad address")
	}
	if card.PeerID == s.ID() {
		return store.Contact{}, fmt.Errorf("that's your own code")
	}
	if c, err := s.st.Contact(card.PeerID); err == nil && c.Confirmed {
		return c, nil
	}
	c, err := s.AddFromCard(card)
	if err == nil && card.ReturnCode != "" {
		go s.sendReturnCard(card)
	}
	return c, err
}

// sendReturnCard sends this device's card back to the inviter through
// the return wormhole it opened.
func (s *Service) sendReturnCard(their wire.Card) {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
	defer cancel()
	mine := s.card(their.Token)
	offer, err := invite.Send(ctx, mine, their.ReturnCode)
	if err != nil {
		s.ev.Logf("return card: %v", err)
		return
	}
	if err := <-offer.Done; err != nil {
		s.ev.Logf("return card: %v", err)
	}
}

// AddFromCard adds a contact from their card and queues the handshake,
// to the device that gave the card (only it can redeem its token).
func (s *Service) AddFromCard(card wire.Card) (store.Contact, error) {
	id, err := cardDevice(card)
	if err != nil || !cardFrom(card, id) {
		return store.Contact{}, fmt.Errorf("the invite has a bad address")
	}
	if card.PeerID == s.ID() {
		return store.Contact{}, fmt.Errorf("that's your own code")
	}
	c := store.Contact{
		PeerID:      card.PeerID,
		Name:        clip(card.Name, 64),
		Addrs:       card.Addrs,
		Added:       time.Now(),
		InviteToken: card.Token,
		Devices:     card.Devices,
	}
	if err := s.addContact(c); err != nil {
		return store.Contact{}, err
	}
	s.node.AddAddrs(id, card.Addrs)
	s.learnRelays(card.PeerID, c.Name, card.Relays)
	s.queueDevice("contact:"+card.PeerID+"@"+id.String(), id.String(), wire.Frame{
		Type:    wire.TContactRequest,
		Card:    ptr(s.card(card.Token)),
		Profile: s.wireProfile(),
	})
	return s.st.Contact(card.PeerID)
}

func ptr[T any](v T) *T { return &v }

// cardDevice is the device that gave a card.
func cardDevice(card wire.Card) (peer.ID, error) {
	if card.Device != "" {
		return peer.Decode(card.Device)
	}
	return peer.Decode(card.PeerID)
}

// MyCard returns this device's card with a fresh invite token, for
// sharing as a link or QR code instead of a wormhole code.
func (s *Service) MyCard() (wire.Card, error) {
	token := newID()
	if err := s.st.PutInvite(token, time.Now().Add(InviteLifetime)); err != nil {
		return wire.Card{}, err
	}
	return s.card(token), nil
}
