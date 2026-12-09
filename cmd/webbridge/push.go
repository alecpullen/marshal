package main

import (
	"context"
	"errors"

	"marshal/internal/push"
	"marshal/web/bridge"
)

// pushSender adapts internal/push to the bridge's PushSender seam.
//
// The adapter lives here, not in web/, because web/ is standard-library-only
// and may not import marshal/internal/... (AGENTS.md, TestWebIsStdlibOnly).
// The bridge keeps its sender behind the interface and this is the only code
// that names both sides.
type pushSender struct {
	sender *push.Sender
}

// newPushSender builds the daemon's Web Push sender.
func newPushSender() bridge.PushSender {
	return pushSender{sender: push.NewSender()}
}

func (p pushSender) GenerateKeys() (private, public []byte, err error) {
	return push.GenerateKeys()
}

func (p pushSender) PublicKey(private []byte) ([]byte, error) { return push.PublicKey(private) }

func (p pushSender) Send(ctx context.Context, msg bridge.PushMessage) error {
	return p.sender.Send(ctx, push.Message{
		Endpoint: msg.Endpoint,
		P256DH:   msg.P256DH,
		Auth:     msg.Auth,
		Payload:  msg.Payload,
		Private:  msg.Private,
		Subject:  msg.Subject,
	})
}

func (p pushSender) Retryable(err error) bool { return push.Retryable(err) }

func (p pushSender) Expired(err error) bool { return errors.Is(err, push.ErrGone) }
