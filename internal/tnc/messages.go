package tnc

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/aprs"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
)

// APRS messaging (ADR-0001 §5): every outbound message gets a number and is
// retried until acked, rejected or given up; inbound messages to us are
// acked (each copy: the sender retries until it hears one), stored once.

// retryAfter is the wait after the n-th transmission (1-based); after the
// last the message has failed.
var retryAfter = []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second, 120 * time.Second, 120 * time.Second}

// MaxTries is how often a message is sent before it is given up.
var MaxTries = len(retryAfter)

// dedupWindow: a copy of an inbound message seen again within this window
// is a retry (re-acked, not stored again).
const dedupWindow = 30 * time.Minute

type messenger struct {
	svc  *Service
	mu   sync.Mutex
	wake chan struct{}
	now  func() time.Time
}

func (m *messenger) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *messenger) poke() {
	m.mu.Lock()
	w := m.wake
	m.mu.Unlock()
	if w != nil {
		select {
		case w <- struct{}{}:
		default:
		}
	}
}

func (m *messenger) run(ctx context.Context) {
	m.mu.Lock()
	m.wake = make(chan struct{}, 1)
	w := m.wake
	m.mu.Unlock()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		m.retry()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w:
		}
	}
}

func (m *messenger) publish(msg store.APRSMessage) {
	m.svc.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventAPRSMessage, Name: msg.State, Data: msg})
}

// Send queues a message to addressee.
func (m *messenger) Send(to, text string) (store.APRSMessage, error) {
	st := m.svc.cfg.Store
	if st == nil {
		return store.APRSMessage{}, errors.New("tnc: no store")
	}
	from := m.svc.callsign()
	if from == "" {
		return store.APRSMessage{}, ErrNoCallsign
	}
	to = strings.ToUpper(strings.TrimSpace(to))
	id, err := st.NextAPRSMsgID()
	if err != nil {
		return store.APRSMessage{}, err
	}
	if _, err := aprs.MessageInfo(to, text, id); err != nil {
		return store.APRSMessage{}, err
	}
	now := m.clock()
	kind := aprs.MsgText
	if strings.HasPrefix(to, "BLN") {
		kind = aprs.MsgBulletin
	}
	msg, err := st.AddAPRSMessage(store.APRSMessage{T: now, Direction: "out", Src: from, Dst: to, Text: text, MsgID: id,
		Kind: kind, State: store.MsgQueued, NextTry: now})
	if err != nil {
		return msg, err
	}
	m.publish(msg)
	m.poke()
	return msg, nil
}

// Cancel gives up an outbound message.
func (m *messenger) Cancel(id int64) (store.APRSMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.svc.cfg.Store
	msg, err := st.APRSMessageByID(id)
	if err != nil {
		return msg, err
	}
	if msg.Direction != "out" || (msg.State != store.MsgQueued && msg.State != store.MsgSent) {
		return msg, errors.New("tnc: only queued or sent messages can be cancelled")
	}
	msg.State, msg.Reason, msg.Updated, msg.NextTry = store.MsgFailed, "cancelled", m.clock(), time.Time{}
	if err := st.UpdateAPRSMessage(msg); err != nil {
		return msg, err
	}
	m.publish(msg)
	return msg, nil
}

// retry transmits every due outbound message.
func (m *messenger) retry() {
	st := m.svc.cfg.Store
	if st == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	due, err := st.APRSMessages("", time.Time{}, store.MsgQueued, store.MsgSent)
	if err != nil {
		return
	}
	now := m.clock()
	for _, msg := range due {
		if msg.Direction != "out" || msg.NextTry.After(now) {
			continue
		}
		if msg.Tries >= MaxTries {
			msg.State, msg.Reason, msg.Updated, msg.NextTry = store.MsgFailed, "no ack", now, time.Time{}
			_ = st.UpdateAPRSMessage(msg)
			m.publish(msg)
			continue
		}
		if why := m.svc.TXBlocked(); why != "" {
			// Not a try: the message waits for the transmitter.
			if msg.Reason != "waiting: "+why {
				msg.Reason, msg.Updated = "waiting: "+why, now
				_ = st.UpdateAPRSMessage(msg)
				m.publish(msg)
			}
			continue
		}
		info, err := aprs.MessageInfo(msg.Dst, msg.Text, msg.MsgID)
		if err == nil && msg.Kind == aprs.MsgBulletin {
			info, err = aprs.MessageInfo(msg.Dst, msg.Text, "") // bulletins are not acked
		}
		if err == nil {
			_, err = m.svc.SendUI(info, nil)
		}
		if err != nil {
			msg.Reason, msg.Updated = err.Error(), now
			msg.NextTry = now.Add(retryAfter[0])
			_ = st.UpdateAPRSMessage(msg)
			m.publish(msg)
			continue
		}
		msg.Tries++
		msg.State, msg.Reason, msg.Updated = store.MsgSent, "", now
		msg.NextTry = now.Add(retryAfter[msg.Tries-1])
		if msg.Kind == aprs.MsgBulletin && msg.Tries >= 3 {
			msg.State, msg.NextTry = store.MsgAcked, time.Time{} // bulletins: sent three times, done
		}
		_ = st.UpdateAPRSMessage(msg)
		m.publish(msg)
	}
}

// received handles every decoded packet: acks, rejects and messages to us,
// and bulletins.
func (m *messenger) received(ch int, p *aprs.Packet, now time.Time) {
	st := m.svc.cfg.Store
	if st == nil {
		return
	}
	if p.ThirdParty != nil {
		p = p.ThirdParty
	}
	msg := p.Message
	if msg == nil {
		return
	}
	mycall := m.svc.callsign()
	from := strings.ToUpper(p.Src)
	toUs := mycall != "" && strings.EqualFold(msg.Addressee, mycall)
	switch {
	case toUs && (msg.Kind == aprs.MsgAck || msg.Kind == aprs.MsgRej):
		m.settle(from, msg.ID, msg.Kind == aprs.MsgAck, now)
	case toUs && msg.Kind == aprs.MsgText:
		if msg.ReplyAck != "" {
			m.settle(from, msg.ReplyAck, true, now)
		}
		dup := false
		if msg.ID != "" {
			_, found, err := st.FindInboundAPRSMessage(from, msg.ID, now.Add(-dedupWindow))
			dup = err == nil && found
			m.ack(from, msg.ID)
		}
		if !dup {
			in, err := st.AddAPRSMessage(store.APRSMessage{T: now, Direction: "in", Src: from, Dst: mycall, Text: msg.Text,
				MsgID: msg.ID, Kind: aprs.MsgText, State: store.MsgReceived, Channel: ch})
			if err == nil {
				m.publish(in)
			}
		}
	case msg.Kind == aprs.MsgBulletin || msg.Kind == aprs.MsgAnnouncement:
		recent, err := st.APRSMessages(from, now.Add(-time.Hour))
		if err != nil {
			return
		}
		for _, r := range recent {
			if r.Direction == "in" && r.Dst == msg.Addressee && r.Text == msg.Text {
				return
			}
		}
		in, err := st.AddAPRSMessage(store.APRSMessage{T: now, Direction: "in", Src: from, Dst: msg.Addressee, Text: msg.Text,
			Kind: msg.Kind, State: store.MsgReceived, Channel: ch})
		if err == nil {
			m.publish(in)
		}
	}
}

// settle marks our outbound message id to peer acked or rejected.
func (m *messenger) settle(peer, id string, acked bool, now time.Time) {
	st := m.svc.cfg.Store
	m.mu.Lock()
	defer m.mu.Unlock()
	open, err := st.APRSMessages(peer, now.Add(-24*time.Hour), store.MsgQueued, store.MsgSent, store.MsgFailed)
	if err != nil {
		return
	}
	for _, msg := range open {
		if msg.Direction != "out" || msg.Dst != peer || msg.MsgID != id {
			continue
		}
		msg.State, msg.Updated, msg.NextTry, msg.Reason = store.MsgAcked, now, time.Time{}, ""
		if !acked {
			msg.State = store.MsgRejected
		}
		_ = st.UpdateAPRSMessage(msg)
		m.publish(msg)
		return
	}
}

// ack acknowledges an inbound message (best effort: only when the TNC may
// transmit).
func (m *messenger) ack(to, id string) {
	if why := m.svc.TXBlocked(); why != "" {
		m.svc.log.Info("aprs: not acking (cannot transmit)", "to", to, "id", id, "reason", why)
		return
	}
	if _, err := m.svc.SendUI(aprs.AckInfo(to, id), nil); err != nil {
		m.svc.log.Warn("aprs: ack", "to", to, "err", err)
	}
}

// SendMessage queues an APRS message.
func (s *Service) SendMessage(to, text string) (store.APRSMessage, error) {
	return s.msgs.Send(to, text)
}

// CancelMessage gives up an outbound message.
func (s *Service) CancelMessage(id int64) (store.APRSMessage, error) { return s.msgs.Cancel(id) }
