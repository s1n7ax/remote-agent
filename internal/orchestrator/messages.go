package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// A message the user sends, to the Manager or to a run, carries a key its
// device made. The key is logged with the message, so a retry of one that
// did arrive is answered with success instead of being delivered again.

// ErrRunEnded is returned for a message to a run that is over: no agent is
// there to read it, and no later run gets it.
var ErrRunEnded = errors.New("this run has ended, so no agent is there to read the message")

// ErrNotDelivered is returned for a message no agent could be given now; a
// retry may succeed.
var ErrNotDelivered = errors.New("the message was not delivered")

// maxMessageKey bounds the keys devices make.
const maxMessageKey = 100

// userMessage is a message for an agent.
type userMessage struct {
	text string
	// key tells the message from every other; empty when its sender gave
	// none, and then a retry cannot be recognised.
	key string
	// conversation is the key of the conversation the message opens.
	conversation string
}

// logData is what the message's log line keeps to recognise a retry; nil
// without a key.
func (m userMessage) logData() json.RawMessage {
	if m.key == "" && m.conversation == "" {
		return nil
	}
	b, _ := json.Marshal(domain.MessageData{Key: m.key, Conversation: m.conversation}) // two strings always encode
	return b
}

func checkKeys(keys ...string) error {
	for _, k := range keys {
		if len(k) > maxMessageKey {
			return invalid("a message key is at most %d characters", maxMessageKey)
		}
	}
	return nil
}

// enter waits until no other message is being taken for place and claims it;
// leave frees it.
func (o *Orchestrator) enter(place string) (leave func()) {
	for {
		o.mu.Lock()
		busy := o.taking[place]
		if busy == nil {
			done := make(chan struct{})
			o.taking[place] = done
			o.mu.Unlock()
			return func() {
				o.mu.Lock()
				delete(o.taking, place)
				o.mu.Unlock()
				close(done)
			}
		}
		o.mu.Unlock()
		<-busy
	}
}

// ticketPlace is where messages to a ticket's run, or to a conversation,
// are taken one at a time.
func ticketPlace(id int64) string { return fmt.Sprintf("ticket/%d", id) }

// delivered reports whether the ticket or conversation already has the
// message with key.
func (o *Orchestrator) delivered(ctx context.Context, ticketID int64, key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	if ar := o.activeFor(ticketID); ar != nil {
		// Handed to the agent, but maybe not logged yet.
		ar.mu.Lock()
		got := ar.got[key]
		ar.mu.Unlock()
		if got {
			return true, nil
		}
	}
	return o.st.HasMessage(ctx, ticketID, key)
}

// send hands m to the run's agent, whose session logs it.
func (ar *activeRun) send(ctx context.Context, m userMessage) error {
	ar.mu.Lock()
	sess := ar.sess
	ar.mu.Unlock()
	if sess == nil {
		return fmt.Errorf("%w: the agent is still starting; try again in a moment", ErrNotDelivered)
	}
	if err := sess.Send(ctx, m.text, m.logData()); err != nil {
		return err
	}
	if m.key != "" {
		ar.mu.Lock()
		if ar.got == nil {
			ar.got = map[string]bool{}
		}
		ar.got[m.key] = true
		ar.mu.Unlock()
	}
	return nil
}
